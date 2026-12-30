package installer

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.catchadmin.com/catchadmin/internal/builtin"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/schema"
)

type webInput struct {
	Driver, Host, Port, Database, User, Password string
	Name, URL, Prefix, Username, AdminPassword   string
	Create, Confirm, Frontend, StartDev          bool
}

func (in webInput) databaseURL() string {
	if in.Driver == "sqlite" {
		if in.Database != "" || in.Host != "" || in.User != "" || in.Port != "" || in.Password != "" {
			return ""
		}
		return "sqlite:" + sqliteFile
	}
	if in.Driver != "mysql" && in.Driver != "postgres" || in.Host == "" || in.User == "" || in.Database == "" ||
		strings.ContainsAny(in.Host, "/\\?#@% \t\r\n") || strings.ContainsAny(in.Database, "/\\?#\x00\r\n") {
		return ""
	}
	port, err := strconv.ParseUint(in.Port, 10, 16)
	if err != nil || port == 0 {
		return ""
	}
	host := strings.Trim(in.Host, "[]")
	if host == "" || (strings.Contains(host, ":") && net.ParseIP(host) == nil) {
		return ""
	}
	u := url.URL{Scheme: in.Driver, Host: net.JoinHostPort(host, in.Port), Path: "/" + in.Database, User: url.UserPassword(in.User, in.Password)}
	return u.String()
}

func (s *webInstaller) database(ctx context.Context, in webInput, create bool) (string, string) {
	raw := in.databaseURL()
	if raw == "" {
		return "", "invalidDB"
	}
	check := func(ctx context.Context) error {
		tables, err := schema.Tables(db.Writer(ctx))
		if err != nil {
			return err
		}
		if len(tables) > 0 {
			return errUnrelatedDatabase
		}
		return nil
	}
	// A new installation must start on an empty database. Only the same
	// interrupted installation may resume on its own partially migrated DB.
	dir := s.staging()
	if _, err := os.Lstat(filepath.Join(dir, ".env")); err == nil {
		saved := config.ReadEnv(dir)
		if saved.Err() != nil || saved.String("DATABASE_URL") != raw {
			return "", "pending"
		}
		if in.Driver == "sqlite" {
			if _, err := os.Stat(filepath.Join(s.root, sqliteFile)); err != nil {
				return "", "sqlite_file"
			}
		}
		check = checkDatabase
	} else if !os.IsNotExist(err) {
		return "", "files"
	}
	err := probeDatabase(ctx, console.New(nil, io.Discard, io.Discard), db.Config{URL: raw, BasePath: s.root, MaxConnections: 1}, create, check)
	if err != nil {
		return "", strings.TrimPrefix(databaseMessage(err), "core.install.")
	}
	return raw, ""
}

func (s *webInstaller) staging() string { return filepath.Join(s.root, ".catchadmin-install") }

func checkFrontendFiles(root string) bool {
	_, err := os.Stat(filepath.Join(root, "frontend", "package.json"))
	return err == nil
}

func (s *webInstaller) run(ctx context.Context, in webInput) string {
	if !in.Confirm || in.Frontend && !s.status.Frontend || in.StartDev && (!in.Frontend || !s.status.CanStartDev) {
		return "confirm"
	}
	if strings.TrimSpace(in.Username) == "" || strings.TrimSpace(in.AdminPassword) != in.AdminPassword ||
		strings.ContainsAny(in.Username+in.AdminPassword, "\r\n\x00") || utf8.RuneCountInString(in.Username) > 255 ||
		utf8.RuneCountInString(in.AdminPassword) < 8 || len(in.AdminPassword) > 72 {
		return "admin"
	}
	values := map[string]string{
		"APP_NAME":                strings.TrimSpace(in.Name),
		"APP_URL":                 in.URL,
		"CATCHADMIN_ROUTE_PREFIX": in.Prefix,
		"APP_ENV":                 "local",
		"APP_DEBUG":               "true",
	}
	if s.production {
		values["APP_ENV"] = "production"
		values["APP_DEBUG"] = "false"
	}
	if values["APP_NAME"] == "" || validateApplication(ctx, values, s.production) != nil || strings.ContainsAny(in.Name+in.URL, "'\r\n\x00") {
		return "app"
	}
	for key, v := range values {
		if supplied, ok := os.LookupEnv(key); ok && supplied != v {
			return "environment"
		}
	}
	for _, key := range []string{"DATABASE_URL", "APP_KEY", "DB_WRITE_URL"} {
		if _, set := os.LookupEnv(key); set {
			return "environment"
		}
	}
	if in.Driver == "sqlite" && os.Getenv("DB_READ_HOSTS") != "" {
		return "environment"
	}
	if in.Frontend && checkFrontend(ctx, s.root) != nil {
		return "frontend"
	}
	return s.initializeWeb(ctx, in, values)
}

func (s *webInstaller) initializeWeb(ctx context.Context, in webInput, values map[string]string) string {
	dir := s.staging()
	if os.MkdirAll(dir, 0700) != nil || os.MkdirAll(filepath.Join(s.root, "storage"), 0755) != nil {
		return "files"
	}
	// Do not let two servers in the same checkout run migrations concurrently.
	busy := filepath.Join(dir, "running")
	lock, err := os.OpenFile(busy, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "busy"
	}
	lock.Close()
	defer os.Remove(dir) // Remove only the empty staging directory.
	defer os.Remove(busy)
	if !freshServer(s.root, nil, config.ReadEnv(s.root)) {
		return "files"
	}
	data, err := os.ReadFile(filepath.Join(s.root, ".env.example"))
	if err != nil && !os.IsNotExist(err) {
		return "files"
	}
	raw, problem := s.database(ctx, in, in.Create || in.Driver == "sqlite")
	if problem != "" {
		return problem
	}
	values["DATABASE_URL"] = raw
	values["APP_KEY"] = config.ReadEnv(dir).String("APP_KEY")
	if values["APP_KEY"] == "" {
		values["APP_KEY"] = crypt.GenerateKey(config.From(ctx).App.Cipher)
	}
	staged := filepath.Join(dir, ".env")
	if writeEnv(ctx, staged, data, values) != nil {
		return "files"
	}

	saved := config.ReadEnv(dir)
	if saved.Err() != nil || saved.String("DB_WRITE_URL") != "" || (in.Driver == "sqlite" && saved.String("DB_READ_HOSTS") != "") || saved.String("CATCHADMIN_ADMIN_PASSWORD") != "" {
		return "environment"
	}
	for name, value := range values {
		if saved.String(name) != value {
			return "environment"
		}
	}
	if problem := s.populate(ctx, in, values); problem != "" {
		return problem
	}
	return s.publish(staged)
}

// Only offer a local Vue app configured for this installation.
func (s *webInstaller) loginURL(ctx context.Context, in webInput) string {
	if !s.status.Frontend {
		return ""
	}
	settings, err := readFrontend(filepath.Join(s.root, "frontend"), false)
	if err != nil || settings.check(ctx, in.URL, in.Prefix) != nil {
		return ""
	}
	target, _ := settings.effectiveValue("VITE_ADMIN_PROXY_TARGET")
	port, _ := settings.effectiveValue("VITE_PORT")
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 || target == "" {
		return ""
	}
	return settings.loginURL(port)
}

func (s *webInstaller) populate(ctx context.Context, in webInput, values map[string]string) string {
	quiet := console.New(nil, io.Discard, io.Discard)
	if in.Frontend {
		s.update("dependencies", "")
		port, err := frontendEnv(ctx, filepath.Join(s.root, "frontend"), values["APP_NAME"], in.URL, values["CATCHADMIN_ROUTE_PREFIX"], false)
		if err != nil || installFrontend(ctx, quiet, s.root, port, s.logLine) != nil {
			return "frontend"
		}
	}
	login := s.loginURL(ctx, in)
	if in.StartDev && login == "" {
		return "frontend"
	}
	s.mu.Lock()
	s.status.LoginURL = login
	s.mu.Unlock()
	// The user explicitly approved this target. Both child processes see the
	// new configuration, but Air only sees .env once all steps have succeeded.
	run := func(input io.Reader, args ...string) error {
		s.logLine("$ " + strings.Join(args, " "))
		out := &webOutput{report: s.logLine}
		return application(ctx, console.New(input, out, out), out, values, args...)
	}
	s.update("migrate", "")
	if run(nil, "migrate", "--force") != nil {
		return "migration"
	}
	s.update("plugins", "")
	values[webWorker] = "1"
	answers := strings.NewReader(in.Username + "\n" + in.AdminPassword + "\n")
	if run(answers, builtin.InstallCommand, "--skip-frontend", "--no-dev", "--no-interaction") != nil {
		return "plugin"
	}
	return ""
}

func (s *webInstaller) publish(staged string) string {
	// Link, rather than rename, so a concurrent CLI install cannot be overwritten.
	if os.Link(staged, filepath.Join(s.root, ".env")) != nil {
		return "files"
	}
	if err := markInstalled(s.root); err != nil {
		fmt.Fprintln(os.Stderr, "CatchAdmin: could not create storage/installed.lock")
	}
	os.Remove(staged)
	return ""
}

// A deleted .env alone must not reopen a previously configured site.
func markInstalled(root string) error {
	if err := os.MkdirAll(filepath.Join(root, "storage"), 0755); err != nil {
		return err
	}
	marker := filepath.Join(root, "storage", "installed.lock")
	file, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		return file.Close()
	}
	if os.IsExist(err) {
		return nil
	}
	return err
}
