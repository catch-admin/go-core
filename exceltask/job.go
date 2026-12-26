package exceltask

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/queue"

	"go.catchadmin.com/catchadmin/access"
	"go.catchadmin.com/catchadmin/excel"
)

// Service belongs to one CatchAdmin host. Sync actions need neither a store nor handlers.
type Service struct {
	Store  Store
	Lookup func(ctx context.Context, action string) (Handler, error)
}

var ErrNoStore = errors.New("exceltask: async actions require a task store")

func (s *Service) handler(ctx context.Context, req Request) (Handler, error) {
	h, err := s.Lookup(ctx, req.Action)
	if err != nil {
		return Handler{}, err
	}
	if h.run == nil || h.kind != req.Type {
		return Handler{}, fmt.Errorf("exceltask: no %s handler for %q", req.Type, req.Action)
	}
	return h, nil
}

func sourceSheet(sheet worksheet) worksheet {
	if q, ok := sheet.(interface{ querySource() worksheet }); ok {
		return q.querySource()
	}
	return sheet
}

func submit(ctx context.Context, req Request, sheet worksheet, src io.Reader) (int64, error) {
	s := laravel.ServicesOf[*Service](ctx)
	if s.Store == nil {
		return 0, ErrNoStore
	}
	h, err := s.handler(ctx, req)
	if err != nil {
		return 0, err
	}
	req.Name = sheet.Name()
	// A query adapter and a custom exporter can use the same underlying sheet.
	registered, submitted := sourceSheet(h.sheet), sourceSheet(sheet)
	if reflect.TypeOf(h.sheet) != reflect.TypeOf(sheet) ||
		reflect.TypeOf(registered) != reflect.TypeOf(submitted) || registered.Name() != req.Name {
		return 0, fmt.Errorf("exceltask: %q is registered for %T (%q), got %T (%q)",
			req.Action, registered, registered.Name(), submitted, req.Name)
	}
	if named, ok := submitted.(interface{ TaskName(context.Context) string }); ok {
		req.Name = named.TaskName(ctx)
	}
	id, err := s.Store.Create(ctx, req, src)
	if err != nil {
		return 0, err
	}
	// Keep error handling beside the actual push, even inside a transaction.
	err = db.AfterCommit(ctx, func(ctx context.Context) error {
		_, err := queue.Dispatch(ctx, RunTask{TaskID: id})
		if err == nil {
			return nil
		}
		if failErr := s.Store.Fail(context.WithoutCancel(ctx), id, err); failErr != nil {
			return errors.Join(err, failErr)
		}
		return err
	})
	return id, err
}

// RunTask is the only queued job. Request files, callbacks and filters stay out of the payload.
type RunTask struct {
	TaskID int64
}

func (j RunTask) Handle(ctx context.Context) error {
	s := laravel.ServicesOf[*Service](ctx)
	if s.Store == nil {
		return ErrNoStore
	}
	work, err := s.Store.Start(ctx, j.TaskID)
	if err != nil {
		return err
	}
	result, err := s.execute(ctx, work)
	if err != nil {
		// An interrupted batch may already have committed rows.
		if work.Progress != nil && result.Total > 0 {
			work.Progress(result)
		}
		return err
	}
	return s.Store.Complete(ctx, j.TaskID, result)
}

func (s *Service) execute(ctx context.Context, work Work) (result excel.Result, err error) {
	if work.Source != nil {
		defer work.Source.Close()
	}
	if work.Output == nil {
		return result, errors.New("exceltask: missing output stream")
	}
	defer func() {
		if closeErr := work.Output.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	if work.Type == TypeImport && work.Source == nil {
		return result, errors.New("exceltask: missing import file")
	}
	ctx = access.WithSubject(ctx, &work.Subject)
	h, err := s.handler(ctx, work.Request)
	if err != nil {
		return result, err
	}
	return h.run(ctx, work)
}

// Failed is called by Laravel when the job has exhausted its attempts.
func (j RunTask) Failed(ctx context.Context, cause error) error {
	store := laravel.ServicesOf[*Service](ctx).Store
	if store == nil {
		return ErrNoStore
	}
	return store.Fail(ctx, j.TaskID, cause)
}
