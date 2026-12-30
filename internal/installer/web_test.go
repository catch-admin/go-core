package installer

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/web"
)

func TestFreshServer(t *testing.T) {
	root := t.TempDir()
	empty := config.NewEnv(nil)
	for _, args := range [][]string{nil, {"serve", "--port=8123"}, {"--host=localhost"}} {
		if !freshServer(root, args, empty) {
			t.Errorf("missed server %q", args)
		}
	}
	for _, name := range []string{"catch:install", "queue:work", "migrate", "--help", "schedule:run", "route:list"} {
		if freshServer(root, []string{name}, empty) {
			t.Errorf("intercepted %q", name)
		}
	}
	for key, value := range map[string]string{"DATABASE_URL": "unreachable", "APP_KEY": "existing", "DB_WRITE_URL": "invalid", "APP_ENV": "testing", "CATCHADMIN_WEB_INSTALL": "false"} {
		if freshServer(root, nil, config.NewEnv(map[string]string{key: value})) {
			t.Errorf("unexpected setup with %s", key)
		}
	}
	for _, name := range []string{".env", "storage/installed.lock"} {
		dir := t.TempDir()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if freshServer(dir, nil, empty) {
			t.Errorf("ignored %q", name)
		}
	}
}

func TestWebDatabaseURL(t *testing.T) {
	in := webInput{Driver: "postgres", Host: "::1", Port: "5432", Database: "setup", User: "name@host", Password: "a@/:?#$!"}
	u, err := url.Parse(in.databaseURL())
	if err != nil || u.Hostname() != "::1" || u.User.Username() != in.User {
		t.Fatal("invalid address")
	}
	if v, _ := u.User.Password(); v != in.Password {
		t.Fatal("password changed")
	}
	for _, change := range []func(*webInput){
		func(v *webInput) { v.Port = "0" }, func(v *webInput) { v.Port = "99999" },
		func(v *webInput) { v.Driver = "sqlite" }, func(v *webInput) { v.Host = "bad@host" },
		func(v *webInput) { v.Database = "other?foo" }, func(v *webInput) { v.Database = "../db" },
	} {
		bad := in
		change(&bad)
		if bad.databaseURL() != "" {
			t.Error("accepted invalid input")
		}
	}
}

func wizardApp(t *testing.T, s *webInstaller) *laravel.App {
	t.Helper()
	app, err := laravel.New(laravel.Options{
		Routes:     laravel.Routes{Bare: s.routes},
		Env:        config.NewEnv(map[string]string{"APP_ENV": "testing"}),
		Middleware: func(m *laravel.Middleware, _ *config.Config) { m.Global.Prepend(web.MiddlewareFunc(s.guard)) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	return app
}

func TestWebInstallGuards(t *testing.T) {
	s := &webInstaller{token: "test-key", status: webStatus{Step: "ready"}}
	app := wizardApp(t, s)
	for _, tc := range []struct {
		path, remote, origin, key string
		want                      int
	}{
		{"/", "127.0.0.1:89", "", "", 302},
		{"/admin", "127.0.0.1:89", "", "", 503},
		{"/install", "192.0.2.1:89", "", "", 403},
		{"/install/status", "127.0.0.1:89", "", "wrong", 403},
		{"/install/start", "127.0.0.1:89", "https://other.test", "test-key", 403},
		{"/install/database", "127.0.0.1:89", "", "", 403},
		{"/install/status", "127.0.0.1:89", "http://localhost", "test-key", 200},
		{"/install", "127.0.0.1:89", "", "", 200},
		{"/install/setup.js", "127.0.0.1:89", "", "", 200},
		{"/install/preview.js", "127.0.0.1:89", "", "", 200},
		{"/install/style.css", "127.0.0.1:89", "", "", 200},
		{"/install/logo.png", "127.0.0.1:89", "", "", 200},
	} {
		r := httptest.NewRequest(http.MethodGet, "http://localhost"+tc.path, nil)
		r.RemoteAddr = tc.remote
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("X-Install-Token", tc.key)
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s: got %d want %d", tc.path, w.Code, tc.want)
		}
		if strings.HasSuffix(tc.path, ".js") && (w.Header().Get("Content-Type") != "text/javascript" || w.Body.Len() == 0) {
			t.Errorf("%s: expected an embedded JavaScript module", tc.path)
		}
	}
}

func TestSetupPage(t *testing.T) {
	for _, remote := range []bool{false, true} {
		s := &webInstaller{token: "test-secret", remote: remote}
		w := httptest.NewRecorder()
		s.serveAsset(w, httptest.NewRequest("GET", "/install", nil))
		body := w.Body.String()
		if strings.Contains(body, s.token) == remote {
			t.Fatalf("incorrect setup token exposure for remote=%t", remote)
		}
		nav, panels, ok := strings.Cut(body, "</nav>")
		if !ok || !strings.Contains(body, `type="module" src="/install/setup.js"`) {
			t.Fatal("missing navigation or installer module")
		}
		for _, label := range []string{"应用配置", "数据库配置", "创建管理员", "安装完成"} {
			_, rest, ok := strings.Cut(nav, ">"+label+"</span>")
			if !ok {
				t.Fatalf("missing or misplaced step %s", label)
			}
			nav = rest
		}
		for _, label := range []string{"应用配置", "数据库配置", "创建管理员"} {
			_, rest, ok := strings.Cut(panels, ">"+label+"</span>")
			if !ok {
				t.Fatalf("missing or misplaced panel %s", label)
			}
			panels = rest
		}
		if !strings.Contains(body, `name="confirm" checked required`) ||
			strings.Contains(body, `name="frontend"`) || strings.Contains(body, `name="startDev"`) {
			t.Fatal("unexpected database confirmation or development options")
		}
	}
}

func TestWebInstallSubmission(t *testing.T) {
	s := &webInstaller{root: t.TempDir(), status: webStatus{Step: "plugins"}}
	for _, tc := range []struct {
		body string
		want int
	}{
		{"{}", 409}, {"bad", 400}, {strings.Repeat("x", 16385), 400},
	} {
		r := httptest.NewRequest("POST", "/install/start", strings.NewReader(tc.body))
		w := httptest.NewRecorder()
		s.submit(w, r)
		if w.Code != tc.want {
			t.Errorf("got %d want %d", w.Code, tc.want)
		}
	}
	if s.run(context.Background(), webInput{}) != "confirm" {
		t.Error("missing confirmation")
	}
	for _, password := range []string{"short", "line1\nline2", " passphrase", strings.Repeat("口", 25)} {
		if s.run(context.Background(), webInput{Confirm: true, Username: "admin", AdminPassword: password}) != "admin" {
			t.Error("invalid password accepted")
		}
	}
	if err := os.Mkdir(s.staging(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.staging(), ".env"), []byte("DATABASE_URL=from-previous-run"), 0600); err != nil {
		t.Fatal(err)
	}
	in := webInput{Driver: "mysql", User: "test", Host: "localhost", Database: "other", Port: "3306"}
	if _, problem := s.database(t.Context(), in, false); problem != "pending" {
		t.Errorf("unexpected resume result %q", problem)
	}
}

func TestPublishWebConfig(t *testing.T) {
	s := &webInstaller{root: t.TempDir()}
	if err := os.Mkdir(filepath.Join(s.root, "storage"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.root, ".env")
	stage := filepath.Join(s.root, "pending")
	if err := os.WriteFile(stage, []byte("APP_NAME=First"), 0600); err != nil {
		t.Fatal(err)
	}
	if problem := s.publish(stage); problem != "" {
		t.Fatal(problem)
	}
	if _, err := os.Stat(filepath.Join(s.root, "storage", "installed.lock")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stage, []byte("APP_NAME=Second"), 0600); err != nil {
		t.Fatal(err)
	}
	if problem := s.publish(stage); problem != "files" {
		t.Fatal("overwrote existing configuration")
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "APP_NAME=First" {
		t.Fatal("original settings changed")
	}
}

func TestAirManaged(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "storage", "framework", "air")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if !airManaged(root, filepath.Join(dir, "main")) || airManaged(root, filepath.Join(root, "app")) {
		t.Error("incorrect restart owner")
	}
}

func TestWebInstallStream(t *testing.T) {
	s := &webInstaller{air: true, token: "test", status: webStatus{Step: "migrate"}}
	server := httptest.NewServer(wizardApp(t, s))
	defer server.Close()
	client := server.Client()
	client.Timeout = 5 * time.Second

	connect := func() *http.Response {
		req, _ := http.NewRequest("GET", server.URL+"/install/status", nil)
		req.Header.Set("X-Install-Token", s.token)
		req.Header.Set("Accept", "text/event-stream")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
			res.Body.Close()
			t.Fatalf("unexpected SSE response: %s", res.Status)
		}
		return res
	}
	read := func(lines *bufio.Scanner) webStatus {
		for lines.Scan() {
			if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
				var state webStatus
				if err := json.Unmarshal([]byte(data), &state); err != nil {
					t.Fatal(err)
				}
				return state
			}
		}
		t.Fatalf("missing event: %v", lines.Err())
		return webStatus{}
	}

	first := connect()
	first.Body.Close()
	s.logLine("$ migrate --force")
	res := connect()
	defer res.Body.Close()
	lines := bufio.NewScanner(res.Body)
	if state := read(lines); state.Step != "migrate" || state.Commands != "$ migrate --force\n" {
		t.Fatalf("lost progress on reconnect: %+v", state)
	}
	s.update("failed", "migration")
	if state := read(lines); state.Step != "failed" || state.Error != "migration" {
		t.Fatalf("missing failure: %+v", state)
	}
	for lines.Scan() {
		if lines.Text() != "" {
			t.Fatalf("unexpected event: %s", lines.Text())
		}
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}

	s.update("done", "")
	done := connect()
	defer done.Body.Close()
	if state := read(bufio.NewScanner(done.Body)); state.Step != "done" {
		t.Fatalf("missing completion: %+v", state)
	}
}

func TestWebLoginURL(t *testing.T) {
	ctx := promptContext(t)
	s := &webInstaller{root: t.TempDir(), status: webStatus{Frontend: true}}
	in := webInput{URL: "http://127.0.0.1:8123", Prefix: "/admin"}
	t.Setenv("VITE_ADMIN_PROXY_TARGET", in.URL)
	t.Setenv("VITE_ADMIN_ROUTE_PREFIX", in.Prefix)
	t.Setenv("VITE_API_PROXY_URL", in.URL)
	t.Setenv("VITE_PORT", "8089")
	t.Setenv("VITE_ADMIN_LOGIN_PATH", "/custom/login")
	if got := s.loginURL(ctx, in); got != "http://localhost:8089/#/custom/login" {
		t.Fatalf("login: %q", got)
	}
	t.Setenv("VITE_PORT", "0")
	if s.loginURL(ctx, in) != "" {
		t.Fatal("invalid port accepted")
	}
	t.Setenv("VITE_PORT", "8089")
	t.Setenv("VITE_ADMIN_PROXY_TARGET", "http://localhost:8000")
	if s.loginURL(ctx, in) != "" {
		t.Fatal("redirect to another project")
	}
}

func TestWebOutput(t *testing.T) {
	s := &webInstaller{}
	out := &webOutput{report: s.logLine}
	out.Write([]byte("Migrating `create_"))
	if s.status.Commands != "" {
		t.Fatal("published an unfinished line")
	}
	out.Write([]byte("users`...\r\n1 migration ran.\n启用插"))
	if s.status.Commands != "Migrating `create_users`...\n1 migration ran.\n" {
		t.Fatal("did not stream complete lines")
	}
	out.Write([]byte("件 admin\nPassword: 已创建超级管理员 private-user\n"))
	out.Write([]byte("DATABASE_URL=postgres://private\nEnabling plugin admin: private\n"))
	out.Write([]byte("Progress: resolved 42, reused 10, downloaded 32, added 41\n"))
	want := "Migrating `create_users`...\n1 migration ran.\n启用插件 admin\n已创建超级管理员\nProgress: resolved 42, reused 10, downloaded 32, added 41\n"
	if s.status.Commands != want {
		t.Fatal("incorrect filtering of console output")
	}
	for range 1000 {
		s.logLine("Enabling plugin admin")
	}
	if len(s.status.Commands) > 16<<10 || !strings.HasPrefix(s.status.Commands, "Enabling plugin admin\n") {
		t.Fatal("expected a bounded tail of complete lines")
	}
}
