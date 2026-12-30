// Package dependencies shares plugin constraint handling between installation and registration.
package dependencies

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"golang.org/x/mod/module"
)

// Merge returns the effective plugin constraints without changing either declaration.
func Merge(id string, requires, plugins map[string]string) (map[string]string, error) {
	if len(plugins) == 0 {
		return requires, nil
	}
	out := make(map[string]string, len(requires)+len(plugins))
	maps.Copy(out, requires)
	for _, name := range slices.Sorted(maps.Keys(plugins)) {
		constraint := strings.TrimSpace(plugins[name])
		if old, ok := requires[name]; ok && strings.TrimSpace(old) != constraint {
			return nil, fmt.Errorf("plugin %s dependency %s conflicts: Requires %q, Dependencies.Plugins %q", id, name, old, plugins[name])
		}
		out[name] = constraint
	}
	return out, nil
}

// ValidateBackend accepts exact canonical third-party Go module versions only.
func ValidateBackend(id string, backend map[string]string) error {
	for _, name := range slices.Sorted(maps.Keys(backend)) {
		version := backend[name]
		if name == "go.catchadmin.com/catchadmin" || name == "go.laravel.com" ||
			module.Check(name, version) != nil || module.CanonicalVersion(version) != version {
			return fmt.Errorf("plugin %s: invalid backend dependency %s@%s", id, name, version)
		}
	}
	return nil
}
