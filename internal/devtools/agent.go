package devtools

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"go.laravel.com/config"

	"go.catchadmin.com/catchadmin/internal/devtools/report"
	"go.catchadmin.com/catchadmin/plugin"
)

const skillEnd = "<!-- catchadmin:end sha256="

func (cmd *command) initAgent(ctx context.Context, r *report.Report) {
	root, err := os.OpenRoot(config.From(ctx).App.BasePath)
	if err != nil {
		r.Fail("read_failed", ".", err.Error())
		return
	}
	defer root.Close()
	skills, err := cmd.agentFiles.ReadDir("skills")
	if err != nil {
		r.Fail("read_failed", "skills", err.Error())
		return
	}
	r.Data = map[string]string{"core": plugin.ContractVersion}
	for _, skill := range skills {
		cmd.installSkill(root, skill.Name(), r)
	}
}

func (cmd *command) installSkill(root *os.Root, skill string, r *report.Report) {
	src := "skills/" + skill + "/SKILL.md"
	name := ".agents/" + src
	data, err := cmd.agentFiles.ReadFile(src)
	if err != nil {
		r.Fail("read_failed", src, err.Error())
		return
	}
	body := strings.ReplaceAll(string(data), "\r\n", "\n")
	next := body + skillFooter(body)

	info, err := root.Lstat(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.Fail("read_failed", name, err.Error())
		return
	}
	var before []byte
	after := next + "\n"
	if info != nil {
		if !info.Mode().IsRegular() {
			r.Conflict(name, "Expected a regular file")
			return
		}
		before, err = root.ReadFile(name)
		if err != nil {
			r.Fail("read_failed", name, err.Error())
			return
		}
		var ok bool
		after, ok = mergeSkill(string(before), next)
		if !ok {
			r.Conflict(name, "Existing file is unmanaged or edited. Preserve local changes outside the CatchAdmin section before retrying.")
			return
		}
	}
	r.Update(name, before, []byte(after))
}

func skillFooter(body string) string {
	return fmt.Sprintf("%s%x -->", skillEnd, sha256.Sum256([]byte(body)))
}

func mergeSkill(current, next string) (string, bool) {
	end := strings.Index(current, skillEnd)
	if end < 0 || strings.Count(current, skillEnd) != 1 {
		return "", false
	}
	footer := skillFooter(strings.ReplaceAll(current[:end], "\r\n", "\n"))
	suffix, ok := strings.CutPrefix(current[end:], footer)
	if !ok {
		return "", false
	}
	if strings.Contains(current, "\r\n") {
		next = strings.ReplaceAll(next, "\n", "\r\n")
	}
	return next + suffix, true
}
