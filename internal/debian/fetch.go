package debian

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"pault.ag/go/debian/deb"

	"github.com/fewerparts/distroless/internal/recipe"
)

type Archive struct {
	Package
	Data []byte
}

type Target struct {
	Architecture string
	LockSHA256   string
	Archives     []Archive
}

func (c cache) fetch(r recipe.Recipe, l lock) (Target, error) {
	lockBytes, err := l.encode()
	if err != nil {
		return Target{}, err
	}
	target := Target{Architecture: l.Architecture, LockSHA256: digest(lockBytes)}
	for _, pkg := range l.Packages {
		i := slices.IndexFunc(repositories, func(repo repository) bool { return repo.codename == pkg.Suite })
		if i < 0 {
			return Target{}, fmt.Errorf("%s: unknown suite %q", pkg.Name, pkg.Suite)
		}
		url := repositories[i].baseURL(l.Snapshot) + pkg.Filename
		data, err := c.get(url, pkg.SHA256, pkg.Size)
		if err != nil {
			return Target{}, fmt.Errorf("%s: %w", pkg.Name, err)
		}
		if err := verifyDeb(data, pkg, r); err != nil {
			return Target{}, fmt.Errorf("%s: %w", pkg.Name, err)
		}
		target.Archives = append(target.Archives, Archive{pkg, data})
	}
	return target, nil
}

func verifyDeb(data []byte, pkg Package, r recipe.Recipe) error {
	archive, err := deb.Load(bytes.NewReader(data), pkg.Filename)
	if err != nil {
		return err
	}
	defer archive.Close()
	control := archive.Control
	if control.Package != pkg.Name || control.Version.String() != pkg.Version || control.Architecture.String() != pkg.Architecture {
		return fmt.Errorf("expected %s %s %s, archive contains %s %s %s",
			pkg.Name, pkg.Version, pkg.Architecture, control.Package, control.Version, control.Architecture)
	}
	var paths []string
	for _, spec := range r.Packages {
		if spec.Name == pkg.Name {
			paths = spec.ForArch(pkg.Architecture).Paths
		}
	}
	if len(paths) == 0 {
		return errors.New("undeclared package")
	}
	for _, file := range r.Files {
		for _, input := range file.Inputs {
			if pattern, ok := strings.CutPrefix(input, pkg.Name+":"); ok {
				paths = append(paths, pattern)
			}
		}
	}
	return checkPaths(archive.Data, paths)
}

func checkPaths(reader *tar.Reader, paths []string) error {
	found := make(map[string]bool)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeSymlink && header.Typeflag != tar.TypeLink {
			continue
		}
		name := "/" + strings.TrimPrefix(header.Name, "./")
		if name != path.Clean(name) {
			return fmt.Errorf("noncanonical archive path %q", header.Name)
		}
		for _, pattern := range paths {
			match, err := path.Match(pattern, name)
			if err != nil {
				return err
			}
			if match || (strings.HasSuffix(pattern, "/") && strings.HasPrefix(name, pattern)) {
				found[pattern] = true
			}
		}
	}
	for _, pattern := range paths {
		if !found[pattern] {
			return fmt.Errorf("no payload for recipe path %s", pattern)
		}
	}
	return nil
}
