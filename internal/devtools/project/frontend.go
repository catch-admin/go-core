// Package project reads host project metadata and Go source declarations.
package project

import (
	"encoding/json/v2"
	"os"
	"path"
	"strings"

	"go.catchadmin.com/catchadmin/internal/devtools/report"
)

func HasFile(root *os.Root, name string) bool {
	info, err := root.Stat(name)
	return err == nil && info.Mode().IsRegular()
}

func FrontendScripts(root *os.Root, dir string, r *report.Report) (string, map[string]string) {
	file := path.Join(dir, "package.json")
	data, err := root.ReadFile(file)
	var pkg struct {
		Manager string            `json:"packageManager"`
		Scripts map[string]string `json:"scripts"`
	}
	if err != nil || json.Unmarshal(data, &pkg) != nil {
		r.Warn("agent_package_unreadable", file, "Could not read package scripts. Check this package.json before running frontend commands.")
		return "", nil
	}
	manager := packageManager(root, dir, pkg.Manager)
	if manager == "" {
		r.Warn("agent_package_manager_unknown", file, "Set packageManager or verify the lockfile to identify the package manager.")
		return "", nil
	}
	return manager, pkg.Scripts
}

func packageManager(root *os.Root, dir, declared string) string {
	if declared != "" {
		name, _, _ := strings.Cut(declared, "@")
		switch name {
		case "npm", "pnpm", "yarn", "bun":
			return name
		}
		return ""
	}
	var manager string
	for lock, name := range map[string]string{
		"package-lock.json": "npm", "npm-shrinkwrap.json": "npm",
		"pnpm-lock.yaml": "pnpm", "yarn.lock": "yarn",
		"bun.lock": "bun", "bun.lockb": "bun",
	} {
		if !HasFile(root, path.Join(dir, lock)) {
			continue
		}
		if manager != "" && manager != name {
			return ""
		}
		manager = name
	}
	return manager
}
