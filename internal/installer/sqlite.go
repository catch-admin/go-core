package installer

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/lang"
)

const sqliteFile = "storage/database/catchadmin.sqlite"

var errSQLiteFile = errors.New("SQLite file unavailable")

// CheckInstalledSQLite prevents a missing persistent volume from silently
// becoming a new empty database when the first request opens a connection.
func CheckInstalledSQLite(cfg *config.Config) error {
	if !strings.HasPrefix(cfg.Database.URL, "sqlite:") || cfg.App.Env == config.Testing {
		return nil
	}
	if _, err := os.Stat(cfg.App.StoragePath("installed.lock")); os.IsNotExist(err) {
		return nil
	}
	path, err := sqlitePath(cfg.App.BasePath, cfg.Database.URL)
	if err != nil {
		return err
	}
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("catchadmin: installed SQLite database missing or empty, check DATABASE_URL and restore the database before starting")
	}
	return nil
}

// The normal Laravel driver enables WAL on first use. Inspect existing files
// without changing the journal mode or creating sidecars during setup.
type sqliteInspection struct {
	db.Driver
	path string
}

func (d sqliteInspection) Open(cfg db.Config) (*sql.DB, db.Dialect, error) {
	path := filepath.ToSlash(d.path)
	if filepath.VolumeName(d.path) != "" {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&immutable=1"}
	pool, err := sql.Open("sqlite", u.String())
	if err == nil {
		cfg.Apply(pool)
	}
	return pool, db.SQLite, err
}

func sqlitePath(root, raw string) (string, error) {
	name := strings.TrimPrefix(raw, "sqlite:")
	if strings.HasPrefix(name, "///") {
		name = name[2:]
	}
	if name == "" || strings.HasPrefix(name, "//") || strings.ContainsAny(name, "?#'") ||
		strings.IndexFunc(name, unicode.IsControl) >= 0 || strings.Contains(strings.TrimPrefix(name, filepath.VolumeName(name)), ":") {
		return "", errInvalidDatabase
	}
	name = filepath.FromSlash(name)
	if filepath.ToSlash(filepath.Clean(name)) != filepath.ToSlash(name) || name == "." {
		return "", errInvalidDatabase
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return "", errSQLiteFile
	}
	path := name
	if !filepath.IsAbs(path) {
		if !filepath.IsLocal(path) {
			return "", errInvalidDatabase
		}
		path = filepath.Join(root, path)
	}
	rel, err := filepath.Rel(root, path)
	if err == nil && filepath.IsLocal(rel) {
		if rel == "." {
			return "", errInvalidDatabase
		}
		local := strings.ToLower(filepath.ToSlash(rel)) + "/"
		for _, prefix := range []string{"public/", "storage/app/public/", "frontend/", "uploads/", ".catchadmin-install/"} {
			if strings.HasPrefix(local, prefix) {
				return "", errInvalidDatabase
			}
		}
		// Reject links even if their target currently lies inside the project.
		for p := path; p != root && filepath.Dir(p) != p; p = filepath.Dir(p) {
			info, err := os.Lstat(p)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil || info.Mode()&os.ModeSymlink != 0 {
				return "", errSQLiteFile
			}
		}
	}
	if parent, err := os.Stat(filepath.Dir(path)); err == nil && (!parent.IsDir() || parent.Mode().Perm()&0222 == 0) {
		return "", errSQLiteFile
	}
	return path, nil
}

func probeSQLite(ctx context.Context, c *console.Console, cfg db.Config, create bool, check func(context.Context) error) error {
	path, err := sqlitePath(cfg.BasePath, cfg.URL)
	if err != nil {
		return err
	}
	c.Step(lang.Get(ctx, "core.install.check_database", "target", "SQLite"))
	// Immutable inspection cannot replay an outstanding transaction.
	for _, suffix := range []string{"-wal", "-journal", "-shm"} {
		info, err := os.Lstat(path + suffix)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || (suffix != "-shm" && info.Size() > 0) {
			return errSQLiteFile
		}
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		if _, err := os.Stat(filepath.Join(cfg.BasePath, "storage", "installed.lock")); !os.IsNotExist(err) {
			return errSQLiteFile
		}
		dir := filepath.Dir(path)
		if strings.TrimPrefix(cfg.URL, "sqlite:") != sqliteFile {
			if parent, err := os.Stat(dir); err != nil || !parent.IsDir() {
				return errSQLiteFile
			}
		}
		if !create {
			return nil
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return errSQLiteFile
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return errSQLiteFile
		}
		if err := file.Close(); err != nil {
			return errSQLiteFile
		}
		c.Success(lang.Get(ctx, "core.install.created_database", "target", "SQLite"))
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0222 == 0 {
		return errSQLiteFile
	}
	conn, err := db.Open(cfg, sqliteInspection{Driver: sqlite.Driver, path: path})
	if err != nil {
		return errSQLiteFile
	}
	defer conn.Close()
	probe, cancel := context.WithTimeout(conn.Context(ctx), 10*time.Second)
	defer cancel()
	if err := check(probe); err != nil {
		if errors.Is(err, errUnrelatedDatabase) {
			return err
		}
		return errors.Join(errSQLiteFile, err)
	}
	return nil
}
