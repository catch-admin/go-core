package installer

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

//go:embed web/*
var wizard embed.FS

const webWorker = "CATCHADMIN_WEB_WORKER"

type webInstaller struct {
	root, token        string
	remote, production bool
	mu                 sync.Mutex
	status             webStatus
	changed            chan struct{}
	restartOnce        sync.Once
	launchDev          bool
	air                bool
}

type webStatus struct {
	Step        string `json:"step"`
	Error       string `json:"error,omitempty"`
	Production  bool   `json:"production"`
	Frontend    bool   `json:"frontend"`
	CanStartDev bool   `json:"canStartDev"`
	LoginURL    string `json:"loginURL,omitempty"`
	Commands    string `json:"commands,omitempty"`
}

// RegisterWeb only takes over the stock server for a fresh checkout. In
// particular a missing or unreachable database never reopens an installed app.
func RegisterWeb(reg *laravel.Registrar) bool {
	cfg, env := reg.Config(), reg.Env()
	root := config.Root()
	if !freshServer(root, os.Args[1:], env) || cfg.Database.URL != "" || cfg.Database.WriteURL != "" || cfg.Database.Default != "" {
		return false
	}
	token := env.String("CATCHADMIN_INSTALL_TOKEN")
	remote := token != ""
	if remote && (len(token) < 32 || !strings.HasPrefix(cfg.App.URL, "https://") || cfg.App.Debug || cfg.App.Env != config.Production) {
		fmt.Fprintln(os.Stderr, "CatchAdmin: remote setup requires production, APP_DEBUG=false, HTTPS APP_URL and a token of at least 32 bytes")
		return false
	}
	if !remote {
		token = rand.Text()
	}
	prod := remote || env.String("APP_ENV") == "production"
	s := &webInstaller{root: root, token: token, remote: remote, production: prod}
	s.status = webStatus{Step: "ready", Production: prod, Frontend: !prod && checkFrontendFiles(root)}
	if exe, err := os.Executable(); err == nil {
		s.air = airManaged(root, exe)
	}
	s.status.CanStartDev = s.status.Frontend && !s.air && canStartDev()
	reg.Middleware(func(m *laravel.Middleware) {
		if s.remote && len(m.TrustedProxies) == 0 {
			// The built-in server speaks HTTP. Only a local TLS terminator
			// may assert the original scheme unless the host trusts others.
			m.TrustedProxies = []string{"127.0.0.1", "::1"}
		}
		if !s.remote {
			m.Global.Replace(middleware.TrustHosts{Hosts: []string{"localhost", "127.0.0.1", "::1"}})
		}
		m.Global.Prepend(web.MiddlewareFunc(s.guard))
	})
	reg.Bare(s.routes)
	return true
}

func (s *webInstaller) routes(r *routing.Router, _ *config.Config) {
	for _, path := range []string{"/install", "/install/style.css", "/install/setup.js", "/install/preview.js", "/install/logo.png"} {
		r.Handle("GET "+path, http.HandlerFunc(s.serveAsset))
	}
	r.Get("/install/status", s.progress)
	r.Handle("POST /install/database", http.HandlerFunc(s.submit))
	r.Handle("POST /install/start", http.HandlerFunc(s.submit))
}

// The host's .air.toml watches .env. Let Air restart its own server first,
// keeping the same fallback timer if the file notification is missed.
func airManaged(root, exe string) bool {
	dir, err := os.Stat(filepath.Join(root, "storage", "framework", "air"))
	if err != nil {
		return false
	}
	parent, err := os.Stat(filepath.Dir(exe))
	return err == nil && os.SameFile(parent, dir)
}

func freshServer(root string, args []string, env *config.Env) bool {
	if len(args) > 0 && args[0] != "serve" && !strings.HasPrefix(args[0], "--port") && !strings.HasPrefix(args[0], "--host") {
		return false
	}
	switch env.String("APP_ENV") {
	case "", "local", "production":
	default:
		return false
	}
	if !env.Bool("CATCHADMIN_WEB_INSTALL", true) {
		return false
	}
	for _, key := range []string{"APP_KEY", "DATABASE_URL", "DB_WRITE_URL", "CATCHADMIN_ADMIN_PASSWORD"} {
		if env.String(key) != "" {
			return false
		}
	}
	for _, name := range []string{".env", "storage/installed.lock"} {
		if _, err := os.Lstat(filepath.Join(root, name)); !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

func loopback(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return host == "localhost" || net.ParseIP(strings.Trim(host, "[]")).IsLoopback()
}

func (s *webInstaller) guard(r *web.Request, next web.Next) *web.Response {
	if s.remote && (!r.IsSecure() || !strings.EqualFold("https://"+r.Host, strings.TrimRight(config.From(r).App.URL, "/"))) {
		return web.Abort(http.StatusForbidden)
	}
	if !s.remote && (!loopback(r.RemoteAddr) || !loopback(r.Host) ||
		r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "") {
		return web.Abort(http.StatusForbidden)
	}
	switch r.URL.Path {
	case "/", "/install/":
		return web.Redirect("/install")
	case "/install", "/install/style.css", "/install/setup.js", "/install/preview.js", "/install/logo.png":
	case "/install/status", "/install/database", "/install/start":
		// A custom header forces cross-origin clients through preflight.
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Install-Token")), []byte(s.token)) != 1 {
			return web.NoContent().WithStatus(http.StatusForbidden)
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || u.Host != r.Host || (u.Scheme != "http" && u.Scheme != "https") || (u.Scheme == "https") != r.IsSecure() {
				return web.NoContent().WithStatus(http.StatusForbidden)
			}
		}
	default:
		return web.NoContent().WithStatus(http.StatusServiceUnavailable)
	}
	policy := "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
	if !s.production {
		policy += "; connect-src 'self' http://localhost:*"
	}
	return next(r).WithHeader("Cache-Control", "no-store").
		WithHeader("Content-Security-Policy", policy).
		WithHeader("X-Content-Type-Options", "nosniff")
}

func (s *webInstaller) serveAsset(w http.ResponseWriter, r *http.Request) {
	name, kind := "index.html", "text/html"
	switch r.URL.Path {
	case "/install/logo.png":
		name, kind = "logo.png", "image/png"
	case "/install/style.css":
		name, kind = "style.css", "text/css"
	case "/install/setup.js", "/install/preview.js":
		name, kind = filepath.Base(r.URL.Path), "text/javascript"
	}
	data, _ := wizard.ReadFile("web/" + name)
	w.Header().Set("Content-Type", kind)
	// Only a directly connected loopback browser gets the CSRF token.
	// The configured remote installation key must never appear in assets.
	if name == "index.html" && !s.remote {
		io.WriteString(w, strings.Replace(string(data), `name="setup-token" content=""`, `name="setup-token" content="`+html.EscapeString(s.token)+`"`, 1))
		return
	}
	w.Write(data)
}

func (s *webInstaller) progress(r *web.Request) *web.Response {
	if r.Header.Get("Accept") != "text/event-stream" {
		s.mu.Lock()
		defer s.mu.Unlock()
		return web.JSON(s.status)
	}
	return web.EventStream{WithoutEndEvent: true, Stream: func(send func(web.Event) error) error {
		for {
			s.mu.Lock()
			if s.changed == nil {
				s.changed = make(chan struct{})
			}
			state, changed := s.status, s.changed
			s.mu.Unlock()
			if err := send(web.Event{Data: state}); err != nil {
				return err
			}
			switch state.Step {
			case "done":
				if !s.air {
					r.AfterResponse(s.restart)
				}
				return nil
			case "ready", "failed":
				return nil
			}
			select {
			case <-r.Context().Done():
				return nil
			case <-changed:
			}
		}
	}}.Response()
}

func (s *webInstaller) restart() {
	s.restartOnce.Do(func() {
		s.mu.Lock()
		dev := s.launchDev
		s.mu.Unlock()
		if err := restart(dev); err != nil {
			fmt.Fprintln(os.Stderr, "CatchAdmin: 请重启应用 / Restart required:", err)
		}
	})
}

func (s *webInstaller) update(step, problem string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.Step, s.status.Error = step, problem
	s.notify()
}

// Each event carries a bounded tail so reconnecting pages can catch up.
func (s *webInstaller) logLine(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.Commands += line + "\n"
	const limit = 16 << 10
	if n := len(s.status.Commands); n > limit {
		_, s.status.Commands, _ = strings.Cut(s.status.Commands[n-limit:], "\n")
	}
	s.notify()
}

// Wake all connected pages. Caller holds mu.
func (s *webInstaller) notify() {
	if s.changed != nil {
		close(s.changed)
		s.changed = nil
	}
}

func (s *webInstaller) submit(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var in webInput
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	if err != nil || json.Unmarshal(body, &in) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	if s.status.Step != "ready" && s.status.Step != "failed" {
		s.mu.Unlock()
		w.WriteHeader(http.StatusConflict)
		return
	}
	previous := s.status
	s.status.Step, s.status.Error = "checking", ""
	if r.URL.Path == "/install/start" {
		s.status.LoginURL, s.status.Commands = "", ""
		s.launchDev = in.StartDev
	}
	s.mu.Unlock()

	if r.URL.Path == "/install/database" {
		defer s.update(previous.Step, previous.Error)
		_, problem := s.database(r.Context(), in, false)
		json.NewEncoder(w).Encode(map[string]string{"error": problem})
		return
	}
	// Keep the application scope, never the request body or credentials.
	server, ok := r.Context().Value(http.ServerContextKey).(*http.Server)
	if !ok {
		s.update("failed", "server")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	app, ok := server.Handler.(*laravel.App)
	if !ok {
		s.update("failed", "server")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	ctx := app.Context(context.Background())
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
		if problem := s.run(ctx, in); problem != "" {
			s.update("failed", problem)
			return
		}
		if in.StartDev {
			s.logLine("$ npm run dev")
		}
		s.update("done", "")
		// Also finish if the browser disconnected before the last event.
		time.AfterFunc(10*time.Second, s.restart)
	}()
	w.WriteHeader(http.StatusAccepted)
	w.Write([]byte("{}"))
}
