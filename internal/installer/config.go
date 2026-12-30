package installer

import (
	"context"
	"errors"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/crypt"
	"go.laravel.com/lang"
)

func (cmd *Command) configure(ctx context.Context, c *console.Console, root string) (map[string]string, error) {
	path := filepath.Join(root, ".env")
	data, err := os.ReadFile(path)
	fresh := os.IsNotExist(err)
	if err != nil && !fresh {
		return nil, err
	}
	env := cmd.env
	changes := map[string]string{}
	if cmd.prod && (env.String("APP_ENV", "production") != "production" || env.Bool("APP_DEBUG", false)) {
		return nil, errors.New(lang.Get(ctx, "core.install.production"))
	}
	if fresh {
		data, err = os.ReadFile(path + ".example")
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		// Credentials supplied by the process must not be copied into .env.
		data = assignment("DATABASE_URL").ReplaceAllLiteral(data, []byte("DATABASE_URL="))
	}
	if fresh || (!cmd.externalDB && c.Input != nil) {
		c.Info(lang.Get(ctx, "core.install.wizard"))
	}
	production := config.From(ctx).App.Env == config.Production
	if fresh {
		production = cmd.prod || env.String("APP_ENV") == "production"
	}
	if err := cmd.configureDatabase(ctx, c, root, changes); err != nil {
		return nil, err
	}

	refill := false
	if !fresh && !cmd.externalDB && c.Input != nil {
		reuse, err := c.Confirm(ctx, lang.Get(ctx, "core.install.reuse_config"), true)
		if err != nil {
			return nil, err
		}
		refill = !reuse
	}
	if fresh || refill {
		if err := cmd.askApplication(ctx, c, changes, refill); err != nil {
			return nil, err
		}
	}
	if env.String("APP_KEY") == "" {
		changes["APP_KEY"] = crypt.GenerateKey(config.From(ctx).App.Cipher)
	}
	if refill {
		maps.DeleteFunc(changes, func(key, value string) bool { return env.String(key) == value })
	}
	if len(changes) > 0 {
		if !cmd.skipFrontend {
			settings, err := readFrontend(filepath.Join(root, "frontend"), production)
			if err != nil {
				return nil, err
			}
			next := env.With(changes)
			if err := settings.check(ctx, next.String("APP_URL", config.From(ctx).App.URL), next.String("CATCHADMIN_ROUTE_PREFIX", "/admin")); err != nil {
				return nil, err
			}
		}
		if err := writeEnv(ctx, path, data, changes); err != nil {
			return nil, err
		}
		c.Success(lang.Get(ctx, "core.install.config_ready"))
	}
	return changes, nil
}

func (cmd *Command) askApplication(ctx context.Context, c *console.Console, changes map[string]string, refill bool) error {
	env := cmd.env
	production := cmd.prod || env.String("APP_ENV") == "production"
	if !refill {
		changes["APP_ENV"] = env.String("APP_ENV", "local")
		changes["APP_DEBUG"] = strconv.FormatBool(env.Bool("APP_DEBUG", true))
		if production {
			changes["APP_ENV"] = "production"
			changes["APP_DEBUG"] = "false"
		}
	}
	defaultURL := "http://127.0.0.1:8000"
	if production {
		defaultURL = ""
	}
	for _, field := range []struct{ key, question, fallback string }{
		{"APP_NAME", lang.Get(ctx, "core.install.app_name"), "CatchAdmin"},
		{"APP_URL", lang.Get(ctx, "core.install.app_url"), defaultURL},
		{"CATCHADMIN_ROUTE_PREFIX", lang.Get(ctx, "core.install.api_prefix"), "/admin"},
	} {
		value := env.String(field.key)
		if refill && value != "" {
			field.fallback = value
		}
		if value == "" || refill {
			var err error
			value, err = c.Ask(ctx, field.question, console.Default(field.fallback), console.Required())
			if err != nil {
				return err
			}
		}
		changes[field.key] = value
	}
	return validateApplication(ctx, changes, production)
}

func validateApplication(ctx context.Context, changes map[string]string, production bool) error {
	u, err := url.Parse(changes["APP_URL"])
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New(lang.Get(ctx, "core.install.invalid_url"))
	}
	prefix := "/" + strings.Trim(changes["CATCHADMIN_ROUTE_PREFIX"], "/")
	if !regexp.MustCompile(`^/(?:[a-zA-Z0-9_-]+/)*[a-zA-Z0-9_-]*$`).MatchString(prefix) {
		return errors.New(lang.Get(ctx, "core.install.invalid_prefix"))
	}
	changes["CATCHADMIN_ROUTE_PREFIX"] = prefix
	if !production && u.Port() != "" {
		port, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || port == 0 {
			return errors.New(lang.Get(ctx, "core.install.invalid_app_port"))
		}
		changes["SERVER_PORT"] = u.Port()
	}
	return nil
}

func askDatabase(ctx context.Context, c *console.Console, current string) (string, error) {
	choices := []string{"PostgreSQL", "MySQL", "SQLite"}
	fallback := "PostgreSQL"
	if current != "" {
		fallback = lang.Get(ctx, "core.install.reuse_database")
		choices = append(choices, fallback)
	}
	driver, err := c.Choice(ctx, lang.Get(ctx, "core.install.database_type"), choices, console.Default(fallback))
	if err != nil {
		return "", err
	}
	if current != "" && driver == fallback {
		return current, nil
	}
	if driver == "SQLite" {
		path, err := c.Ask(ctx, lang.Get(ctx, "core.install.sqlite_path"), console.Default(sqliteFile))
		if err != nil {
			return "", err
		}
		path = filepath.ToSlash(path)
		if !filepath.IsLocal(path) {
			return "", databaseError(ctx, errInvalidDatabase)
		}
		return "sqlite:" + path, nil
	}
	scheme, port, user := "postgres", "5432", "postgres"
	if driver == "MySQL" {
		scheme, port, user = "mysql", "3306", "root"
	}
	host, err := c.Ask(ctx, lang.Get(ctx, "core.install.database_host"), console.Default("127.0.0.1"))
	if err != nil {
		return "", err
	}
	port, err = c.Ask(ctx, lang.Get(ctx, "core.install.database_port"), console.Default(port), console.Validate(func(s string) error {
		n, err := strconv.ParseUint(s, 10, 16)
		if err != nil || n == 0 {
			return errors.New(lang.Get(ctx, "core.install.invalid_port"))
		}
		return nil
	}))
	if err != nil {
		return "", err
	}
	name, err := c.Ask(ctx, lang.Get(ctx, "core.install.database_name"), console.Default("catchadmin"))
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(name, "/\\?#") || strings.ContainsAny(host, "/?#@") {
		return "", errors.New(lang.Get(ctx, "core.install.invalid_host"))
	}
	user, err = c.Ask(ctx, lang.Get(ctx, "core.install.database_user"), console.Default(user))
	if err != nil {
		return "", err
	}
	password, err := c.Secret(ctx, lang.Get(ctx, "core.install.database_password"))
	if err != nil {
		return "", err
	}
	u := url.URL{Scheme: scheme, Host: net.JoinHostPort(strings.Trim(host, "[]"), port), Path: "/" + name, User: url.UserPassword(user, password)}
	return u.String(), nil
}

func assignment(key string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?` + regexp.QuoteMeta(key) + `[ \t]*=.*$`)
}

// Preserve comments and unrelated settings. Only replace the file after the full write.
func writeEnv(ctx context.Context, path string, data []byte, changes map[string]string) error {
	for _, key := range slices.Sorted(maps.Keys(changes)) {
		value := changes[key]
		if strings.ContainsAny(value, "'\r\n\x00") {
			return errors.New(lang.Get(ctx, "core.install.invalid_setting", "key", key))
		}
		line := []byte(key + "='" + value + "'")
		re := assignment(key)
		if re.Match(data) {
			data = re.ReplaceAllLiteral(data, line)
		} else {
			if len(data) > 0 && data[len(data)-1] != '\n' {
				data = append(data, '\n')
			}
			data = append(data, line...)
			data = append(data, '\n')
		}
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".env-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
