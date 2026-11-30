//nolint:goconst // explicit strings have explanatory value in tests
package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pastdev/configloader/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestImport(t *testing.T) {
	unmarshal := config.YamlValueTemplateUnmarshal(config.NewTemplate(config.DefaultFuncMap()))

	write := func(t *testing.T, files map[string]string) string {
		t.Helper()
		root := t.TempDir()
		for name, content := range files {
			path := filepath.Join(root, filepath.FromSlash(name))
			err := os.MkdirAll(filepath.Dir(path), 0o700)
			require.NoError(t, err)
			err = os.WriteFile(path, []byte(content), 0o600)
			require.NoError(t, err)
		}
		return root
	}

	load := func(t *testing.T, root string) (map[string]any, error) {
		t.Helper()
		var actual map[string]any
		err := (config.Sources[map[string]any]{
			Sources: []config.SourceLoader{
				config.FileSource{
					Path:      filepath.Join(root, "config.yml"),
					Unmarshal: unmarshal,
				},
			},
		}).Load(&actual)
		return actual, err //nolint:wrapcheck // test helper surfaces the load error as is
	}

	tester := func(t *testing.T, files map[string]string, expected map[string]any) {
		t.Helper()
		actual, err := load(t, write(t, files))
		require.NoError(t, err)
		require.Equal(t, expected, actual)
	}

	errTester := func(t *testing.T, files map[string]string, expected string) {
		t.Helper()
		_, err := load(t, write(t, files))
		require.ErrorContains(t, err, expected)
	}

	t.Run("import yields the parsed file as a map value", func(t *testing.T) {
		tester(t,
			map[string]string{
				"config.yml":          `gitlab: '{{ import "services/gitlab.yml" }}'`,
				"services/gitlab.yml": "url: https://gitlab.example.com\nport: 443\n",
			},
			map[string]any{
				"gitlab": map[string]any{"url": "https://gitlab.example.com", "port": 443},
			})
	})

	t.Run("import yields the parsed file as a list item", func(t *testing.T) {
		tester(t,
			map[string]string{
				"config.yml": `http:
  - '{{ import "services/gitlab.yml" }}'
  - name: github
`,
				"services/gitlab.yml": "name: gitlab\n",
			},
			map[string]any{
				"http": []any{
					map[string]any{"name": "gitlab"},
					map[string]any{"name": "github"},
				},
			})
	})

	t.Run("import of a list is a single nested item", func(t *testing.T) {
		tester(t,
			map[string]string{
				"config.yml": "rules:\n  - '{{ import \"rules.yml\" }}'\n",
				"rules.yml":  "- a\n- b\n",
			},
			map[string]any{"rules": []any{[]any{"a", "b"}}})
	})

	t.Run("importItems splices items into the parent list in order", func(t *testing.T) {
		tester(t,
			map[string]string{
				"config.yml": `rules:
  - action: first
  - '{{ importItems "rules/repo-a.yml" }}'
  - action: deny
  - '{{ importItems "rules/repo-b.yml" }}'
`,
				"rules/repo-a.yml": "- action: a1\n- action: a2\n",
				"rules/repo-b.yml": "- action: b1\n",
			},
			map[string]any{
				"rules": []any{
					map[string]any{"action": "first"},
					map[string]any{"action": "a1"},
					map[string]any{"action": "a2"},
					map[string]any{"action": "deny"},
					map[string]any{"action": "b1"},
				},
			})
	})

	t.Run("importItems of an empty list removes the item", func(t *testing.T) {
		tester(t,
			map[string]string{
				"config.yml": "rules:\n  - '{{ importItems \"rules.yml\" }}'\n  - action: deny\n",
				"rules.yml":  "[]\n",
			},
			map[string]any{"rules": []any{map[string]any{"action": "deny"}}})
	})

	t.Run("imported file is templated relative to itself", func(t *testing.T) {
		root := write(t, map[string]string{
			"config.yml":                 `svc: '{{ import "services/gitlab.yml" }}'`,
			"services/gitlab.yml":        `token: '{{ relativeFile "keys/gitlab.token" }}'`,
			"services/keys/gitlab.token": "secret",
		})
		actual, err := load(t, root)
		require.NoError(t, err)
		require.Equal(t,
			map[string]any{
				"svc": map[string]any{
					"token": filepath.Join(root, "services", "keys", "gitlab.token"),
				},
			},
			actual)
	})

	t.Run("nested imports resolve relative to the importing file", func(t *testing.T) {
		tester(t,
			map[string]string{
				"config.yml":       "rules:\n  - '{{ importItems \"rules/all.yml\" }}'\n",
				"rules/all.yml":    "- '{{ importItems \"repo/a.yml\" }}'\n- '{{ import \"repo/b.yml\" }}'\n",
				"rules/repo/a.yml": "- a1\n- a2\n",
				"rules/repo/b.yml": "b\n",
			},
			map[string]any{"rules": []any{"a1", "a2", "b"}})
	})

	t.Run("the same file may be imported twice", func(t *testing.T) {
		tester(t,
			map[string]string{
				"config.yml": "a: '{{ import \"shared.yml\" }}'\nb: '{{ import \"shared.yml\" }}'\n",
				"shared.yml": "x: 1\n",
			},
			map[string]any{
				"a": map[string]any{"x": 1},
				"b": map[string]any{"x": 1},
			})
	})

	t.Run("import inside a larger string yields a string", func(t *testing.T) {
		tester(t,
			map[string]string{
				"config.yml": `text: 'value: {{ import "shared.yml" }}'`,
				"shared.yml": "x: 1\n",
			},
			map[string]any{"text": `value: {"x":1}`})
	})

	t.Run("import cycle names the chain", func(t *testing.T) {
		errTester(t,
			map[string]string{
				"config.yml": `a: '{{ import "a.yml" }}'`,
				"a.yml":      `b: '{{ import "b.yml" }}'`,
				"b.yml":      `a: '{{ import "a.yml" }}'`,
			},
			"import cycle: config.yml -> a.yml -> b.yml -> a.yml")
	})

	t.Run("self import is a cycle", func(t *testing.T) {
		errTester(t,
			map[string]string{
				"config.yml": `a: '{{ import "config.yml" }}'`,
			},
			"import cycle: config.yml -> config.yml")
	})

	t.Run("importItems as a map value fails", func(t *testing.T) {
		errTester(t,
			map[string]string{
				"config.yml": `rules: '{{ importItems "rules.yml" }}'`,
				"rules.yml":  "- a\n",
			},
			"/rules: importItems must be a list item")
	})

	t.Run("importItems as the root of an imported file fails", func(t *testing.T) {
		errTester(t,
			map[string]string{
				"config.yml": "rules:\n  - '{{ import \"rules.yml\" }}'\n",
				"rules.yml":  `'{{ importItems "more.yml" }}'`,
				"more.yml":   "- a\n",
			},
			"/: importItems must be a list item")
	})

	t.Run("importItems of a non list fails", func(t *testing.T) {
		errTester(t,
			map[string]string{
				"config.yml": "rules:\n  - '{{ importItems \"rules.yml\" }}'\n",
				"rules.yml":  "a: 1\n",
			},
			`importItems: "rules.yml" must hold a list`)
	})

	t.Run("importItems inside a larger string fails", func(t *testing.T) {
		errTester(t,
			map[string]string{
				"config.yml": "rules:\n  - 'x{{ importItems \"rules.yml\" }}'\n",
				"rules.yml":  "- a\n",
			},
			"importItems must be the whole value")
	})

	t.Run("missing file fails", func(t *testing.T) {
		errTester(t,
			map[string]string{
				"config.yml": `a: '{{ import "missing.yml" }}'`,
			},
			`"missing.yml" not found`)
	})

	t.Run("parent directory path fails", func(t *testing.T) {
		errTester(t,
			map[string]string{
				"sub/config.yml": "",
				"config.yml":     `a: '{{ import "../config.yml" }}'`,
			},
			"contains a parent directory segment")
	})
}

func TestImportWithoutFile(t *testing.T) {
	tester := func(t *testing.T, value string, expected string) {
		t.Helper()
		_, err := config.NewTemplate(map[string]any{}).Execute(config.LoadContext{}, "test", value)
		require.ErrorContains(t, err, expected)
	}

	t.Run("import requires a current file", func(t *testing.T) {
		tester(t, `{{ import "a.yml" }}`, "no current file")
	})
}

func TestYamlValueTemplateUnmarshalRootList(t *testing.T) {
	tester := func(t *testing.T, content string, expected []any) {
		t.Helper()
		root := t.TempDir()
		err := os.WriteFile(filepath.Join(root, "more.yml"), []byte("- b\n- c\n"), 0o600)
		require.NoError(t, err)

		var actual []any
		err = config.YamlValueTemplateUnmarshal(config.NewTemplate(map[string]any{}))(
			config.LoadContext{File: filepath.Join(root, "config.yml")},
			[]byte(content),
			&actual)
		require.NoError(t, err)
		require.Equal(t, expected, actual)
	}

	t.Run("importItems splices into a root list", func(t *testing.T) {
		tester(t, "- a\n- '{{ importItems \"more.yml\" }}'\n- d\n", []any{"a", "b", "c", "d"})
	})
}
