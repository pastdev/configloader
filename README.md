# configloader

`configloader` is a go library for loading configuration from multiple sources.

## pkg/config

The [`github.com/pastdev/pkg/config`](./pkg/config) package provides the core configuration loading library.
The library itself is very simple in that it has a single interface ([`SourceLoader`](./pkg/config/config.go)) that can be implemented for any type of source.
These source loader instances are aggregated together in a `Sources` object that can then be used to load and merge multiple sources together.
Subsequent sources will merge their values over the top of any existing values so the latest defined wins.

```go
sources := config.Sources[AppConfig]{
    Sources: []config.SourceLoader{
        config.FileSource{Path: "~/.config/app.yml"},
        config.DirSource{Path: "~/.config/app.d"},
    },
}

var cfg AppConfig
if err := sources.Load(&cfg); err != nil {
    return err
}
```

See the [example](./pkg/config/example_test.go) or [tests](./pkg/config/config_test.go) for more use cases.

### Source paths

`FileSource.Path` and `DirSource.Path` expand a leading `~/` to the current user's home directory (`os.UserHomeDir`):

* only a leading `~/` is expanded; a bare `~` or `~user` is used as is
* if the home directory cannot be determined, the path is used unchanged

### Merge behavior

Config is merged as a generic document before conversion into your target type.
In practice this means:

* maps are merged recursively
* slices are replaced wholesale
* scalars overwrite earlier values
* later sources override earlier sources

This makes nested overlays behave as expected, including inside `map[string]struct`-like configurations.

### DirSource file filtering

`DirSource` only considers files that look like config, so it can safely point at a directory that also holds other files (e.g. a git repo root with a README, `.gitignore`, etc.).

By default, only `*.yml` and `*.yaml` files are loaded.
Subdirectories are always skipped.

You can customize this per-directory by adding a `.configloader` file alongside your config files:

```yaml
include:
  - "*.yml"
  - "*.yaml"
  - "*.json"
exclude:
  - "*.local.yml"
```

* `include` is a whitelist: if present, it replaces the built-in default entirely, and only files matching one of its patterns are eligible
* `exclude` is a blacklist: it removes files from whatever `include` (or the default) already selected
* a file must match `include` **and** not match `exclude` to be loaded — the two lists are independent, not a single ordered gitignore-style list
* patterns are plain [`filepath.Match`](https://pkg.go.dev/path/filepath#Match) globs matched against the file's base name, not its full path
* `.configloader` itself is always skipped, and does not need to be valid YAML for merging — it's only read as filter configuration, never passed through the merge step
* a `.configloader` file that fails to parse causes `Load` to return an error, rather than silently falling back to defaults

### Unmarshaling source documents

By default, [`YamlUnmarshal`](./pkg/config/config.go) is used to decode each source into an intermediate document.

You can replace that with a custom [`UnmarshalFunc`](./pkg/config/config.go) if you would like.
`config.WrapUnmarshal` adapts a `LoadContext` free func like `json.Unmarshal`:

```go
sources := config.Sources[map[string]any]{
    Sources: []config.SourceLoader{
        config.FileSource{
            Path:      "~/.config/configloader.json",
            Unmarshal: config.WrapUnmarshal(json.Unmarshal),
        },
    },
}
```

The `LoadContext` given to an `UnmarshalFunc` carries per-load information (the file being read and the config dirs of the current `Sources`) used by template functions like `relativeFile`.
A custom `UnmarshalFunc` that templates values should pass it along to `config.Walk` or its `Executor`.

### Converting the merged document

After all source documents are merged, the result is converted into your target config object.

By default, [`YamlConvert`](./pkg/config/config.go) is used.
You can replace it if you want different final conversion behavior, for example to respect json tags or UnmarshalJSON methods:

```go
sources := config.Sources[AppConfig]{
    Sources: []config.SourceLoader{
        config.FileSource{Path: "~/.config/app.json"},
    },
    Convert: func(merged any, cfg *AppConfig) error {
        data, err := json.Marshal(merged)
        if err != nil {
            return err
        }
        return json.Unmarshal(data, cfg)
    },
}
```

### Templating

You can also configure your source loaders to pre-process config file values with the go templating engine:

```go
sources := config.Sources[AppConfig]{
    Sources: []config.SourceLoader{
        config.FileSource{
            Path: "/etc/configloader.tmpl.yml",
            Unmarshal: config.YamlValueTemplateUnmarshal(
                config.NewTemplate(config.DefaultFuncMap())),
        },
    },
}
```

`YamlValueTemplateUnmarshal` is intended for document-style destinations such as:

* `*any`
* `*map[any]any`
* `*map[string]any`
* `*[]any`

The `config.DefaultFuncMap()` contains utility functions for accessing secrets from various password managers, the current user, the loader itself, and XDG directories.
It is assembled from these collections, each of which can also be added to a func map on its own:

* [base](#base) — `config.AddBaseFuncs`
* [bitwarden](#bitwarden) — `bitwarden.New().AddFuncs`
* [lastpass](#lastpass) — `lastpass.New().AddFuncs`
* [meta](#meta) — `meta.AddFuncs`
* [xdg](#xdg) — `xdg.AddFuncs`

The [urlfile](#urlfile) collection is not in `config.DefaultFuncMap()`, because it needs an application specific cache directory.

The map can be added to, or replaced with only the collections you need:

```go
funcs := map[string]any{}
config.AddBaseFuncs(funcs)
meta.AddFuncs(funcs)
xdg.AddFuncs(funcs)

unmarshal := config.YamlValueTemplateUnmarshal(config.NewTemplate(funcs))
```

#### Base

`config.AddBaseFuncs` adds:

* `home` — `os.UserHomeDir`
* `user` — `user.Current().Username`, lowercased with any `DOMAIN\` prefix removed
* `userRaw` — `user.Current().Username` as reported by the OS

Each accepts an optional fallback that is used if the OS lookup fails, otherwise they return an error.
They are not XDG bases; see [xdg](#xdg) for those.

```gotemplate
{{ home }}
{{ home "/tmp" }}
{{ user }}
{{ user "nobody" }}
{{ userRaw }}
```

#### Bitwarden

To use the bitwarden template functions, you need to install the [`rbw`](https://github.com/doy/rbw) client.
The template functions assume you have an _active session_ (ie: `rbw unlock`) from which it will obtain the secrets.

#### Lastpass

To use the lastpass template functions, you need to install the [`lastpass-cli`](https://github.com/lastpass/lastpass-cli) client.
The template functions assume you have an _active session_ (ie: `lpass login <USER>`) from which it will obtain the secrets.

#### Meta

`meta.AddFuncs` adds functions that expose metadata from the loader itself:

* `relativeFile`
* `relativeDir`

```gotemplate
{{ relativeFile "keys/gitlab.token" }}
{{ relativeFile "ts/filters/audit.ts" "last" }}
{{ relativeDir "ts" "last" }}
```

`relativeFile` and `relativeDir` take a relative path and an optional string mode.
Mode is one of `this`, `first`, or `last`.
Default is `this` when the argument is omitted.

* `this`: join the path with the directory of the YAML file currently being read
* `first`: walk config dirs in load order and take the first existing match (earliest source wins)
* `last`: same walk, take the last existing match (later overlay wins)

`relativeFile` must resolve to a file.
`relativeDir` must resolve to a directory.
Both functions return an absolute path in every mode.
Unknown modes, absolute input paths, paths containing `..`, and missing matches all error.

Config dirs used by `first` and `last` come from the current `Sources` list, in load order, after [`~/` expansion](#source-paths):

* for `FileSource`, the config dir is `filepath.Dir` of that file
* for `DirSource`, the config dir is the directory itself
* for a source that wraps another (implements `config.WrappedSourceLoader`, such as `cobra.BaseSource`), the config dir of the wrapped source

A later directory can supply the file even when it did not mention the path in YAML.
That overlay case looks like an earlier config naming `{{ relativeFile "ts/filters/audit.ts" "last" }}`, with a later config dir overriding only the file contents.

The same directories are available outside of templates from `Sources.Dirs()`, or from [`ConfigLoader.Dirs()`](#effective-config-dirs) for the sources a cobra command actually loads.

These functions read the `config.LoadContext` of the load in progress, so they are intended to be used through `Sources.Load` (or `FileSource`/`DirSource` `Load`) with `YamlValueTemplateUnmarshal`.
The `LoadContext` is passed explicitly through each load, so concurrent loads are independent.

#### Imports

`config.Template` itself provides `import` and `importItems`, so they are available with any func map (an entry of the same name in the func map replaces them).
They split a large config across files by inserting a parsed file as a value, like Jsonnet's `import`, rather than pasting text.
Because [merging](#merge-behavior) replaces lists, `importItems` is also how a list is split across files.

```yaml
http:
  - '{{ import "services/gitlab.yml" }}'          # the file's value becomes this item
rules:
  - '{{ importItems "rules/repo-a.yml" }}'        # the file's list items join this list in place
  - action: deny
```

* `import PATH` yields the parsed file as one value, wherever the template is
* `importItems PATH` must be a list item, and the file must hold a list; its items are spliced into the parent list in order
* paths resolve relative to the file containing the template, with the same rules as [`relativeFile`](#meta) in `this` mode (no absolute paths or `..`)
* an imported file is parsed as YAML (so JSON works too) and templated with a `LoadContext` for that file, so `relativeFile`, `relativeDir`, and nested imports resolve relative to it
* an import cycle fails with the chain named, such as `import cycle: config.yml -> a.yml -> b.yml -> a.yml`
* the template must be the whole value; inside a larger string, `import` renders the file as JSON text and the value is a string, and `importItems` fails

Imports need a current file, so they fail in a `RawSource`.
When calling `config.Walk` directly on a list, items spliced into that root list are lost, since `Walk` updates in place; `YamlValueTemplateUnmarshal` handles this.

#### urlfile

`urlfile.New(dir).AddFuncs` adds `urlFile`, which downloads a file once and returns the **path** of a cached copy:

```go
cacheHome, err := xdg.CacheHome()
if err != nil {
    return err
}

funcs := config.DefaultFuncMap()
urlfile.New(filepath.Join(cacheHome, "my-app", "url")).AddFuncs(funcs)
```

```gotemplate
{{ urlFile "https://host/path/chain.txt?ref=main" "chain.pem" }}
{{ urlFile "https://host/path/chain.txt?ref=main" "chain.pem" "24h" }}
```

Arguments are the URL, a file name, and an optional TTL (a go duration, default `24h`):

* only `https` URLs with a host are accepted
* the name is required and must be a plain file name, since URLs make poor file names and some consumers pick a parser by extension
* the copy lives at `<dir>/<sha256 of url>/<name>`, so two URLs never collide even with the same name
* a copy younger than the TTL is returned with no network call
* an older or missing copy is downloaded, with a 30 second timeout and a required `200` response
* if a refetch fails and an older copy exists, that copy is returned and a warning is logged, so offline loads keep working
* with no copy, it returns an error naming the URL

Downloads are written to a temporary file in the same directory, synced, then renamed over the cached path, so the cached path either does not exist or holds a complete download.
The content itself is not validated (a captive portal page served with `200` is a complete download), so whatever consumes the file should check it.

Templates are evaluated on every load for every value, so whichever load first sees an expired copy pays for the refetch.

#### XDG

`xdg.AddFuncs` adds XDG helpers:

* `xdgBinHome`
* `xdgCacheHome`
* `xdgConfigDirs`
* `xdgConfigHome`
* `xdgDataDirs`
* `xdgDataHome`
* `xdgStateHome`
* `xdgRuntimeDir`

These functions follow the [XDG Base Directory Specification](https://specifications.freedesktop.org/basedir/latest/) behavior:

* if the corresponding `XDG_*` environment variable is set and non-empty, that value is used
* otherwise the spec-defined default is used
* for values whose default depends on the user's home directory or current user, an optional fallback may be supplied and is used only if that default cannot be determined

Examples:

```gotemplate
{{ xdgConfigHome }}
{{ xdgConfigHome "/tmp/my-app-config" }}
{{ xdgRuntimeDir "/tmp/my-app-runtime" }}
```

For example, `xdgConfigHome` behaves like this:

* use `XDG_CONFIG_HOME` if it is set and non-empty
* otherwise use `$HOME/.config`
* if `$HOME` cannot be determined, use the supplied fallback if one was provided
* otherwise return an error

For `xdgConfigDirs` and `xdgDataDirs`, the spec defaults are fixed values, so fallbacks are generally unnecessary.

## pkg/log

This library uses [`zerolog`](https://github.com/rs/zerolog) for logging.
The `Logger` can be set by consumers as follows:

```go
import (
    "os"

    "github.com/pastdev/configloader/pkg/log"
    "github.com/rs/zerolog"
)

...

    log.Logger = zerolog.New(os.Stderr).
        Level(zerolog.TraceLevel).
        With().
        Timestamp().
        Logger()
```

## pkg/cobra

The [`github.com/pastdev/pkg/cobra`](./pkg/cobra) package provides CLI integration with [cobra](https://github.com/spf13/cobra).
There is 1 mandatory, and 2 optional integration points.

### ConfigLoader

First you need to define your [`ConfigLoader`](./pkg/cobra/config.go) object:

```go
    cfgldr := cobraconfig.ConfigLoader[map[string]any]{
        DefaultSources: config.Sources[map[string]any]{
            Sources: []config.SourceLoader{
                config.FileSource{Path: "/etc/configloader.yml"},
                config.DirSource{Path: "/etc/configloader.d"},
                config.FileSource{Path: "~/.config/configloader.yml"},
                config.DirSource{Path: "~/.config/configloader.d"},
            },
        },
    }
```

You can then pass the config loader to subcommands and call `.Config()` to load and access the config object:

```go
    root.AddCommand(fooCmd(&cfgldr))

...

func fooCmd(cfgldr *cobraconfig.ConfigLoader[map[string]any]) *cobra.Command {
    return &cobra.Command{
        Use:   "foo",
        Short: `Show the value of foo.`,
        RunE: func(_ *cobra.Command, _ []string) error {
            cfg, err := cfgldr.Config()
            if err != nil {
                return fmt.Errorf("get config: %w", err)
            }

            fmt.Printf("foo is [%v]\n", (*cfg)["foo"])
            return nil
        },
    }
}
```

### Config flags

You can use flags to allow your user to replace the `DefaultSources`:

```go
    cfgldr.PersistentFlags(&root).FileSourceVar(
        config.YamlUnmarshal(),
        "config",
        "location of one or more config files")
    
    cfgldr.PersistentFlags(&root).DirSourceVar(
        config.YamlUnmarshal(),
        "config-dir",
        "location of one or more config directories")
```

By default, if the user supplies these flags, they will replace all `DefaultSources`.
If you want to preserve some defaults and overlay user-supplied sources on top of them, mark those defaults as `BaseSource`:

```go
    cfgldr := cobraconfig.ConfigLoader[AppConfig]{
        DefaultSources: config.Sources[AppConfig]{
            Sources: []config.SourceLoader{
                cobraconfig.BaseSource(config.RawSource{
                    Data: []byte(`
name: my-app
port: 8080
`),
                }),
                config.DirSource{Path: "/etc/my-app.d"},
                config.DirSource{Path: "~/.config/my-app.d"},
            },
        },
    }
```

In this example:

* the embedded `RawSource` is always loaded
* the default config directories are loaded only when no explicit config flags are provided
* any explicit `--config` or `--config-dir` sources are loaded after the base source and therefore override it

### Effective config dirs

`ConfigLoader.Dirs()` returns the config directories of the sources that `Config()` loads, in load order, after [`~/` expansion](#source-paths).
It applies the same flag and `BaseSource` rule as `Config()`, so it must be called after the flags are parsed, such as from a command's `RunE`.
This is useful for finding files that sit next to the config but are not config themselves:

```go
    RunE: func(_ *cobra.Command, _ []string) error {
        for _, dir := range cfgldr.Dirs() {
            scripts := filepath.Join(dir, "ts")
            ...
        }
    },
```

With the `BaseSource` example above and `--config-dir ./local.d`, that is only `./local.d`, since the base source is a `RawSource` with no directory.
Without flags, it is `/etc/my-app.d` then `~/.config/my-app.d` expanded.
The directories follow the same rules as the [`relativeFile` and `relativeDir` config dirs](#meta).

### Flag value overrides

You can also bind ordinary cobra flags directly to config overrides.
This is useful when you want to load config from files first, then let explicit CLI flags overlay specific values.

```go
type AppConfig struct {
    Log struct {
        Level string `yaml:"level"`
    } `yaml:"log"`
    Port int `yaml:"port"`
}

...

    cfgldr := cobraconfig.ConfigLoader[AppConfig]{
        DefaultSources: config.Sources[AppConfig]{
            Sources: []config.SourceLoader{
                config.FileSource{Path: "/etc/my-app.yml"},
            },
        },
    }
    
    cfgldr.OverrideFlags(&root).String(
        func(v string, cfg *AppConfig) error {
            cfg.Log.Level = v
            return nil
        },
        "log-level",
        "",
        "log level",
    )
    
    cfgldr.OverrideFlags(&root).Int(
        func(v int, cfg *AppConfig) error {
            cfg.Port = v
            return nil
        },
        "port",
        0,
        "listen port",
    )
```

When `cfgldr.Config()` is called:

* configuration sources are loaded and merged
* override values populated by flags are applied to the loaded config
* the final merged config is returned

### Config subcommand

You can add a `config` subcommand to your root command for printing out the configuration:

```go
    cfg.AddSubCommandTo(&root)
```

Or a use additional options when adding the subcommand:

```go
    cfgldr.AddSubCommandTo(
        &root,
        cobraconfig.WithConfigCommandOutput(
            "json",
            func(w io.Writer, cfg *map[string]any) error {
                err := json.NewEncoder(w).Encode(cfg)
                if err != nil {
                    return fmt.Errorf("format json: %w", err)
                }
                return nil
            },
        ),
        cobraconfig.WithConfigCommandSilenceUsage[map[string]any](true),
    )
```
