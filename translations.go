package catchadmin

import (
	"bytes"
	"embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	laravel "go.laravel.com"
	"golang.org/x/text/language"

	"go.catchadmin.com/catchadmin/plugin"
)

//go:embed lang/*.json
var translations embed.FS

func registerTranslations(reg *laravel.Registrar, catalog *plugin.Catalog) error {
	core, err := fs.Sub(translations, "lang")
	if err != nil {
		return err
	}
	reg.Translations(core)
	for _, entry := range catalog.Entries() {
		files, id := entry.Plugin.Locales, entry.Manifest.ID
		if files == nil {
			continue
		}
		if id == "core" {
			return fmt.Errorf("catchadmin: locale namespace core is reserved")
		}
		dir := "lang"
		if _, err := fs.Stat(files, dir); errors.Is(err, fs.ErrNotExist) {
			// Earlier plugin scaffolds embedded locales/*.json.
			dir = "locales"
		} else if err != nil {
			return fmt.Errorf("%s translations: %w", id, err)
		}
		root, err := fs.Sub(files, dir)
		if err != nil {
			return fmt.Errorf("%s translations: %w", id, err)
		}
		paths, err := fs.Glob(root, "*.json")
		if err != nil {
			return fmt.Errorf("%s translations: %w", id, err)
		}
		if len(paths) == 0 {
			return fmt.Errorf("%s: no lang/*.json files", id)
		}
		seen := make(map[language.Tag]bool)
		for _, path := range paths {
			tag, err := language.Parse(strings.TrimSuffix(path, ".json"))
			if err != nil {
				return fmt.Errorf("%s %s: %w", id, path, err)
			}
			if seen[tag] {
				return fmt.Errorf("%s %s: duplicate locale %s", id, path, tag)
			}
			seen[tag] = true
		}
		reg.Translations(pluginTranslations{root, id})
	}
	return nil
}

// Laravel merges all packages into one catalog. Prefix each plugin's keys
// while the registrar reads its JSON, leaving plural forms to Laravel.
type pluginTranslations struct {
	fs.FS
	id string
}

func (p pluginTranslations) ReadFile(name string) ([]byte, error) {
	data, err := fs.ReadFile(p.FS, name)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", p.id, name, err)
	}
	var messages map[string]jsontext.Value
	if err := json.Unmarshal(data, &messages); err != nil {
		return nil, fmt.Errorf("%s %s: %w", p.id, name, err)
	}
	if messages == nil {
		return nil, fmt.Errorf("%s %s: expected a JSON object", p.id, name)
	}
	prefixed := make(map[string]jsontext.Value, len(messages))
	for key, value := range messages {
		if strings.TrimSpace(key) == "" || bytes.Contains(value, []byte("{{.")) {
			return nil, fmt.Errorf("%s %s: invalid translation %q, use a key and Laravel :name placeholders", p.id, name, key)
		}
		prefixed[p.id+"."+key] = value
	}
	return json.Marshal(prefixed)
}
