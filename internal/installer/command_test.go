package installer

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"go.catchadmin.com/catchadmin/internal/builtin"
	"go.catchadmin.com/catchadmin/internal/lifecycle"
	"go.catchadmin.com/catchadmin/plugin"
	"go.catchadmin.com/catchadmin/tests/testapp"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/lang"
	"go.laravel.com/laraveltest"
)

func installerClient(t *testing.T) *laraveltest.Client {
	t.Helper()
	return testapp.New(t, laravel.Options{Migrations: lifecycle.Migrations, Translations: os.DirFS("../../lang")})
}

func promptContext(t *testing.T) context.Context {
	t.Helper()
	return laraveltest.New(t, laravel.Options{Translations: os.DirFS("../../lang")}, laraveltest.Env(map[string]string{
		"APP_LOCALE": "zh-CN", "DATABASE_URL": "", "APP_ENV": "testing",
	})).Context()
}

func TestInstallActivatesInDependencyOrderAndPreservesDisabledPlugins(t *testing.T) {
	client := installerClient(t)
	ctx := client.Context()
	fail := true
	catalog, err := plugin.NewCatalog(
		plugin.Entry{Manifest: plugin.Manifest{ID: "reports", Version: "1.0.0", Requires: map[string]string{"users": "*"}},
			Plugin: plugin.Definition{BeforeEnable: func(context.Context, string) error {
				if fail {
					return errors.New("installation interrupted")
				}
				return nil
			}}},
		plugin.Entry{Manifest: plugin.Manifest{ID: "users", Version: "1.0.0"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	cmd := New(lifecycle.New(catalog), config.NewEnv(nil))
	c := console.New(nil, io.Discard, io.Discard)
	if err := checkDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	if err := cmd.installPlugins(ctx, c); err == nil || !strings.Contains(err.Error(), "installation interrupted") {
		t.Fatalf("unexpected error %v", err)
	}
	client.AssertDatabaseCount("catchadmin_plugins", 0)
	client.AssertDatabaseCount("catchadmin_installation", 0)
	fail = false
	if err := cmd.installPlugins(ctx, c); err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseCount("catchadmin_plugins", 2)
	client.AssertDatabaseHas(lifecycle.InstallationTable, db.Values{"step": "completed"})
	if err := cmd.state.Disable(ctx, "reports"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.installPlugins(ctx, c); err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseMissing("catchadmin_plugins", db.Values{"plugin_id": "reports"})
	if err := cmd.state.Disable(ctx, "users"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.installPlugins(ctx, c); err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseCount("catchadmin_plugins", 0)
}

func TestFirstInstallWithAnEnabledPlugin(t *testing.T) {
	client := installerClient(t)
	ctx := client.Context()
	catalog, err := plugin.NewCatalog(
		plugin.Entry{Manifest: plugin.Manifest{ID: "admin", Version: "1.0.0"}},
		plugin.Entry{Manifest: plugin.Manifest{ID: "monitor", Version: "1.0.0"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	cmd := New(lifecycle.New(catalog), config.NewEnv(nil))
	if err := cmd.state.Enable(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.installPlugins(ctx, console.New(nil, io.Discard, io.Discard)); err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseHas("catchadmin_plugins", db.Values{"plugin_id": "monitor"})
}

func TestRepairActivatesOnlyPermanentPluginsAndDependencies(t *testing.T) {
	client := installerClient(t)
	ctx := client.Context()
	catalog, err := plugin.NewCatalog(
		plugin.Entry{Manifest: plugin.Manifest{ID: "admin", Version: "1.0.0"}, Plugin: plugin.Definition{Permanent: true}},
		plugin.Entry{Manifest: plugin.Manifest{ID: "system", Version: "1.0.0", Requires: map[string]string{"files": "*"}}, Plugin: plugin.Definition{Permanent: true}},
		plugin.Entry{Manifest: plugin.Manifest{ID: "files", Version: "1.0.0", Requires: map[string]string{"storage": "*"}}},
		plugin.Entry{Manifest: plugin.Manifest{ID: "storage", Version: "1.0.0"}},
		plugin.Entry{Manifest: plugin.Manifest{ID: "monitor", Version: "1.0.0"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	cmd := New(lifecycle.New(catalog), config.NewEnv(nil))
	if err := db.Table(lifecycle.InstallationTable).Insert(ctx, db.Values{"step": "plugins"}); err != nil {
		t.Fatal(err)
	}
	if err := cmd.state.Enable(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.installPlugins(ctx, console.New(nil, io.Discard, io.Discard)); err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseCount("catchadmin_plugins", 4)
	client.AssertDatabaseMissing("catchadmin_plugins", db.Values{"plugin_id": "monitor"})
}

func TestResumeBeforePluginStateMigration(t *testing.T) {
	client := installerClient(t)
	ctx := client.Context()
	if _, err := db.Table("migrations").WhereEq("migration", builtin.PluginStateMigration).Delete(ctx); err != nil {
		t.Fatal(err)
	}
	if err := checkDatabase(ctx); err != nil {
		t.Fatalf("rejected an installation interrupted before plugin state: %v", err)
	}
}

func TestRejectPluginStateWithoutInstallationMigration(t *testing.T) {
	ctx := installerClient(t).Context()
	if _, err := db.Table("migrations").WhereEq("migration", builtin.InstallationMigration).Delete(ctx); err != nil {
		t.Fatal(err)
	}
	if err := checkDatabase(ctx); !errors.Is(err, errUnrelatedDatabase) {
		t.Fatalf("accepted plugin state as an installation marker: %v", err)
	}
}

func TestRejectUnrelatedDatabase(t *testing.T) {
	client := installerClient(t)
	if _, err := db.Table("migrations").WhereIn("migration", []string{builtin.InstallationMigration, builtin.PluginStateMigration}).Update(client.Context(), db.Values{"migration": "other_application"}); err != nil {
		t.Fatal(err)
	}
	if err := checkDatabase(client.Context()); err == nil {
		t.Fatal("accepted unrelated migration history")
	}
}

// Installer probes must open a separate connection. A SQLite :memory: URL
// would create an empty, unrelated database on every probe.
func installerURL(ctx context.Context) string {
	if db.From(ctx).Dialect() == db.SQLite {
		return "sqlite:" + sqliteFile
	}
	return config.From(ctx).Database.URL
}

func TestConfigureNewApplication(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env.example"), []byte("APP_KEY=\nDATABASE_URL=old\n# keep\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := installerClient(t).Context()
	raw := installerURL(ctx)
	cmd := &Command{env: config.NewEnv(map[string]string{"DATABASE_URL": raw}), externalDB: true}
	c := console.New(strings.NewReader("演示应用\nhttp://localhost:9030\n/ops\n"), io.Discard, io.Discard)
	values, err := cmd.configure(ctx, c, dir)
	if err != nil {
		t.Fatal(err)
	}
	if values["DATABASE_URL"] != "" || values["APP_KEY"] == "" || values["SERVER_PORT"] != "9030" {
		t.Fatal("incorrect application defaults or copied process credentials")
	}
	path := filepath.Join(dir, ".env")
	body, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(body), "# keep") || strings.Contains(string(body), "DATABASE_URL=old") || strings.Contains(string(body), raw) {
		t.Fatalf("template not preserved: %v", err)
	}
	t.Setenv("DATABASE_URL", raw)
	t.Setenv("APP_BASE_PATH", "/app")
	cmd = New(nil, config.ReadEnv(dir))
	var output strings.Builder
	again, err := cmd.configure(ctx, console.New(strings.NewReader(""), &output, &output), dir)
	if err != nil || len(again) != 0 || strings.Contains(output.String(), "已有配置") {
		t.Fatalf("prompted or rewrote configured environment: %v", err)
	}
}

func TestDatabaseDefaultsToPostgreSQL(t *testing.T) {
	c := console.New(strings.NewReader("\n\n\n\n\n\n"), io.Discard, io.Discard)
	raw, err := askDatabase(promptContext(t), c, "")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "postgres" || u.Host != "127.0.0.1:5432" || u.User.Username() != "postgres" || u.Path != "/catchadmin" {
		t.Fatal("incorrect PostgreSQL defaults")
	}
}

func TestInteractiveInstallCreatesMissingDatabaseWithoutPrompt(t *testing.T) {
	ctx := installerClient(t).Context()
	raw := installerURL(ctx)
	if db.From(ctx).Dialect() == db.SQLite {
		dir := t.TempDir()
		cfg := db.Config{URL: raw, BasePath: dir}
		if err := verifyDatabase(ctx, console.New(strings.NewReader(""), io.Discard, io.Discard), cfg); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, sqliteFile)); err != nil {
			t.Fatal(err)
		}
		return
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal("invalid test database URL")
	}
	name := "catch_install_" + strings.ToLower(rand.Text())
	u.Path = "/" + name
	cfg := db.Config{URL: u.String()}
	if err := verifyDatabase(ctx, console.New(nil, io.Discard, io.Discard), cfg); db.FailureOf(err) != db.MissingDatabase {
		t.Fatalf("expected missing database in unattended mode, got %v", err)
	}

	// Use a separate connection outside the test transaction for database DDL.
	server, err := db.Open(db.Config{URL: raw}, testapp.Drivers()...)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	defer func() {
		if _, err := server.Exec(ctx, "drop database if exists "+server.Dialect().Quote(name)); err != nil {
			t.Error(err)
		}
	}()

	var output strings.Builder
	c := console.New(strings.NewReader(""), &output, &output)
	if err := verifyDatabase(ctx, c, cfg); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "已创建数据库") || strings.Contains(output.String(), "是否创建") {
		t.Fatal("expected automatic database creation without a prompt")
	}
	if err := verifyDatabase(ctx, console.New(nil, io.Discard, io.Discard), cfg); err != nil {
		t.Fatal(err)
	}
}

func TestDatabasePasswordEncoding(t *testing.T) {
	c := console.New(strings.NewReader("MySQL\n\n\n\n\ntest@#?&$:/=\n"), io.Discard, io.Discard)
	raw, err := askDatabase(promptContext(t), c, "")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	password, _ := u.User.Password()
	if u.Scheme != "mysql" || u.User.Username() != "root" || password != "test@#?&$:/=" || u.Host != "127.0.0.1:3306" || u.Path != "/catchadmin" {
		t.Fatal("incorrect database defaults or password encoding")
	}
}

func TestConfigureRetry(t *testing.T) {
	ctx := installerClient(t).Context()
	u, err := url.Parse(installerURL(ctx))
	if err != nil {
		t.Fatal(err)
	}
	driver := "PostgreSQL"
	if u.Scheme == "mysql" || u.Scheme == "mariadb" {
		driver = "MySQL"
	}
	answers := "SQLite\n\n"
	if u.Scheme != "sqlite" {
		password, _ := u.User.Password()
		answers = strings.Join([]string{driver, u.Hostname(), u.Port(), strings.TrimPrefix(u.Path, "/"), u.User.Username(), password, ""}, "\n")
	}
	const bad = "mysql://secretuser:secretpass@127.0.0.1:1/app?timeout=1s"
	for _, tc := range []struct {
		name, input string
		success     bool
	}{
		{"unattended", "", false},
		{"decline", "\nn\n", false},
		{"retry", "\ny\n" + answers + "y\n", true},
		{"fresh", answers + "\n\n\n", true},
		{"refill", answers + "n\nDemo\n\n\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, ".env")
			before := "APP_KEY=original\nCUSTOM=keep\nDATABASE_URL=" + bad + "\n"
			cmd := &Command{env: config.NewEnv(map[string]string{"DATABASE_URL": bad, "APP_KEY": "original", "APP_ENV": "local"})}
			if tc.name == "fresh" {
				t.Setenv("DATABASE_URL", "")
				cmd = New(nil, config.NewEnv(nil))
			} else if err := os.WriteFile(path, []byte(before), 0600); err != nil {
				t.Fatal(err)
			}
			var input io.Reader
			if tc.input != "" {
				input = strings.NewReader(tc.input)
			}
			var output strings.Builder
			changes, err := cmd.configure(ctx, console.New(input, &output, &output), dir)
			if err != nil {
				output.WriteString(err.Error())
			}
			if strings.Contains(output.String(), "secret") || strings.Contains(output.String(), "timeout=1s") {
				t.Fatal("exposed credentials or query")
			}
			if tc.success != (err == nil) {
				t.Fatalf("unexpected result: %v", err)
			}
			if !tc.success && !errors.Is(err, syscall.ECONNREFUSED) {
				t.Fatal("lost the database connection failure")
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.success {
				if string(data) != before || !strings.Contains(output.String(), "拒绝连接") {
					t.Fatal("modified file or missing failure reason")
				}
				return
			}
			if tc.name == "fresh" {
				log := output.String()
				if !strings.Contains(log, "数据库类型") || strings.Index(log, "数据库类型") >= strings.Index(log, "应用名称") {
					t.Fatal("expected database type before application settings")
				}
				if changes["DATABASE_URL"] == "" || changes["APP_KEY"] == "" {
					t.Fatal("missing generated settings")
				}
				for key, value := range changes {
					t.Setenv(key, value)
				}
				cmd = New(nil, config.ReadEnv(dir))
				again, err := cmd.configure(ctx, console.New(strings.NewReader(""), &output, &output), dir)
				if err != nil || len(again) != 0 || strings.Contains(output.String(), "已有配置") {
					t.Fatalf("repeated prompt on restart: %v", err)
				}
				return
			}
			if changes["DATABASE_URL"] == "" || !strings.Contains(string(data), "APP_KEY=original\nCUSTOM=keep") || strings.Contains(string(data), bad) {
				t.Fatal("incorrect environment after retry")
			}
			if tc.name == "refill" && changes["APP_NAME"] != "Demo" {
				t.Fatal("name not updated")
			}
		})
	}
}

func TestDatabaseFailureReasons(t *testing.T) {
	ctx := promptContext(t)
	for code, want := range map[string]string{"1045": "认证", "28P01": "认证", "42501": "权限", "1044": "权限", "53300": "上限", "": "检查失败"} {
		query := &db.QueryError{Code: code, Err: errors.New("secret")}
		err := databaseError(ctx, query)
		if got, ok := errors.AsType[*db.QueryError](err); !ok || got != query || !errors.Is(err, query.Err) {
			t.Errorf("lost driver error for %s", code)
		}
		if !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "secret") {
			t.Errorf("wrong explanation for %s", code)
		}
	}
}

func TestInvalidDatabaseURLKeepsCausePrivate(t *testing.T) {
	c := console.New(nil, io.Discard, io.Discard)
	ctx := promptContext(t)
	err := verifyDatabase(ctx, c, db.Config{URL: "postgres://user:secret@localhost/%zz"})
	if _, ok := errors.AsType[*url.Error](err); !ok || !errors.Is(err, errInvalidDatabase) || err.Error() != lang.Get(ctx, "core.install.db_invalid") || strings.Contains(err.Error(), "secret") {
		t.Fatal("expected a safe database diagnostic with the URL parse error")
	}
}

func TestFrontendEnv(t *testing.T) {
	ctx := promptContext(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env.example"), []byte("VITE_ADMIN_ROUTE_PREFIX=/admin\nVITE_API_URL=/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var initial string
	for i := range 2 {
		if _, err := frontendEnv(ctx, dir, "Demo", "http://localhost:9000", "/ops", false); err != nil {
			t.Fatal(err)
		}
		local := filepath.Join(dir, ".env.local")
		data, err := os.ReadFile(local)
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range []string{"VITE_API_URL=/", "VITE_ADMIN_ROUTE_PREFIX='/ops'", "VITE_ADMIN_PROXY_TARGET='http://localhost:9000'", "VITE_LOCK_ENCRYPT_KEY="} {
			if strings.Count(string(data), part) != 1 {
				t.Errorf("missing or repeated %s", part)
			}
		}
		if i == 0 {
			initial = string(data)
		} else if initial != string(data) {
			t.Fatal("frontend configuration changed on retry")
		}
	}
	if _, err := frontendEnv(ctx, dir, "Demo", "http://localhost:9000", "/admin", false); err == nil {
		t.Fatal("ignored prefix conflict")
	}
}

func TestFrontendConflictsDoNotWriteConfiguration(t *testing.T) {
	ctx := installerClient(t).Context()
	cmd := &Command{env: config.NewEnv(map[string]string{"DATABASE_URL": installerURL(ctx)}), externalDB: true}
	for _, tc := range []struct{ file, key, value string }{
		{".env", "VITE_ADMIN_ROUTE_PREFIX", "/admin"},
		{".env.local", "VITE_ADMIN_PROXY_TARGET", "http://127.0.0.1:8000"},
		{".env.development.local", "VITE_API_PROXY_URL", "https://example.test"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "frontend")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, tc.file)
			before := tc.key + "=" + tc.value + "\n"
			if err := os.WriteFile(path, []byte(before), 0600); err != nil {
				t.Fatal(err)
			}
			configure := func(cmd Command) error {
				c := console.New(strings.NewReader("Demo\nhttp://localhost:9000\n/ops\n"), io.Discard, io.Discard)
				_, err := cmd.configure(ctx, c, root)
				return err
			}
			if err := configure(*cmd); err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("expected conflict for %s, got %v", tc.key, err)
			}
			if _, err := os.Stat(filepath.Join(root, ".env")); !os.IsNotExist(err) {
				t.Fatal("changed backend configuration before resolving the conflict")
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != before {
				t.Fatal("changed frontend configuration on conflict")
			}
			backend := *cmd
			backend.skipFrontend = true
			if err := configure(backend); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFrontendUsesEffectiveSettings(t *testing.T) {
	ctx := promptContext(t)
	dir := t.TempDir()
	for file, data := range map[string]string{
		".env":             "VITE_ADMIN_ROUTE_PREFIX=/old\nVITE_API_PROXY_URL=http://localhost:8000\n",
		".env.local":       "VITE_ADMIN_ROUTE_PREFIX='/ops/' # custom\nVITE_ADMIN_PROXY_TARGET=http://127.0.0.1:9000/\n",
		".env.development": "VITE_API_PROXY_URL=http://localhost:9000\n",
		".env.production":  "VITE_ADMIN_ROUTE_PREFIX=/other\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := frontendEnv(ctx, dir, "Demo", "http://localhost:9000", "/ops", false); err != nil {
		t.Fatal(err)
	}
	if _, err := frontendEnv(ctx, dir, "Demo", "http://localhost:9000", "/ops", true); err == nil || !strings.Contains(err.Error(), "VITE_ADMIN_ROUTE_PREFIX") {
		t.Fatalf("ignored production override: %v", err)
	}
	t.Setenv("VITE_ADMIN_PROXY_TARGET", "http://user:private@localhost:9000")
	if _, err := frontendEnv(ctx, dir, "Demo", "http://localhost:9000", "/ops", false); err == nil || !strings.Contains(err.Error(), "VITE_ADMIN_PROXY_TARGET") || strings.Contains(err.Error(), "private") {
		t.Fatalf("expected a redacted proxy conflict")
	}
}

func TestEnglishInstallationPrompts(t *testing.T) {
	parent := promptContext(t)
	ctx := lang.WithLocale(parent, installLocale("en-US"))
	var log strings.Builder
	c := console.New(strings.NewReader("\n\n0\n\n\n\n\n\n\n\n"), &log, &log)
	if _, err := askDatabase(ctx, c, ""); err != nil {
		t.Fatal(err)
	}
	cmd := &Command{env: config.NewEnv(nil)}
	changes := map[string]string{}
	if err := cmd.askApplication(ctx, c, changes, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Database type", "Database host", "between 1 and 65535", "Application name", "Admin API prefix"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("missing %q in prompts: %s", want, log.String())
		}
	}
	if changes["APP_LOCALE"] != "" || lang.Locale(parent) != "zh-CN" {
		t.Fatal("installation changed the application language")
	}
	if err := databaseError(ctx, &db.QueryError{Code: "1045", Err: errors.New("secret")}); !strings.Contains(err.Error(), "authentication failed") || strings.Contains(err.Error(), "secret") {
		t.Fatal("expected a translated, redacted database error")
	}
	for count, want := range []string{"0 migrations completed", "1 migration completed", "2 migrations completed"} {
		log.Reset()
		m := migrationOutput{ctx: ctx, console: c, count: count}
		m.finish(nil)
		if log.String() != want+"\n" {
			t.Errorf("unexpected migration message %q", log.String())
		}
	}
}
