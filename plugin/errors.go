package plugin

import (
	"errors"
	"strings"
)

var ErrUnknown = errors.New("unknown plugin")

const (
	MissingDependencies = "missing_dependencies"
	SetupRequired       = "setup"
	Permanent           = "permanent"
	ActiveDependents    = "active_dependents"
)

// ConflictError describes what blocks a plugin state change.
type ConflictError struct {
	Code    string   `json:"code"`
	Plugins []string `json:"plugins,omitempty"`
}

func (e *ConflictError) Error() string {
	switch e.Code {
	case MissingDependencies:
		return "enable dependencies first: " + strings.Join(e.Plugins, ", ")
	case SetupRequired:
		return "initialize this plugin using the CLI"
	case Permanent:
		return "plugin cannot be disabled"
	case ActiveDependents:
		return "active dependents: " + strings.Join(e.Plugins, ", ")
	}
	return "plugin state conflict"
}
