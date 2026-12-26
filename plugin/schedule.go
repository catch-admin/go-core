package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/schedule"
)

// ScheduledCall configures a named callback on Laravel's scheduler.
type ScheduledCall struct {
	Name      string
	Run       func(context.Context) error
	Configure func(*schedule.Task)
}

// TaskHandler exposes a plugin action without assigning a fixed frequency.
type TaskHandler struct {
	Title string
	Run   func(context.Context, json.RawMessage) error
}

type ScheduledTask struct {
	ID      int64
	Name    string // Display name captured when the schedule is loaded.
	Handler string // Plugin ID followed by the local key, e.g. "order.close".
	Cron    string
	Params  json.RawMessage
	Options ScheduleOptions
}

type ScheduleOptions struct {
	WithoutOverlapping *bool    `json:"without_overlapping,omitempty"`
	OverlapExpire      *int     `json:"overlap_expire,omitempty"` // Minutes.
	OnOneRunner        *bool    `json:"on_one_runner,omitempty"`
	Blocking           bool     `json:"blocking" request:"optional"`
	Between            []string `json:"between,omitempty"`
	Environments       []string `json:"environments,omitempty"`
}

func (o ScheduleOptions) Validate() error {
	if n := o.OverlapExpire; n != nil && (*n < 1 || int64(*n) > math.MaxInt64/int64(time.Minute)) {
		return fmt.Errorf("invalid overlap lock lifetime")
	}
	if len(o.Between) != 0 && len(o.Between) != 2 {
		return fmt.Errorf("expected a start and end time")
	}
	for _, env := range o.Environments {
		if strings.TrimSpace(env) == "" {
			return fmt.Errorf("empty environment name")
		}
	}
	if len(o.Between) == 0 {
		return nil
	}
	s := schedule.New(schedule.Config{})
	o.Configure(s.Call("check", func(context.Context) error { return nil }))
	return s.Check()
}

func (o ScheduleOptions) Configure(t *schedule.Task) {
	if o.OnOneRunner == nil || *o.OnOneRunner {
		t.OnOneRunner()
	}
	if ttl := o.OverlapDuration(); ttl > 0 {
		t.WithoutOverlappingFor(ttl)
	}
	if o.Blocking {
		t.Blocking()
	}
	if len(o.Between) == 2 {
		t.Between(o.Between[0], o.Between[1])
	}
	if len(o.Environments) > 0 {
		t.Environments(o.Environments...)
	}
}

func (o ScheduleOptions) OverlapDuration() time.Duration {
	if o.WithoutOverlapping != nil && !*o.WithoutOverlapping {
		return 0
	}
	if o.OverlapExpire == nil {
		return 24 * time.Hour
	}
	return time.Duration(*o.OverlapExpire) * time.Minute
}

func (c *Catalog) TaskHandlers(ids []string) map[string]string {
	handlers := make(map[string]string)
	for _, id := range ids {
		for name, handler := range c.entries[id].Plugin.ScheduleHandlers {
			handlers[id+"."+name] = handler.Title
		}
	}
	return handlers
}

func (c *Catalog) TaskHandler(key string) (string, TaskHandler, bool) {
	id, name, _ := strings.Cut(key, ".")
	handler, ok := c.entries[id].Plugin.ScheduleHandlers[name]
	return id, handler, ok
}

var taskName = regexp.MustCompile(`^[a-z0-9._-]+$`)

func (d Definition) validateTasks() error {
	for name, handler := range d.ScheduleHandlers {
		if !taskName.MatchString(name) || strings.TrimSpace(handler.Title) == "" || handler.Run == nil {
			return fmt.Errorf("invalid task handler %q", name)
		}
	}
	if len(d.Ticks) == 0 && len(d.ScheduledCalls) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	check := func(name string, run func(context.Context) error) error {
		if !taskName.MatchString(name) {
			return fmt.Errorf("invalid task name %q", name)
		}
		if seen[name] {
			return fmt.Errorf("duplicate task name %q", name)
		}
		if run == nil {
			return fmt.Errorf("task %q has no Run function", name)
		}
		seen[name] = true
		return nil
	}
	for _, tick := range d.Ticks {
		if err := check(tick.Name, tick.Run); err != nil {
			return err
		}
	}
	for _, call := range d.ScheduledCalls {
		if err := check(call.Name, call.Run); err != nil {
			return err
		}
		if call.Configure == nil {
			return fmt.Errorf("scheduled call %q has no Configure function", call.Name)
		}
	}
	return nil
}
