package installer

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Masterminds/semver/v3"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/lang"
)

func checkFrontend(ctx context.Context, root string) error {
	for _, name := range []string{"package.json", "package-lock.json", "frontend/package.json", "frontend/pnpm-lock.yaml", "frontend/.env.example"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			return fmt.Errorf("%w — %s", err, lang.Get(ctx, "core.install.backend_only"))
		}
	}
	for _, tool := range []struct{ name, version string }{
		{"node", "^22.18.0 || ^24.11.0 || >=26.0.0"},
		{"npm", "*"},
		{"pnpm", ">=12.26.0"},
	} {
		proc := exec.CommandContext(ctx, tool.name, "--version")
		proc.Env = frontendEnvironment(os.Environ())
		output, err := proc.Output()
		if err != nil {
			return errors.New(lang.Get(ctx, "core.install.missing_tool", "tool", tool.name))
		}
		version, err := semver.NewVersion(strings.TrimSpace(string(output)))
		constraint, _ := semver.NewConstraint(tool.version)
		if err != nil || !constraint.Check(version) {
			return errors.New(lang.Get(ctx, "core.install.tool_version", "tool", tool.name, "version", tool.version))
		}
	}
	return nil
}

func installFrontend(ctx context.Context, c *console.Console, root, port string, report func(string)) error {
	progress := c.Spinner(lang.Get(ctx, "core.install.dependencies"))
	args := []string{"ci"}
	if _, err := os.Stat(filepath.Join(root, "node_modules")); !os.IsNotExist(err) {
		// npm ci removes an existing node_modules directory before installation.
		args = []string{"install", "--no-save"}
	}
	output, err := runPackageManager(ctx, report, root, "npm", args...)
	if err == nil {
		output, err = runPackageManager(ctx, report, filepath.Join(root, "frontend"), "pnpm", "install", "--frozen-lockfile")
	}
	if err != nil {
		if ctx.Err() != nil {
			progress.Cancel(lang.Get(ctx, "core.install.dependencies_cancelled"))
			return ctx.Err()
		}
		progress.Fail(lang.Get(ctx, "core.install.dependencies_failed"))
		if details := strings.TrimSpace(string(output)); details != "" {
			fmt.Fprintln(c.Stderr(), details)
		}
		return err
	}
	progress.Finish(lang.Get(ctx, "core.install.dependencies_complete"))
	if config.From(ctx).App.Env == config.Local {
		settings, _ := readFrontend(filepath.Join(root, "frontend"), false)
		c.Info(lang.Get(ctx, "core.install.url", "url", settings.loginURL(port)))
	}
	return nil
}

func (settings frontendSettings) loginURL(port string) string {
	path := "/auth/login"
	if value, _ := settings.effectiveValue("VITE_ADMIN_LOGIN_PATH"); strings.TrimSpace(value) != "" {
		path = "/" + strings.Trim(strings.TrimSpace(value), "/")
	}
	return "http://localhost:" + port + "/#" + path
}

type frontendSettings struct {
	base, local     []byte
	mode, modeLocal []byte
	modeName        string
}

func readFrontend(dir string, production bool) (frontendSettings, error) {
	settings := frontendSettings{modeName: ".env.development"}
	if production {
		settings.modeName = ".env.production"
	}
	for _, file := range []string{".env", ".env.local", settings.modeName, settings.modeName + ".local"} {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil && !os.IsNotExist(err) {
			return frontendSettings{}, err
		}
		switch file {
		case ".env":
			settings.base = data
		case ".env.local":
			settings.local = data
		case settings.modeName:
			settings.mode = data
		default:
			settings.modeLocal = data
		}
	}
	return settings, nil
}

func envValue(data []byte, key string) (string, bool) {
	lines := assignment(key).FindAllString(string(data), -1)
	if len(lines) == 0 {
		return "", false
	}
	_, raw, _ := strings.Cut(lines[len(lines)-1], "=")
	raw, _, _ = strings.Cut(raw, "#")
	return strings.Trim(strings.TrimSpace(raw), "\"'"), true
}

func (settings frontendSettings) baseValue(key string) (string, string) {
	if value, found := envValue(settings.local, key); found {
		return value, "frontend/.env.local"
	}
	value, _ := envValue(settings.base, key)
	return value, "frontend/.env"
}

func (settings frontendSettings) effectiveValue(key string) (string, string) {
	if value, found := os.LookupEnv(key); found {
		return value, "env"
	}
	if value, found := envValue(settings.modeLocal, key); found {
		return value, "frontend/" + settings.modeName + ".local"
	}
	if value, found := envValue(settings.mode, key); found {
		return value, "frontend/" + settings.modeName
	}
	value, source := settings.baseValue(key)
	if value == "" {
		return "", "" // Missing base settings are filled in .env.local.
	}
	return value, source
}

func (settings frontendSettings) check(ctx context.Context, target, prefix string) error {
	for _, key := range []string{"VITE_ADMIN_ROUTE_PREFIX", "VITE_ADMIN_PROXY_TARGET", "VITE_API_PROXY_URL"} {
		value, source := settings.effectiveValue(key)
		if source == "" {
			continue
		}
		if source == "env" {
			source = lang.Get(ctx, "core.install.environment")
		}
		if key == "VITE_ADMIN_ROUTE_PREFIX" {
			if value == "" || strings.Trim(value, "/") != strings.Trim(prefix, "/") {
				return errors.New(lang.Get(ctx, "core.install.prefix_mismatch", "source", source, "key", key, "prefix", prefix))
			}
		} else if !sameTarget(value, target) {
			return errors.New(lang.Get(ctx, "core.install.proxy_mismatch", "source", source, "key", key))
		}
	}
	return nil
}

func sameTarget(value, target string) bool {
	normalize := func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return ""
		}
		host := strings.ToLower(u.Hostname())
		if host == "localhost" {
			host = "127.0.0.1"
		}
		port := u.Port()
		if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
			port = ""
		}
		return u.Scheme + "://" + net.JoinHostPort(host, port) + strings.TrimRight(u.EscapedPath(), "/")
	}
	want := normalize(target)
	return want != "" && normalize(value) == want
}

func frontendEnv(ctx context.Context, dir, name, target, prefix string, production bool) (string, error) {
	settings, err := readFrontend(dir, production)
	if err != nil {
		return "", err
	}
	if err := settings.check(ctx, target, prefix); err != nil {
		return "", err
	}
	path := filepath.Join(dir, ".env.local")
	local := settings.local
	if len(settings.base) == 0 && len(local) == 0 {
		local, err = os.ReadFile(filepath.Join(dir, ".env.example"))
		if err != nil {
			return "", err
		}
	}
	values := map[string]string{
		"VITE_APP_NAME":           name,
		"VITE_ADMIN_ROUTE_PREFIX": prefix,
		"VITE_ADMIN_PROXY_TARGET": target,
		"VITE_API_PROXY_URL":      target,
		"VITE_LOCK_ENCRYPT_KEY":   rand.Text(),
		"VITE_PORT":               "8008",
	}
	port := values["VITE_PORT"]
	if value, _ := settings.effectiveValue("VITE_PORT"); value != "" {
		port = value
	}
	for key := range values {
		if value, _ := settings.baseValue(key); value != "" {
			delete(values, key)
		}
	}
	if len(values) > 0 {
		return port, writeEnv(ctx, path, local, values)
	}
	return port, nil
}

// InstallPluginFrontend selects the plugin by directory, independent of its npm name.
func InstallPluginFrontend(ctx context.Context, root, id string, env []string) error {
	selector := "../plugins/" + id + "/web"
	child := exec.CommandContext(ctx, "pnpm", "--filter", selector, "--fail-if-no-match", "install", "--no-frozen-lockfile", "--ignore-scripts")
	child.Dir = filepath.Join(root, "frontend")
	child.Env = append(frontendEnvironment(env), "PWD="+child.Dir)
	if err := child.Run(); err != nil {
		return fmt.Errorf("前端依赖安装失败（%w），可在宿主运行 pnpm --dir frontend %s 排查", err, strings.Join(child.Args[1:], " "))
	}
	return nil
}

func runPackageManager(ctx context.Context, report func(string), dir, name string, args ...string) ([]byte, error) {
	child := exec.CommandContext(ctx, name, args...)
	child.Dir = dir
	child.Env = frontendEnvironment(os.Environ())
	if report != nil {
		report("$ " + strings.Join(child.Args, " "))
		out := &webOutput{report: report}
		child.Stdout, child.Stderr = out, out
		return nil, child.Run()
	}
	output, err := child.CombinedOutput()
	if err != nil {
		return output, fmt.Errorf("%s: %w", lang.Get(ctx, "core.install.command_failed", "command", strings.Join(child.Args, " ")), err)
	}
	return nil, nil
}

func frontendEnvironment(environ []string) []string {
	var env []string
	for _, pair := range environ {
		key, _, _ := strings.Cut(pair, "=")
		switch key {
		case "APP_KEY", "DATABASE_URL", "DB_WRITE_URL", "CATCHADMIN_ADMIN_PASSWORD":
			continue
		}
		env = append(env, pair)
	}
	return env
}
