// Package testapp creates isolated applications for core and plugin integration tests.
package testapp

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
)

func Drivers() []db.Driver { return []db.Driver{postgres.Driver, mysql.Driver, sqlite.Driver} }

func New(t testing.TB, options laravel.Options, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()
	return newClient(t, options, false, with...)
}

// SharedDatabase prepares a migrated database that other connections and
// child processes can open. Use a per-test file instead of SQLite :memory:.
func SharedDatabase(t testing.TB, options laravel.Options) *laraveltest.Client {
	t.Helper()
	return newClient(t, options, true)
}

func newClient(t testing.TB, options laravel.Options, shared bool, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()
	root := config.Root()
	host := filepath.Dir(root)
	// Nested modules share the host's test connection in this checkout.
	if _, err := os.Stat(filepath.Join(host, "bootstrap", "app.go")); err == nil {
		root = host
	}
	env := config.ReadTestingEnv(root)
	if err := env.Err(); err != nil {
		t.Fatal(err)
	}
	if options.Translations == nil {
		options.Translations = fstest.MapFS{
			"en.json":    {Data: []byte("{}")},
			"zh-CN.json": {Data: []byte("{}")},
		}
	}
	options.Drivers = append(options.Drivers, Drivers()...)
	database := env.String("DATABASE_URL", "postgres://postgres@127.0.0.1/laravel")
	file := shared && strings.HasPrefix(database, "sqlite:")
	if file {
		database = "sqlite:" + filepath.Join(t.TempDir(), "test.sqlite")
	}
	defaults := []laraveltest.Option{laraveltest.Env(map[string]string{
		"DATABASE_URL": database,
		"APP_ENV":      "testing", "APP_LOCALE": "zh-CN", "APP_FALLBACK_LOCALE": "zh-CN",
		"CACHE_STORE": "memory", "SESSION_DRIVER": "memory",
		"QUEUE_CONNECTION": "sync", "OTEL_SDK_DISABLED": "true",
	})}
	if !file {
		defaults = append(defaults, laraveltest.RefreshDatabase)
	}
	// webtest calls ServeHTTP directly, so supply the same server context as net/http.
	var server http.Server
	build := options.Services
	options.Services = func(env *config.Env, app *laravel.App) any {
		server.Handler = app
		if build != nil {
			return build(env, app)
		}
		return nil
	}
	client := laraveltest.New(t, options, append(defaults, with...)...)
	if file {
		client.Command("migrate").AssertSuccessful()
	}
	return client.WithContext(func(ctx context.Context) context.Context {
		return context.WithValue(ctx, http.ServerContextKey, &server)
	})
}
