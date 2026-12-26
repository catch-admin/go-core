package installer

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/lang"
)

func TestDevAfterInstall(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("dev command fixtures require /bin/sh")
	}
	ctx := promptContext(t)
	for _, key := range []string{"CATCHADMIN_CREATOR", "CATCHADMIN_NO_DEV", "CI", installRestart} {
		t.Setenv(key, "")
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("APP_LOCALE", "en")
	t.Setenv("CATCHADMIN_ADMIN_PASSWORD", "install-only")
	for _, tc := range []struct {
		name, flag, variable, want string
		env                        config.Environment
		noInput, noCLI, fail       bool
	}{
		{name: "Laravel CLI", want: "laravel dev"},
		{name: "npm fallback", noCLI: true, want: "npm run dev"},
		{name: "CLI failure", fail: true, want: "laravel dev"},
		{name: "manual opt-out", flag: "--no-dev"},
		{name: "creator opt-out", variable: "CATCHADMIN_NO_DEV"},
		{name: "older creator", variable: "CATCHADMIN_CREATOR"},
		{name: "backend only", flag: "--skip-frontend"},
		{name: "production", flag: "--prod"},
		{name: "production environment", env: config.Production},
		{name: "test environment", env: config.Testing},
		{name: "non-interactive", noInput: true},
		{name: "CI", variable: "CI"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, bin := t.TempDir(), t.TempDir()
			t.Setenv("PATH", bin)
			if tc.variable != "" {
				t.Setenv(tc.variable, "1")
			}
			for _, name := range []string{"npm", "laravel"} {
				if name == "laravel" && tc.noCLI {
					continue
				}
				script := `#!/bin/sh
[ "$GOWORK" = off ] && [ -z "$CATCHADMIN_ADMIN_PASSWORD$APP_LOCALE$CATCHADMIN_INSTALL_RESTART" ] || exit 2
echo "${0##*/} $*" >> started
`
				if tc.fail {
					script += "exit 1\n"
				}
				if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0755); err != nil {
					t.Fatal(err)
				}
			}
			cmd := New(nil, nil)
			if tc.flag != "" {
				flags := flag.NewFlagSet("catch:install", flag.ContinueOnError)
				cmd.Flags(flags)
				if err := flags.Parse([]string{tc.flag}); err != nil {
					t.Fatal(err)
				}
			}
			var output strings.Builder
			c := console.New(strings.NewReader(""), io.Discard, &output)
			if tc.noInput {
				c.Input = nil
			}
			env := tc.env
			if env == "" {
				env = config.Local
			}
			cmd.startDev(lang.WithLocale(ctx, "en"), c, root, env)
			got, err := os.ReadFile(filepath.Join(root, "started"))
			if tc.want == "" {
				if !os.IsNotExist(err) {
					t.Fatalf("unexpected dev launch %q, %v", got, err)
				}
				return
			}
			if err != nil || string(got) != tc.want+"\n" {
				t.Fatalf("started %q, want %q: %v", got, tc.want, err)
			}
			if !strings.Contains(output.String(), tc.want) || strings.Contains(output.String(), "Installation succeeded") != tc.fail {
				t.Fatalf("unexpected dev output %q", output.String())
			}
		})
	}
}
