package plugin

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
)

// Dependencies extends Requires with explicit plugin and Go module dependencies.
type Dependencies struct {
	Plugins map[string]string `json:"plugins,omitempty"`
	Backend map[string]string `json:"backend,omitempty"`
}

// IsZero preserves the JSON representation of manifests without new declarations.
func (d Dependencies) IsZero() bool { return len(d.Plugins) == 0 && len(d.Backend) == 0 }

func (m Manifest) dependencies(versions map[string]*semver.Version) ([]string, error) {
	deps := slices.Sorted(maps.Keys(m.Requires))
	for _, id := range deps {
		version, ok := versions[id]
		if !ok {
			return nil, fmt.Errorf("plugin %s requires missing plugin %s", m.ID, id)
		}
		if err := satisfies(m.Requires[id], version); err != nil {
			return nil, fmt.Errorf("plugin %s requires %s: %w", m.ID, id, err)
		}
	}
	return deps, nil
}

func satisfies(requirement string, version *semver.Version) error {
	if strings.TrimSpace(requirement) == "" {
		return fmt.Errorf("empty version constraint")
	}
	allowed, err := semver.NewConstraint(requirement)
	if err != nil {
		return err
	}
	if !allowed.Check(version) {
		return fmt.Errorf("version %s does not satisfy %q", version, requirement)
	}
	return nil
}

// An earlier ID can become ready after each selection.
func sortedPlugins(ids []string, dependencies map[string][]string) ([]string, error) {
	done := make(map[string]bool, len(ids))
	blockedBy := func(id string) string {
		for _, dep := range dependencies[id] {
			if !done[dep] {
				return dep
			}
		}
		return ""
	}

	var order []string
	for len(ids) > 0 {
		next := slices.IndexFunc(ids, func(id string) bool { return blockedBy(id) == "" })
		if next < 0 {
			return nil, dependencyCycle(ids[0], blockedBy)
		}
		id := ids[next]
		done[id] = true
		order = append(order, id)
		ids = slices.Delete(ids, next, next+1)
	}
	return order, nil
}

func dependencyCycle(id string, blockedBy func(string) string) error {
	var path []string
	for {
		if i := slices.Index(path, id); i >= 0 {
			return fmt.Errorf("plugin dependency cycle: %s", strings.Join(append(path[i:], id), " -> "))
		}
		path = append(path, id)
		id = blockedBy(id)
	}
}
