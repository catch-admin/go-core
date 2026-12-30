package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.laravel.com/console"
)

func TestInstallFrontendProgress(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("package manager fixtures require /bin/sh")
	}
	ctx := promptContext(t)
	bin := t.TempDir()
	for _, name := range []string{"npm", "pnpm"} {
		const script = `#!/bin/sh
tool=${0##*/}
echo "$tool $*"
echo "$tool warning" >&2
echo "$tool $*" > called
if [ "$tool" = "$FAIL_TOOL" ]; then
  echo "$tool error" >&2
  exit 1
fi
`
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	for _, tc := range []struct {
		name, fail string
		existing   bool
	}{
		{"fresh", "", false},
		{"retry", "", true},
		{"npm failure", "npm", false},
		{"pnpm failure", "pnpm", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FAIL_TOOL", tc.fail)
			root := t.TempDir()
			frontend := filepath.Join(root, "frontend")
			if err := os.Mkdir(frontend, 0755); err != nil {
				t.Fatal(err)
			}
			npm := "npm ci"
			if tc.existing {
				if err := os.Mkdir(filepath.Join(root, "node_modules"), 0755); err != nil {
					t.Fatal(err)
				}
				npm = "npm install --no-save"
			}
			const pnpm = "pnpm install --frozen-lockfile"
			var log strings.Builder
			err := installFrontend(ctx, console.New(nil, &log, &log), root, "8008", nil)
			if got, readErr := os.ReadFile(filepath.Join(root, "called")); readErr != nil || string(got) != npm+"\n" {
				t.Fatalf("npm command %q: %v", got, readErr)
			}
			got, readErr := os.ReadFile(filepath.Join(frontend, "called"))
			if tc.fail == "npm" {
				if !os.IsNotExist(readErr) {
					t.Fatal("ran pnpm after npm failed")
				}
			} else if readErr != nil || string(got) != pnpm+"\n" {
				t.Fatalf("pnpm command %q: %v", got, readErr)
			}
			if tc.fail == "" {
				if err != nil || log.String() != "依赖安装完成\n" {
					t.Fatalf("unexpected install output %q: %v", log.String(), err)
				}
				return
			}
			failed := npm
			if tc.fail == "pnpm" {
				failed = pnpm
			}
			want := "依赖安装失败\n" + failed + "\n" + tc.fail + " warning\n" + tc.fail + " error\n"
			if err == nil || !strings.Contains(err.Error(), failed) || log.String() != want {
				t.Fatalf("unexpected error output %q: %v", log.String(), err)
			}
		})
	}
}

func TestWebPackageOutput(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("package manager fixture requires /bin/sh")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
echo 'up to date, audited 1 package in 196ms'
echo 'Progress: resolved 7, reused 3, downloaded 4, added 7, done' >&2
echo 'https://user:secret@example.test' >&2
`
	if err := os.WriteFile(filepath.Join(dir, "npm"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	s := &webInstaller{}
	if _, err := runPackageManager(t.Context(), s.logLine, dir, "npm", "ci"); err != nil {
		t.Fatal(err)
	}
	if s.status.Commands != "$ npm ci\nup to date, audited 1 package in 196ms\nProgress: resolved 7, reused 3, downloaded 4, added 7, done\n" {
		t.Fatal("missing or unfiltered package manager output")
	}
}
