package release

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"

	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/inventory"
	"github.com/fewerparts/distroless/internal/oci"
)

func (v checks) checkCatalog(s statement, c *candidate.Candidate, files Files, current bool) error {
	if v.destination == "" {
		if s.Format != 1 || s.Destination != "" || s.Inputs != "" || len(s.Sources) != 0 {
			return errors.New("unexpected catalog fields in rehearsal")
		}
		return nil
	}
	if s.Format != 2 || s.Destination != v.destination || current && s.Inputs != v.fingerprint {
		return errors.New("release destination or effective inputs changed")
	}
	if _, err := parseDigest(s.Inputs.String()); err != nil {
		return err
	}
	sources := map[string]bool{}
	for _, src := range s.Sources {
		key := src.Name + " " + src.Version
		if len(src.Files) < 2 || src.Name == "" || src.Version == "" {
			return fmt.Errorf("missing source files for %s", key)
		}
		descriptor := false
		for _, f := range src.Files {
			u, err := url.Parse(f.URL)
			if err != nil || u.Scheme != "https" || u.Host != "snapshot.debian.org" || u.User != nil || !strings.HasPrefix(u.Path, "/archive/") || path.Clean(u.Path) != u.Path || f.Size < 1 {
				return fmt.Errorf("invalid source file for %s", key)
			}
			if _, err := parseDigest("sha256:" + f.SHA256); err != nil {
				return err
			}
			descriptor = descriptor || strings.HasSuffix(u.Path, ".dsc")
		}
		if !descriptor {
			return fmt.Errorf("missing .dsc for %s", key)
		}
		sources[key] = true
	}
	for i, img := range c.Images {
		r := receipt{files: files}
		pkgs, err := r.packages(i)
		if err != nil {
			return err
		}
		for _, pkg := range pkgs {
			if !sources[pkg.Source+" "+pkg.SourceVersion] {
				return fmt.Errorf("missing Debian source for %s %s", pkg.Name, pkg.Version)
			}
			if err := copyrightFile(img, pkg.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyrightFile(img oci.Image, name string) error {
	doc := "/usr/share/doc/" + name
	entries := map[string]inventory.Entry{}
	for _, r := range img.Inventory.Records {
		if strings.HasPrefix(r.Path, "/usr/share/doc/") {
			entries[r.Path] = r.Entry
		}
	}
	owner := name
	if entry := entries[doc]; entry.Type == "symlink" {
		if entry.Target != "gcc-14-base" || entry.Origin.Package == nil || entry.Origin.Package.Name != name {
			return fmt.Errorf("unexpected license link for %s", name)
		}
		owner = entry.Target
	}
	entry := entries["/usr/share/doc/"+owner+"/copyright"]
	if entry.Type != "file" || entry.Size <= 0 || entry.Origin.Package == nil || entry.Origin.Package.Name != owner {
		return fmt.Errorf("missing copyright file for %s", name)
	}
	return nil
}
