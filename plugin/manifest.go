// Package plugin describes CatchAdmin plugins and validates their contributions.
package plugin

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Masterminds/semver/v3"
)

// ContractVersion identifies the plugin contract in snapshots and API documents.
const ContractVersion = "0.1.0"

// Version is retained for plugins built against the original API.
const Version = ContractVersion

var pluginID = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

type Manifest struct {
	ID          string `json:"id"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version"`
	// Deprecated: the host selects the Core module. This value is retained for older clients.
	Core        string            `json:"core,omitempty"`
	Requires    map[string]string `json:"requires,omitempty"`
	Settings    []Setting         `json:"settings,omitempty"`
	Menus       []Menu            `json:"menus,omitempty"`
	Permissions []string          `json:"permissions,omitempty"`

	// PermissionTitles labels standalone actions when importing menu defaults.
	PermissionTitles map[string]string `json:"permission_titles,omitempty"`
	// PermissionMenus places standalone actions under named pages in this plugin or a direct dependency.
	PermissionMenus map[string]string `json:"permission_menus,omitempty"`
	Dependencies    Dependencies      `json:"dependencies,omitzero"`
}

// DecodeManifest reads one manifest. NewCatalog validates it with its dependencies.
func DecodeManifest(r io.Reader) (Manifest, error) {
	var m *Manifest
	if err := json.UnmarshalRead(r, &m, json.RejectUnknownMembers(true)); err != nil {
		return Manifest{}, fmt.Errorf("decode plugin manifest: %w", err)
	}
	if m == nil {
		return Manifest{}, fmt.Errorf("plugin manifest must be an object")
	}
	return *m, nil
}

// ValidID checks the syntax of a manifest ID. Go packages have additional naming rules.
func ValidID(id string) bool { return pluginID.MatchString(id) }

func (m Manifest) validate() (*semver.Version, error) {
	if !ValidID(m.ID) {
		return nil, fmt.Errorf("invalid plugin ID %q", m.ID)
	}
	version, err := semver.StrictNewVersion(strings.TrimPrefix(m.Version, "v"))
	if err != nil {
		return nil, fmt.Errorf("plugin %s version %q: %w", m.ID, m.Version, err)
	}
	for key, title := range m.PermissionTitles {
		if !slices.Contains(m.Permissions, key) || strings.TrimSpace(title) == "" {
			return nil, fmt.Errorf("invalid permission title for %q", key)
		}
	}
	return version, nil
}

func (m Manifest) clone() Manifest {
	m.Requires = maps.Clone(m.Requires)
	m.Dependencies.Plugins = maps.Clone(m.Dependencies.Plugins)
	m.Dependencies.Backend = maps.Clone(m.Dependencies.Backend)
	m.Menus = cloneMenus(m.Menus)
	m.Settings = slices.Clone(m.Settings)
	m.Permissions = slices.Clone(m.Permissions)
	m.PermissionTitles = maps.Clone(m.PermissionTitles)
	m.PermissionMenus = maps.Clone(m.PermissionMenus)
	return m
}

// Setting declares one tab. Its plugin owns the Vue component and configuration API.
type Setting struct {
	Name      string `json:"name"`
	Title     string `json:"title"`
	Component string `json:"component"`
	Sort      int    `json:"sort"`
}

var settingName = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

func (s Setting) validate(owner string) error {
	if !settingName.MatchString(s.Name) || strings.TrimSpace(s.Title) == "" {
		return fmt.Errorf("invalid setting name or title %q", s.Name)
	}
	if !strings.HasPrefix(s.Component, "/plugins/"+owner+"/") || !IsLocalMenuPath(s.Component) || strings.ContainsFunc(s.Component, unicode.IsSpace) {
		return fmt.Errorf("invalid setting component %q", s.Component)
	}
	return nil
}

type Menu struct {
	Name      string       `json:"name"`
	Path      string       `json:"path,omitempty"`
	Component string       `json:"component,omitempty"`
	Title     string       `json:"title"`
	Icon      string       `json:"icon,omitempty"`
	Hidden    bool         `json:"hidden,omitzero"`
	IsIframe  bool         `json:"isIframe,omitzero"`
	Meta      MenuMeta     `json:"meta,omitzero"`
	Actions   []MenuAction `json:"actions,omitempty"`
	Children  []Menu       `json:"children,omitempty"`
}

type MenuAction struct {
	Title      string `json:"title"`
	Permission string `json:"permission"`
}

type MenuMeta struct {
	Link          string `json:"link,omitempty"`
	KeepAlive     bool   `json:"keepAlive,omitzero"`
	IsHideTab     bool   `json:"isHideTab,omitzero"`
	FixedTab      bool   `json:"fixedTab,omitzero"`
	IsFullPage    bool   `json:"isFullPage,omitzero"`
	ShowBadge     bool   `json:"showBadge,omitzero"`
	ShowTextBadge string `json:"showTextBadge,omitempty"`
	ActivePath    string `json:"activePath,omitempty"`
	OpenNewTab    bool   `json:"openNewTab,omitzero"`
}

func (m Menu) FullPath(parent string) string {
	if m.Path == "" {
		return ""
	}
	if path.IsAbs(m.Path) {
		return path.Clean(m.Path)
	}
	return path.Join(parent, m.Path)
}

func (m Menu) validate(fullPath string) error {
	if m.Title == "" {
		return fmt.Errorf("missing title")
	}
	if err := m.Meta.Validate(); err != nil {
		return err
	}
	if m.IsIframe && (m.Meta.Link == "" || !IsIframePath(m.Path)) {
		return fmt.Errorf("iframe requires a link and an /outside/iframe/<name> path")
	}
	if m.Meta.Link != "" {
		if m.Component != "" || len(m.Children) != 0 || len(m.Actions) != 0 {
			return fmt.Errorf("linked menus cannot have a component, children or actions")
		}
		if !m.IsIframe && m.Path != "" {
			return fmt.Errorf("external links use meta.link only")
		}
		return nil
	}
	if strings.TrimSpace(m.Path) != m.Path || strings.HasPrefix(m.Path, "//") || !IsLocalMenuPath(fullPath) {
		return fmt.Errorf("invalid path %q", m.Path)
	}
	if m.Component != "" && !IsLocalMenuPath(m.Component) {
		return fmt.Errorf("invalid component %q", m.Component)
	}
	for _, action := range m.Actions {
		if action.Title == "" {
			return fmt.Errorf("action has no title")
		}
	}
	return nil
}

var (
	ErrMenuLink       = errors.New("link must be an absolute HTTP or HTTPS URL without credentials (max 2048 characters)")
	ErrMenuLinkPort   = errors.New("link has an invalid port")
	ErrMenuActivePath = errors.New("activePath must be a local absolute path (max 255 characters)")
	ErrMenuTextBadge  = errors.New("showTextBadge must contain at most 64 characters")
)

func (m MenuMeta) Validate() error {
	if m.Link != "" {
		u, err := url.Parse(m.Link)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
			strings.Contains(m.Link, "\\") || strings.ContainsFunc(m.Link, unicode.IsSpace) || utf8.RuneCountInString(m.Link) > 2048 {
			return ErrMenuLink
		}
		if port := u.Port(); port != "" {
			if _, err := strconv.ParseUint(port, 10, 16); err != nil {
				return ErrMenuLinkPort
			}
		}
	}
	if m.ActivePath != "" && (!IsLocalMenuPath(m.ActivePath) || utf8.RuneCountInString(m.ActivePath) > 255) {
		return ErrMenuActivePath
	}
	if utf8.RuneCountInString(m.ShowTextBadge) > 64 {
		return ErrMenuTextBadge
	}
	return nil
}

func IsLocalMenuPath(s string) bool {
	return path.IsAbs(s) && path.Clean(s) == s && !strings.ContainsAny(s, ":?#\\%") && !strings.ContainsFunc(s, unicode.IsControl)
}

func IsIframePath(s string) bool {
	slug, ok := strings.CutPrefix(s, "/outside/iframe/")
	return ok && slug != "" && !strings.Contains(slug, "/") && !strings.ContainsFunc(slug, unicode.IsSpace) && IsLocalMenuPath(s)
}

func cloneMenus(menus []Menu) []Menu {
	out := slices.Clone(menus)
	for i := range out {
		out[i].Actions = slices.Clone(out[i].Actions)
		out[i].Children = cloneMenus(out[i].Children)
	}
	return out
}
