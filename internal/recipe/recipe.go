package recipe

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

const (
	Base      = "scratch"
	NonrootID = 65532
)

type Recipe struct {
	Name        string    `toml:"name"`
	Suite       string    `toml:"suite"`
	Platforms   []string  `toml:"platforms"`
	User        User      `toml:"user"`
	Packages    []Package `toml:"package"`
	Files       []Entry   `toml:"file"`
	Directories []Entry   `toml:"directory"`
}

type User struct {
	UID int `toml:"uid"`
	GID int `toml:"gid"`
}

type Package struct {
	Name       string   `toml:"name"`
	Reason     string   `toml:"reason"`
	Paths      []string `toml:"paths"`
	Depends    string   `toml:"depends"`
	PreDepends string   `toml:"pre_depends"`
}

type Entry struct {
	Path      string   `toml:"path"`
	Mode      int      `toml:"mode"`
	Reason    string   `toml:"reason"`
	Generator string   `toml:"generator"`
	Inputs    []string `toml:"inputs"`
}

func Decode(r io.Reader) (Recipe, error) {
	var recipe Recipe
	meta, err := toml.NewDecoder(r).Decode(&recipe)
	if err != nil {
		return Recipe{}, err
	}
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		return Recipe{}, fmt.Errorf("unknown field %q", unknown[0])
	}
	for _, key := range meta.Keys() {
		if name := key.String(); name != strings.ToLower(name) {
			return Recipe{}, fmt.Errorf("field %q must be lowercase", name)
		}
	}
	if err := recipe.validate(); err != nil {
		return Recipe{}, err
	}
	return recipe, nil
}

func (r Recipe) validate() error {
	if r.Name != "static" {
		return errors.New("name must be \"static\"")
	}
	if r.Suite != "trixie" {
		return errors.New("suite must be \"trixie\"")
	}
	if len(r.Platforms) != 2 || !slices.Contains(r.Platforms, "linux/amd64") || !slices.Contains(r.Platforms, "linux/arm64") {
		return errors.New("platforms must contain linux/amd64 and linux/arm64 exactly once each")
	}
	if r.User.UID != NonrootID {
		return fmt.Errorf("user.uid must be %d", NonrootID)
	}
	if r.User.GID != NonrootID {
		return fmt.Errorf("user.gid must be %d", NonrootID)
	}
	if err := validatePackages(r.Packages); err != nil {
		return err
	}
	if err := validateEntries("file", r.Files, map[string]Entry{
		"/etc/passwd":        {Mode: 0o644, Generator: "passwd", Inputs: []string{"user.uid", "user.gid"}},
		"/etc/group":         {Mode: 0o644, Generator: "group", Inputs: []string{"user.gid"}},
		"/etc/nsswitch.conf": {Mode: 0o644, Generator: "nsswitch"},
		"/etc/localtime":     {Mode: 0o777, Generator: "localtime", Inputs: []string{"tzdata:/usr/share/zoneinfo/Etc/UTC"}},
		"/etc/ssl/certs/ca-certificates.crt": {
			Mode: 0o644, Generator: "ca-bundle",
			Inputs: []string{"ca-certificates:/usr/share/ca-certificates/mozilla/*.crt"},
		},
	}); err != nil {
		return err
	}
	return validateEntries("directory", r.Directories, map[string]Entry{
		"/home/nonroot":          {Mode: 0o755},
		"/tmp":                   {Mode: 0o1777},
		"/var/lib/dpkg/status.d": {Mode: 0o755},
	})
}

func validatePackages(packages []Package) error {
	required := map[string][]string{
		"base-files":      {"/etc/debian_version", "/etc/os-release", "/usr/lib/os-release"},
		"ca-certificates": {},
		"media-types":     {"/etc/mime.types"},
		"netbase":         {"/etc/ethertypes", "/etc/protocols", "/etc/rpc", "/etc/services"},
		"tzdata":          {"/usr/share/zoneinfo/"},
		"tzdata-legacy":   {"/usr/share/zoneinfo/"},
	}
	seen := make(map[string]bool)
	for i, pkg := range packages {
		if _, ok := required[pkg.Name]; !ok {
			return fmt.Errorf("package[%d].name: %q is not an approved static package", i, pkg.Name)
		}
		if seen[pkg.Name] {
			return fmt.Errorf("package[%d].name: duplicate package %q", i, pkg.Name)
		}
		if strings.TrimSpace(pkg.Reason) == "" {
			return fmt.Errorf("package[%d].reason is required for %q", i, pkg.Name)
		}
		seen[pkg.Name] = true
	}
	for _, name := range slices.Sorted(maps.Keys(required)) {
		if !seen[name] {
			return fmt.Errorf("missing required package %q", name)
		}
	}
	for i, pkg := range packages {
		want := append(required[pkg.Name], "/usr/share/doc/"+pkg.Name+"/copyright")
		slices.Sort(want)
		if !slices.Equal(slices.Sorted(slices.Values(pkg.Paths)), want) {
			return fmt.Errorf("package[%d].paths for %s must contain exactly %q", i, pkg.Name, want)
		}
	}
	return nil
}

func validateEntries(kind string, entries []Entry, required map[string]Entry) error {
	for i, entry := range entries {
		want, ok := required[entry.Path]
		if !ok {
			return fmt.Errorf("%s[%d].path: unexpected or duplicate path %q", kind, i, entry.Path)
		}
		if entry.Mode != want.Mode {
			return fmt.Errorf("%s[%d].mode must be %#o for %s", kind, i, want.Mode, entry.Path)
		}
		if entry.Generator != want.Generator || !slices.Equal(entry.Inputs, want.Inputs) {
			return fmt.Errorf("%s[%d]: unexpected generator or inputs for %s", kind, i, entry.Path)
		}
		if strings.TrimSpace(entry.Reason) == "" {
			return fmt.Errorf("%s[%d].reason is required for %s", kind, i, entry.Path)
		}
		delete(required, entry.Path)
	}
	if len(required) > 0 {
		return fmt.Errorf("missing required %s %q", kind, slices.Sorted(maps.Keys(required))[0])
	}
	return nil
}
