package debian

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/xi2/xz"
	"pault.ag/go/debian/version"

	"github.com/fewerparts/distroless/internal/recipe"
)

type Package struct {
	Name          string `toml:"name"`
	Version       string `toml:"version"`
	Architecture  string `toml:"architecture"`
	Source        string `toml:"source"`
	SourceVersion string `toml:"source_version"`
	Depends       string `toml:"depends,omitempty"`
	PreDepends    string `toml:"pre_depends,omitempty"`
	Suite         string `toml:"suite"`
	Filename      string `toml:"filename"`
	Size          int64  `toml:"size"`
	SHA256        string `toml:"sha256"`
}

var (
	packageName = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]+$`)
	archivePath = regexp.MustCompile(`^pool/(updates/)?main/[a-z0-9+.-]+/[a-z0-9+.-]+/[a-zA-Z0-9.+_~-]+\.deb$`)
)

func (p Package) validate(arch string) error {
	if !slices.ContainsFunc(repositories, func(repo repository) bool { return repo.codename == p.Suite }) {
		return fmt.Errorf("unexpected package suite %q", p.Suite)
	}
	if p.Architecture != arch && p.Architecture != "all" {
		return fmt.Errorf("incompatible package architecture %q for %s", p.Architecture, arch)
	}
	if !packageName.MatchString(p.Name) || !packageName.MatchString(p.Source) {
		return errors.New("invalid binary or source name")
	}
	for _, v := range []string{p.Version, p.SourceVersion} {
		if _, err := version.Parse(v); err != nil {
			return fmt.Errorf("invalid version %q: %w", v, err)
		}
	}
	if !archivePath.MatchString(p.Filename) || path.Clean(p.Filename) != p.Filename {
		return fmt.Errorf("invalid Debian archive path %q", p.Filename)
	}
	if p.Size <= 0 || p.Size > maxPackage || !validDigest.MatchString(p.SHA256) {
		return errors.New("invalid package size or SHA-256")
	}
	return nil
}

func (p Package) checkDependencies(spec recipe.Package) error {
	spec = spec.ForArch(p.Architecture)
	if p.Depends != spec.Depends || p.PreDepends != spec.PreDepends {
		return fmt.Errorf("%s: undeclared or changed dependencies (Depends %q, Pre-Depends %q), review the recipe", p.Name, p.Depends, p.PreDepends)
	}
	return nil
}

func parseCandidate(h textproto.MIMEHeader, suite, arch string) (Package, error) {
	for field, values := range h {
		if len(values) != 1 {
			return Package{}, fmt.Errorf("duplicate package field %s", field)
		}
	}
	p := Package{
		Name: h.Get("Package"), Version: h.Get("Version"), Architecture: h.Get("Architecture"),
		Depends: h.Get("Depends"), PreDepends: h.Get("Pre-Depends"),
		Suite: suite, Filename: h.Get("Filename"), SHA256: h.Get("SHA256"),
	}
	size, err := strconv.ParseInt(h.Get("Size"), 10, 64)
	if err != nil {
		return Package{}, err
	}
	p.Size = size
	p.Source, p.SourceVersion = p.Name, p.Version
	if source := h.Get("Source"); source != "" {
		name, v, hasVersion := strings.Cut(source, " ")
		p.Source = name
		if hasVersion {
			if !strings.HasPrefix(v, "(") || !strings.HasSuffix(v, ")") {
				return Package{}, fmt.Errorf("invalid Source %q", source)
			}
			p.SourceVersion = v[1 : len(v)-1]
		}
	}
	return p, p.validate(arch)
}

func compareVersions(a, b string) int {
	va, _ := version.Parse(a)
	vb, _ := version.Parse(b)
	return version.Compare(va, vb)
}

type selection map[string]Package

func (s selection) addIndex(data []byte, suite, arch string) error {
	stream, err := xz.NewReader(bytes.NewReader(data), 64<<20)
	if err != nil {
		return err
	}
	limited := &io.LimitedReader{R: stream, N: 128 << 20}
	err = s.readPackages(limited, suite, arch)
	if limited.N == 0 {
		return errors.New("uncompressed Packages index exceeds limit")
	}
	return err
}

func (s selection) readPackages(r io.Reader, suite, arch string) error {
	reader := textproto.NewReader(bufio.NewReader(io.MultiReader(r, strings.NewReader("\n\n"))))
	for {
		h, err := reader.ReadMIMEHeader()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := h.Get("Package")
		previous, wanted := s[name]
		if !wanted {
			continue
		}
		next, err := parseCandidate(h, suite, arch)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if previous.Name == "" || compareVersions(next.Version, previous.Version) > 0 {
			s[name] = next
		} else if compareVersions(next.Version, previous.Version) == 0 && next.SHA256 != previous.SHA256 {
			return fmt.Errorf("conflicting archives for %s %s", name, next.Version)
		}
	}
}

func (s selection) packages(wanted []recipe.Package) ([]Package, error) {
	var packages []Package
	for _, spec := range wanted {
		p := s[spec.Name]
		if p.Name == "" {
			return nil, fmt.Errorf("missing package %s in authenticated indexes", spec.Name)
		}
		if err := p.checkDependencies(spec); err != nil {
			return nil, err
		}
		packages = append(packages, p)
	}
	slices.SortFunc(packages, func(a, b Package) int { return strings.Compare(a.Name, b.Name) })
	return packages, nil
}
