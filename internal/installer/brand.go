package installer

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/lang"
	"golang.org/x/term"
)

// The wordmark is ASCII so a byte offset is also a terminal column.
var brandRows = [...]string{
	"  ____      _       _         _       _           _                 ______",
	" / ___|__ _| |_ ___| |__     / \\   __| |_ __ ___ (_)_ __      ---  / ____/___",
	"| |   / _` | __/ __| '_ \\   / _ \\ / _` | '_ ` _ \\| | '_ \\   ----- / / __/ __ \\",
	"| |__| (_| | || (__| | | | / ___ \\ (_| | | | | | | | | | |    -- / /_/ / /_/ /",
	" \\____\\__,_|\\__\\___|_| |_|/_/   \\_\\__,_|_| |_| |_|_|_| |_|       \\____/\\____/",
}

const (
	installRestart = "CATCHADMIN_INSTALL_RESTART"

	speedStart = 60
	goStart    = 65
	brandWidth = 78
)

func showBrand(ctx context.Context, c *console.Console) {
	out, ok := c.Stderr().(*os.File)
	if !ok || c.Input == nil || os.Getenv(installRestart) == "1" {
		return
	}
	if os.Getenv("TERM") == "dumb" || os.Getenv("CI") != "" || !brandFits(out) {
		return // Keep just the regular wizard heading on small terminals.
	}

	tagline := lang.Get(ctx, "core.install.brand_tagline")
	if os.Getenv("NO_COLOR") != "" {
		fmt.Fprintf(out, "\n %s\n\n %s\n\n", strings.Join(brandRows[:], "\n "), tagline)
		return
	}
	if !animateBrand(ctx, out) {
		return
	}
	fmt.Fprintf(out, "\n \x1b[90m%s\x1b[0m\n\n", tagline)
}

func brandFits(out *os.File) bool {
	width, height, err := term.GetSize(int(out.Fd()))
	return err == nil && width >= brandWidth+2 && height >= 12
}

func animateBrand(ctx context.Context, out *os.File) bool {
	colors := brandColors()
	io.WriteString(out, "\n\x1b[?25l")
	defer io.WriteString(out, "\x1b[?25h")

	// Reveal all three speed lines together, one frame before the G.
	ticker := time.NewTicker(time.Second / 30)
	defer ticker.Stop()
	rewind := fmt.Sprintf("\x1b[%dA\r", len(brandRows))
	prefix := ""
	for visible := 5; ; visible += 5 {
		if _, err := io.WriteString(out, prefix+brandFrame(visible, colors)); err != nil {
			return false
		}
		if visible >= brandWidth {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
		if !brandFits(out) {
			return false // Resizing can reflow the rows. Don't rewind past the banner.
		}
		prefix = rewind
	}
}

func brandFrame(visible int, colors []string) string {
	var frame strings.Builder
	for _, row := range brandRows {
		frame.WriteByte(' ')
		last := ""
		for i := range min(visible, len(row)) {
			if row[i] != ' ' && colors[i] != last {
				last = colors[i]
				frame.WriteString(last)
			}
			frame.WriteByte(row[i])
		}
		frame.WriteString("\x1b[0m\n")
	}
	return frame.String()
}

// CatchAdmin fades from light to deep blue. The speed lines lead into cyan Go.
func brandColors() []string {
	colors := make([]string, brandWidth)
	mode := os.Getenv("COLORTERM")
	indexed := strings.Contains(os.Getenv("TERM"), "256color")
	for x := range colors {
		switch {
		case mode == "truecolor" || mode == "24bit":
			r, g := 156-103*x/speedStart, 204-73*x/speedStart
			if x >= goStart {
				pos := x - goStart
				r, g = 22-22*pos/(brandWidth-goStart-1), 150+66*pos/(brandWidth-goStart-1)
			} else if x >= speedStart {
				r, g = 40, 174
			}
			colors[x] = fmt.Sprintf("\x1b[38;2;%d;%d;255m", r, g)
		case indexed:
			blues := [...]int{153, 111, 75, 69, 33, 39, 45}
			colors[x] = fmt.Sprintf("\x1b[38;5;%dm", blues[x/12])
		case x < speedStart:
			colors[x] = "\x1b[94m"
		default:
			colors[x] = "\x1b[96m"
		}
	}
	return colors
}
