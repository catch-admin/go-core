package installer

import (
	"io"
	"os"
	"regexp"
	"strings"
	"testing"

	"go.laravel.com/console"
)

func TestBrandFrames(t *testing.T) {
	stripColor := regexp.MustCompile("\x1b\\[[0-9;]+m")
	for _, tc := range []struct{ term, mode, color string }{
		{"xterm-256color", "truecolor", "\x1b[38;2;"},
		{"xterm-256color", "", "\x1b[38;5;"},
		{"xterm", "", "\x1b[94m"},
	} {
		t.Setenv("TERM", tc.term)
		t.Setenv("COLORTERM", tc.mode)
		colors := brandColors()
		for _, end := range []int{5, speedStart, goStart, 80} {
			frame := brandFrame(end, colors)
			if !strings.Contains(frame, tc.color) {
				t.Fatalf("missing %q color for %s/%s", tc.color, tc.term, tc.mode)
			}
			plain := stripColor.ReplaceAllString(frame, "")
			lines := strings.Split(strings.TrimSuffix(plain, "\n"), "\n")
			if len(lines) != len(brandRows) {
				t.Fatalf("unexpected frame height %d", len(lines))
			}
			for i, row := range brandRows {
				if lines[i] != " "+row[:min(end, len(row))] || len(lines[i]) >= 80 {
					t.Fatalf("misaligned row %d at column %d: %q", i, end, lines[i])
				}
			}
		}
	}
}

func TestBrandSkipsRedirectedOutput(t *testing.T) {
	out, err := os.CreateTemp(t.TempDir(), "install")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("CI", "")
	t.Setenv(installRestart, "")
	showBrand(t.Context(), console.New(strings.NewReader(""), io.Discard, out))
	if n, err := out.Seek(0, io.SeekEnd); err != nil || n != 0 {
		t.Fatalf("banner written to a file: %d bytes, %v", n, err)
	}
}
