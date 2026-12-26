package verify

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.catchadmin.com/catchadmin/internal/devtools/report"
)

func (step *verifyStep) run(ctx context.Context, root string, env []string, r *report.Report) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, step.Command[0], step.Command[1:]...)
	cmd.Dir = filepath.Join(root, step.Dir)
	cmd.Env = append(slices.Clone(env), "PWD="+cmd.Dir, "CATCHADMIN_VERIFY_RUNNING=1", "NO_COLOR=1")
	cmd.WaitDelay = 2 * time.Second
	reader, writer := io.Pipe()
	cmd.Stdout, cmd.Stderr = writer, writer
	done := make(chan error, 1)
	go func() {
		err := cmd.Run()
		writer.Close()
		done <- err
	}()

	// Consume both streams without forwarding script output, test logs or environment values.
	var diagnostics []report.Issue
	locations := map[string]report.Issue{}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(nil, 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if step.Name == "go_test" {
			var event struct{ Action, Test, Package, Output string }
			if json.Unmarshal(scanner.Bytes(), &event) != nil {
				continue
			}
			if event.Test != "" && !strings.Contains(event.Test, "/") {
				switch event.Action {
				case "pass", "fail":
					step.Tests++
				case "skip":
					step.SkippedTests++
				}
			}
			if event.Test != "" && event.Action == "output" {
				if d, ok := step.diagnostic(root, event.Output); ok {
					locations[event.Package+"."+event.Test] = d
				}
			}
			if event.Action == "fail" && event.Test != "" && len(diagnostics) < 25 {
				name, _, _ := strings.Cut(event.Test, "/")
				failure := locations[event.Package+"."+event.Test]
				if failure.Path == "" {
					failure = report.Issue{Level: "error", Code: "go_test_failed", Path: step.Dir}
				}
				failure.Message = "Failed test " + event.Package + "." + name
				if !slices.Contains(diagnostics, failure) {
					diagnostics = append(diagnostics, failure)
				}
			}
			if event.Action != "build-output" {
				continue
			}
			line = event.Output
		}
		if len(diagnostics) < 25 {
			if diag, ok := step.diagnostic(root, line); ok && !slices.Contains(diagnostics, diag) {
				diagnostics = append(diagnostics, diag)
			}
		}
	}
	if scanner.Err() != nil {
		_, _ = io.Copy(io.Discard, reader)
	}
	reader.Close()
	err := <-done
	if err == nil && scanner.Err() == nil {
		step.Status = "passed"
		if step.Name == "go_test" && step.Tests == 0 {
			step.skip("No Go tests executed.")
		}
		return
	}
	step.Status = "failed"
	retry := "Run " + strings.Join(step.Command, " ") + " from " + step.Dir + " to see the full diagnostic."
	if len(diagnostics) == 0 || ctx.Err() != nil {
		message := "Command failed."
		switch {
		case ctx.Err() != nil:
			message = "Command timed out or was cancelled."
		case scanner.Err() != nil:
			message = "Command output exceeded the per-line limit."
		case cmd.Process == nil:
			message = "Cannot start " + step.Command[0] + ". Check the working directory and PATH."
		}
		diagnostics = append(diagnostics, report.Issue{Level: "error", Code: step.Name + "_failed", Path: step.Dir, Message: message})
	}
	for _, d := range diagnostics {
		d.Suggestion = retry
		r.Issues = append(r.Issues, d)
	}
}

var commandLocation = regexp.MustCompile(`^\s*([^:\r\n]+\.(?:go|vue|[jt]sx?))[:(](\d+)(?:[:,](\d+))?\)?:\s*(?:error (TS\d+))?`)

func (step *verifyStep) diagnostic(root, line string) (report.Issue, bool) {
	m := commandLocation.FindStringSubmatch(line)
	if m == nil {
		return report.Issue{}, false
	}
	file := m[1]
	if !filepath.IsAbs(file) {
		file = filepath.Join(root, step.Dir, file)
	}
	rel, err := filepath.Rel(root, file)
	if err != nil || !filepath.IsLocal(rel) {
		return report.Issue{}, false
	}
	row, _ := strconv.Atoi(m[2])
	col, _ := strconv.Atoi(m[3])
	message := "Diagnostic from " + step.Name
	if m[4] != "" {
		message = "TypeScript " + m[4]
	}
	return report.Issue{Level: "error", Code: step.Name + "_failed", Path: filepath.ToSlash(rel), Line: row, Column: col, Message: message}, true
}
