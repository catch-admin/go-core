// Package project reads host project metadata and Go source declarations.
package project

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"regexp"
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

// Package specs may include private URLs or local paths. Expose version ranges
// and tags in reports, leaving the original manifest untouched for pnpm.
var npmVersion = regexp.MustCompile(`^(?:workspace:)?[a-zA-Z0-9~^*<=>][0-9a-zA-Z.*<>=~^+| -]*$`)

// PluginFrontend reports the authored workspace manifest, including an empty package.
func PluginFrontend(files fs.FS) (map[string]string, bool, error) {
	data, err := fs.ReadFile(files, "web/package.json")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var pkg *struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil || pkg == nil {
		return nil, false, fmt.Errorf("invalid web/package.json")
	}
	maps.DeleteFunc(pkg.Dependencies, func(_ string, version string) bool { return !npmVersion.MatchString(version) })
	return pkg.Dependencies, true, nil
}
