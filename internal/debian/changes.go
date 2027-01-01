package debian

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/fewerparts/distroless/internal/recipe"
)

func ChangedPackages(arch string, old, current []byte) ([]string, error) {
	before, err := decodeLock(arch, old)
	if err != nil {
		return nil, err
	}
	after, err := decodeLock(arch, current)
	if err != nil {
		return nil, err
	}
	return changes(before, after, io.Discard), nil
}

func changes(before, after lock, out io.Writer) []string {
	old, next := make(map[string]Package), make(map[string]Package)
	for _, p := range before.Packages {
		old[p.Name] = p
	}
	for _, p := range after.Packages {
		next[p.Name] = p
	}
	names := slices.AppendSeq(slices.Collect(maps.Keys(old)), maps.Keys(next))
	slices.Sort(names)
	var changed []string
	for _, name := range slices.Compact(names) {
		a, b := old[name], next[name]
		if a == b {
			continue
		}
		changed = append(changed, name)
		fmt.Fprintf(out, "  %s: %s\n", name, DescribeChange(a, b))
	}
	return changed
}

func reportChanges(out io.Writer, before, after lock) {
	changed := changes(before, after, out)
	if len(changed) > 0 {
		first := len(recipe.Images)
		for _, name := range changed {
			first = min(first, max(recipe.PackageLayer(name), 0))
		}
		fmt.Fprintf(out, "  affected images: %s (linux/%s)\n", strings.Join(recipe.Images[first:], ", "), after.Architecture)
	} else {
		fmt.Fprintln(out, "  no package changes")
	}
}

func DescribeChange(a, b Package) string {
	if a.Name == "" {
		return "added " + b.Version
	}
	if b.Name == "" {
		return "removed " + a.Version
	}
	var changes []string
	if a.Version != b.Version {
		action := "upgraded"
		if compareVersions(b.Version, a.Version) < 0 {
			action = "downgraded"
		}
		changes = append(changes, action+" "+a.Version+" -> "+b.Version)
	}
	if a.Source != b.Source || a.SourceVersion != b.SourceVersion {
		changes = append(changes, "source "+a.Source+" "+a.SourceVersion+" -> "+b.Source+" "+b.SourceVersion)
	}
	if a.Suite != b.Suite || a.Filename != b.Filename {
		changes = append(changes, "archive "+a.Suite+"/"+a.Filename+" -> "+b.Suite+"/"+b.Filename)
	}
	if a.Architecture != b.Architecture {
		changes = append(changes, "architecture "+a.Architecture+" -> "+b.Architecture)
	}
	if a.Depends != b.Depends || a.PreDepends != b.PreDepends {
		changes = append(changes, fmt.Sprintf("Depends %q -> %q, Pre-Depends %q -> %q", a.Depends, b.Depends, a.PreDepends, b.PreDepends))
	}
	if a.SHA256 != b.SHA256 {
		changes = append(changes, "SHA-256 "+a.SHA256+" -> "+b.SHA256)
	}
	if a.Size != b.Size {
		changes = append(changes, fmt.Sprintf("size %d -> %d", a.Size, b.Size))
	}
	return strings.Join(changes, ", ")
}
