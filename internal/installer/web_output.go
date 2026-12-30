package installer

import (
	"regexp"
	"strings"
)

// Both child streams share this writer. os/exec serializes writes, but a write
// may contain several lines or part of one. Only publish known progress lines.
// Errors, prompts, URLs and arbitrary script output can contain credentials.
type webOutput struct {
	report  func(string)
	pending string
}

var progressLine = regexp.MustCompile("^(Migrating `[a-zA-Z0-9_./:-]+`\\.\\.\\.|" +
	`(启用插件|Enabling plugin) [a-zA-Z0-9_./-]+|` +
	`Progress: resolved [0-9]+(, (reused|downloaded|added|removed) [0-9]+)*(, done)?|` +
	`Packages: [+-][0-9]+( [+-][0-9]+)?|Done in [0-9.ms]+( using pnpm v[0-9.]+)?|` +
	`(added [0-9]+ packages?|up to date)(, (and )?audited [0-9]+ packages?)? in [0-9.ms]+|` +
	`found [0-9]+ vulnerabilities|Already up to date|No pending migrations found\.)$`)

func (out *webOutput) Write(data []byte) (int, error) {
	out.pending += string(data)
	for {
		line, rest, ok := strings.Cut(out.pending, "\n")
		if !ok {
			if len(out.pending) > 1024 {
				out.pending = out.pending[:1024]
			}
			return len(data), nil
		}
		out.pending = rest
		line = strings.TrimSpace(line)
		switch {
		case len(line) <= 1024 && (progressLine.MatchString(line) || migrationSummary.MatchString(line)):
			out.report(line)
		case strings.Contains(line, "已创建超级管理员 "):
			out.report("已创建超级管理员")
		case strings.Contains(line, "Created super administrator "):
			out.report("Created super administrator")
		}
	}
}
