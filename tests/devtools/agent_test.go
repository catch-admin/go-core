package devtools_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.catchadmin.com/catchadmin/plugin"
)

const agentCommand = "catch:agent:init --json"

func TestAgentInit(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	skills := []string{
		"api", "crud", "dictionary", "excel", "file",
		"frontend", "permission", "plugin", "schedule", "testing",
	}
	preview := c.Command(agentCommand + " --dry-run").AssertSuccessful()
	var report struct {
		DryRun bool `json:"dry_run"`
		Data   struct{ Core string }
		Files  []struct{ Path, Action string }
	}
	if err := json.Unmarshal([]byte(preview.Stdout), &report); err != nil || !report.DryRun || report.Data.Core != plugin.ContractVersion || len(report.Files) != len(skills) {
		t.Fatalf("unexpected preview %s, %v", preview.Stdout, err)
	}
	for i, file := range report.Files {
		if file.Action != "create" || file.Path != ".agents/skills/catchadmin-"+skills[i]+"/SKILL.md" {
			t.Fatal(file)
		}
	}
	for _, name := range []string{"AGENTS.md", ".agents"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("preview wrote %s: %v", name, err)
		}
	}
	c.Command(agentCommand).AssertSuccessful().AssertOutputContains("created")
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("install wrote AGENTS.md: %v", err)
	}
	for _, task := range skills {
		name := "catchadmin-" + task
		path := ".agents/skills/" + name + "/SKILL.md"
		skill := readAgentFile(t, root, path)
		if !strings.HasPrefix(skill, "---\nname: "+name+"\ndescription: ") {
			t.Errorf("invalid skill %s", name)
		}
	}
	again := c.Command(agentCommand).AssertSuccessful()
	if strings.Count(again.Stdout, `"unchanged"`) != len(skills) {
		t.Fatal(again.Stdout)
	}
}

func TestAgentInitIgnoresProjectInstructions(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	files := map[string]string{
		"AGENTS.md":                    "# Team rules\r\n<!-- catchadmin:begin -->\r\nEdited guide\r\n",
		"AGENTS.override.md":           "Local override",
		".agents/skills/team/SKILL.md": "Team skill",
		"frontend/package.json":        "{",
	}
	for name, content := range files {
		writeAgentFile(t, root, name, content)
	}
	for _, flags := range []string{" --dry-run", ""} {
		c.Command(agentCommand + flags).AssertSuccessful().AssertOutputContains(`"issues":[]`).AssertOutputMissing("AGENTS.md")
		for name, content := range files {
			if readAgentFile(t, root, name) != content {
				t.Fatalf("modified %s", name)
			}
		}
	}
}

func oldSkill(body string) string {
	return fmt.Sprintf("%s<!-- catchadmin:end sha256=%x -->\n", body, sha256.Sum256([]byte(body)))
}

func TestAgentInitUpdatesUnmodifiedSkill(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	const skill = ".agents/skills/catchadmin-crud/SKILL.md"
	const notes = "\r\nLocal notes\r\n"
	previous := oldSkill("---\nname: catchadmin-crud\n---\nOld skill\n")
	writeAgentFile(t, root, skill, strings.ReplaceAll(previous, "\n", "\r\n")+notes)
	result := c.Command(agentCommand).AssertSuccessful()
	if strings.Count(result.Stdout, `"updated"`) != 1 {
		t.Fatal(result.Stdout)
	}
	got := readAgentFile(t, root, skill)
	if !strings.HasSuffix(got, notes) || strings.Contains(got, "Old skill") || strings.Count(got, "<!-- catchadmin:end") != 1 || strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Fatalf("bad upgrade: %q", got)
	}
	c.Command(agentCommand).AssertSuccessful().AssertOutputMissing(`"updated"`)
}

func TestAgentConflictStopsInstall(t *testing.T) {
	const skill = ".agents/skills/catchadmin-plugin/SKILL.md"
	for _, tc := range []struct{ name, content string }{
		{"custom skill", "---\nname: catchadmin-plugin\n---\nTeam content\n"},
		{"edited skill", "Edit\n<!-- catchadmin:end sha256=bad -->\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			c := newClient(t, root)
			writeAgentFile(t, root, skill, tc.content)
			for _, flags := range []string{" --dry-run", ""} {
				c.Command(agentCommand + flags).AssertFailed().AssertOutputContains("file_conflict").
					AssertOutputContains(skill).AssertOutputContains(`"action":"conflict"`)
			}
			if readAgentFile(t, root, skill) != tc.content {
				t.Fatal("overwrote local edits")
			}
			if _, err := os.Stat(filepath.Join(root, ".agents/skills/catchadmin-crud")); !os.IsNotExist(err) {
				t.Fatalf("partial install: %v", err)
			}
		})
	}
}

func TestAgentInitKeepsLocalEditsOnUpgrade(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	c.Command(agentCommand).AssertSuccessful()
	const skill = ".agents/skills/catchadmin-crud/SKILL.md"
	edited := strings.Replace(readAgentFile(t, root, skill), "description: ", "description: Local ", 1)
	writeAgentFile(t, root, skill, edited)
	const other = ".agents/skills/catchadmin-plugin/SKILL.md"
	previous := oldSkill("---\nname: catchadmin-plugin\n---\nOld skill\n")
	writeAgentFile(t, root, other, previous)
	c.Command(agentCommand).AssertFailed().AssertOutputContains("file_conflict").AssertOutputContains(`"action":"update"`)
	if readAgentFile(t, root, skill) != edited || readAgentFile(t, root, other) != previous {
		t.Fatal("applied part of a conflicting upgrade")
	}
}

func readAgentFile(t *testing.T, root, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeAgentFile(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}
