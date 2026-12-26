package installer

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/console"
	"go.laravel.com/lang"
	"golang.org/x/term"
)

// Laravel's migrate command writes plain status lines to piped stderr.
// Leave confirmations visible before the first migration starts.
type migrationOutput struct {
	ctx     context.Context
	console *console.Console
	spinner *console.Progress
	pending string
	details strings.Builder
	count   int
}

var migrationSummary = regexp.MustCompile(`^[0-9]+ migrations? ran\.$`)

func (m *migrationOutput) Write(data []byte) (int, error) {
	m.pending += string(data)
	for {
		line, rest, ok := strings.Cut(m.pending, "\n")
		if !ok {
			break
		}
		m.pending = rest
		m.line(strings.TrimSuffix(line, "\r"))
	}
	// The child waits for input without printing a newline.
	if strings.HasSuffix(m.pending, "[y/N] ") || strings.HasSuffix(m.pending, "[Y/n] ") {
		io.WriteString(m.console.Stderr(), m.pending)
		m.pending = ""
	}
	return len(data), nil
}

func (m *migrationOutput) line(line string) {
	switch {
	case strings.HasPrefix(line, "Migrating `") && strings.HasSuffix(line, "`..."):
		name := strings.TrimSuffix(strings.TrimPrefix(line, "Migrating `"), "`...")
		m.count++
		m.show(migrationLabel(m.ctx, m.columns(), name))
	case strings.HasPrefix(line, "Loading schema dump `") && strings.HasSuffix(line, "`..."):
		m.show(lang.Get(m.ctx, "core.install.loading_schema"))
	case line == "No pending migrations found." || migrationSummary.MatchString(line):
		// Wait for the child to exit before reporting success.
	case m.spinner == nil:
		fmt.Fprintln(m.console.Stderr(), line)
	default:
		m.details.WriteString(line + "\n")
	}
}

func (m *migrationOutput) show(label string) {
	if m.spinner == nil {
		m.spinner = m.console.Spinner(label)
	} else {
		m.spinner.Message(label)
	}
}

func (m *migrationOutput) finish(err error) {
	if err == nil {
		message := lang.Choice(m.ctx, m.count, "core.install.migrated", "core.install.migrated")
		if columns := m.columns(); columns > 0 && columns < 36 {
			message = lang.Get(m.ctx, "core.install.migrated_short", "count", m.count)
		}
		if m.spinner == nil {
			m.console.Success(message)
		} else {
			m.spinner.Finish(message)
		}
	} else if m.spinner != nil {
		m.spinner.Fail(lang.Get(m.ctx, "core.install.migration_failed"))
	}
	io.WriteString(m.console.Stderr(), m.details.String()+m.pending)
}

func (m *migrationOutput) columns() int {
	if file, ok := m.console.Stderr().(*os.File); ok {
		columns, _, _ := term.GetSize(int(file.Fd()))
		return columns
	}
	return 0
}

// Keep the descriptive end of long names when the timestamp won't fit.
func migrationLabel(ctx context.Context, columns int, name string) string {
	prefix := lang.Get(ctx, "core.install.migrating") + " "
	available := columns - 3 // spinner, space and a spare column
	for _, r := range prefix {
		available--
		if r > 127 {
			available--
		}
	}
	if columns <= 0 || len(name) <= available {
		return prefix + name
	}
	for len(name) > max(0, available-3) {
		_, size := utf8.DecodeRuneInString(name)
		name = name[size:]
	}
	return prefix + "..." + name
}
