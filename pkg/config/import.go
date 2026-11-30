package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pastdev/configloader/pkg/meta"
	"gopkg.in/yaml.v3"
)

// importedItems is the value of a template that is a whole importItems call.
// walk splices its items into the parent list in place of the item.
type importedItems []any

// imported is one import or importItems call of a single template execution.
type imported struct {
	token string
	value any
}

// importer provides the import and importItems template funcs for a single
// Template.Execute. Each call loads a file and returns a placeholder token
// that resolve swaps for the loaded value once the template has rendered.
type importer struct {
	tmpl   *Template
	lc     LoadContext
	values []imported
}

func (i *importer) addFuncs(funcs map[string]any) {
	funcs["import"] = i.importValue
	funcs["importItems"] = i.importItems
}

func (i *importer) importValue(path string) (string, error) {
	value, err := i.load(path)
	if err != nil {
		return "", fmt.Errorf("import: %w", err)
	}
	return i.add(value), nil
}

func (i *importer) importItems(path string) (string, error) {
	value, err := i.load(path)
	if err != nil {
		return "", fmt.Errorf("importItems: %w", err)
	}
	items, ok := value.([]any)
	if !ok {
		return "", fmt.Errorf("importItems: %q must hold a list, not %T", path, value)
	}
	return i.add(importedItems(items)), nil
}

func (i *importer) add(value any) string {
	// the NUL bytes keep the token from matching any text in the template
	token := fmt.Sprintf("\x00configloader-import-%d\x00", len(i.values))
	i.values = append(i.values, imported{token: token, value: value})
	return token
}

// load reads path, relative to the directory of the current file, and
// templates its values with a LoadContext for that file.
func (i *importer) load(path string) (any, error) {
	resolved, err := meta.RelativeFile(i.lc, path)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", path, err)
	}

	chain := i.lc.ImportChain
	if len(chain) == 0 {
		// RelativeFile succeeded so File is set
		file, err := filepath.Abs(i.lc.File)
		if err != nil {
			return nil, fmt.Errorf("abs %q: %w", i.lc.File, err)
		}
		chain = []string{file}
	}
	chain = append(slices.Clone(chain), resolved)
	if slices.Contains(chain[:len(chain)-1], resolved) {
		return nil, fmt.Errorf("import cycle: %s", formatImportChain(chain))
	}

	//nolint:gosec // intent is to allow user specified config file
	b, err := os.ReadFile(resolved)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}

	var doc any
	err = yaml.Unmarshal(b, &doc)
	if err != nil {
		return nil, fmt.Errorf("yamlunmarshal %q: %w", path, err)
	}

	child := i.lc
	child.File = resolved
	child.ImportChain = chain
	doc, err = walkRoot(child, i.tmpl, doc)
	if err != nil {
		return nil, fmt.Errorf("template %q: %w", path, err)
	}
	return doc, nil
}

// resolve swaps the tokens in out for their values. When out is a single
// token, the value itself is returned. Otherwise each import is rendered as
// JSON text and the result is a string.
func (i *importer) resolve(out string) (any, error) {
	trimmed := strings.TrimSpace(out)
	for _, v := range i.values {
		if trimmed == v.token {
			return v.value, nil
		}
	}

	for _, v := range i.values {
		if !strings.Contains(out, v.token) {
			continue
		}
		if _, ok := v.value.(importedItems); ok {
			return nil, fmt.Errorf("importItems must be the whole value")
		}
		b, err := json.Marshal(normalizeDocument(v.value))
		if err != nil {
			return nil, fmt.Errorf("import as text: %w", err)
		}
		out = strings.ReplaceAll(out, v.token, string(b))
	}
	return out, nil
}

// formatImportChain shows chain relative to the directory of its first file.
func formatImportChain(chain []string) string {
	base := filepath.Dir(chain[0])
	names := make([]string, len(chain))
	for i, path := range chain {
		rel, err := filepath.Rel(base, path)
		if err != nil {
			rel = path
		}
		names[i] = filepath.ToSlash(rel)
	}
	return strings.Join(names, " -> ")
}
