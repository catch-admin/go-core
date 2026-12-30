package installer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"syscall"
	"time"

	"go.catchadmin.com/catchadmin/internal/builtin"
	"go.catchadmin.com/catchadmin/internal/installerr"
	"go.catchadmin.com/catchadmin/internal/lifecycle"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/lang"
	"go.laravel.com/schema"
)

var errUnrelatedDatabase = errors.New("unrelated database")
var errInvalidDatabase = errors.New("invalid database URL")

func (cmd *Command) configureDatabase(ctx context.Context, c *console.Console, root string, changes map[string]string) error {
	database := config.From(ctx).Database
	raw := cmp.Or(database.WriteURL, cmd.env.String("DATABASE_URL"))
	fixed := cmd.externalDB || database.WriteURL != "" || database.Default != ""
	ask := raw == "" || (c.Input != nil && !fixed)
	for {
		if ask {
			if c.Input == nil {
				return errors.New(lang.Get(ctx, "core.install.database_required"))
			}
			var err error
			raw, err = askDatabase(ctx, c, raw)
			if err != nil {
				return err
			}
		}
		if (strings.HasPrefix(raw, "sqlite:") || strings.HasPrefix(cmd.env.String("DATABASE_URL"), "sqlite:")) &&
			(database.WriteURL != "" || len(database.ReadHosts) != 0 || database.Password != nil || database.Default != "") {
			return databaseError(ctx, errInvalidDatabase)
		}
		cfg := db.Config{URL: raw, BasePath: root, MaxConnections: 1, Password: database.Password, Init: database.Init}
		err := verifyDatabase(ctx, c, cfg)
		if err == nil {
			if ask && raw != cmd.env.String("DATABASE_URL") {
				changes["DATABASE_URL"] = raw
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if fixed {
			return fmt.Errorf("%w — %s", err, lang.Get(ctx, "core.install.external_database"))
		}
		if c.Input == nil {
			return err
		}
		c.Warn(err.Error())
		retry, promptErr := c.Confirm(ctx, lang.Get(ctx, "core.install.retry_database"), true)
		if promptErr != nil {
			return promptErr
		}
		if !retry {
			return errors.Join(console.Exit(1), err)
		}
		raw = ""
		ask = true
	}
}

func verifyDatabase(ctx context.Context, c *console.Console, cfg db.Config) error {
	return probeDatabase(ctx, c, cfg, c.Input != nil || strings.HasPrefix(cfg.URL, "sqlite:"), checkDatabase)
}

func probeDatabase(ctx context.Context, c *console.Console, cfg db.Config, create bool, check func(context.Context) error) error {
	if strings.HasPrefix(cfg.URL, "sqlite:") {
		if err := probeSQLite(ctx, c, cfg, create, check); err != nil {
			return databaseError(ctx, err)
		}
		return nil
	}
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return databaseError(ctx, errors.Join(errInvalidDatabase, err))
	}
	if u.Hostname() == "" || len(u.Path) < 2 || strings.Contains(u.Path[1:], "/") {
		return databaseError(ctx, errInvalidDatabase)
	}
	target := fmt.Sprintf("%s://%s%s", u.Scheme, u.Host, u.EscapedPath())
	c.Step(lang.Get(ctx, "core.install.check_database", "target", target))
	conn, err := db.Open(cfg, mysql.Driver, postgres.Driver)
	if err != nil {
		return databaseError(ctx, errors.Join(errInvalidDatabase, err))
	}
	defer conn.Close()
	probe := func() error {
		probeCtx, cancel := context.WithTimeout(conn.Context(ctx), 10*time.Second)
		defer cancel()
		return check(probeCtx)
	}
	err = probe()
	if db.FailureOf(err) == db.MissingDatabase && create {
		createCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := db.CreateDatabase(createCtx, cfg, mysql.Driver, postgres.Driver); err != nil {
			return fmt.Errorf("%s: %w", lang.Get(ctx, "core.install.create_failed"), databaseError(ctx, err))
		}
		c.Success(lang.Get(ctx, "core.install.created_database", "target", target))
		err = probe()
	}
	if err != nil {
		return databaseError(ctx, err)
	}
	return nil
}

// Driver messages may include the connection string or credentials.
func databaseError(ctx context.Context, err error) error {
	return installerr.WithCause(errors.New(lang.Get(ctx, databaseMessage(err))), err)
}

func databaseMessage(err error) string {
	if query, ok := errors.AsType[*db.QueryError](err); ok {
		switch query.Code {
		case "1045", "28P01", "28000":
			return "core.install.db_authentication"
		case "1044", "1142", "1227", "42501":
			return "core.install.db_unauthorized"
		case "1040", "53300":
			return "core.install.db_limit"
		}
	}
	switch {
	case errors.Is(err, errSQLiteFile):
		return "core.install.sqlite_file"
	case errors.Is(err, errInvalidDatabase):
		return "core.install.db_invalid"
	case errors.Is(err, errUnrelatedDatabase):
		return "core.install.db_unrelated"
	case db.FailureOf(err) == db.MissingDatabase:
		return "core.install.db_missing"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "core.install.db_refused"
	case errors.Is(err, context.DeadlineExceeded):
		return "core.install.db_timeout"
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return "core.install.db_dns"
	}
	return "core.install.db_check_failed"
}

func checkDatabase(ctx context.Context) error {
	ctx = db.Writer(ctx)
	tables, err := schema.Tables(ctx)
	if err != nil {
		return err
	}
	if len(tables) == 0 {
		return nil
	}
	names := make(map[string]bool, len(tables))
	for _, table := range tables {
		names[table.Name] = true
	}
	if !names["migrations"] {
		return errUnrelatedDatabase
	}
	if names[lifecycle.InstallationTable] {
		known, err := db.Table("migrations").WhereEq("migration", builtin.InstallationMigration).Exists(ctx)
		if err != nil || known {
			return err
		}
	}
	// MySQL can commit CREATE TABLE before the migrator records the first step.
	// Only the migration log and the initial installation table may exist here.
	if len(tables) > 2 || len(tables) == 2 && !names[lifecycle.InstallationTable] {
		return errUnrelatedDatabase
	}
	valid, err := schema.HasColumns(ctx, "migrations", "id", "migration", "batch")
	if err != nil {
		return err
	}
	if !valid {
		return errUnrelatedDatabase
	}
	recorded, err := db.Table("migrations").Exists(ctx)
	if err != nil {
		return err
	}
	if recorded {
		return errUnrelatedDatabase
	}
	if len(tables) == 1 {
		return nil
	}
	ok, err := schema.HasColumn(ctx, lifecycle.InstallationTable, "step")
	if err != nil || ok {
		return err
	}
	return errUnrelatedDatabase
}
