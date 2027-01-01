package debian

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

func reportChanges(out io.Writer, image string, before, after lock) {
	old, next := make(map[string]Package), make(map[string]Package)
	for _, p := range before.Packages {
		old[p.Name] = p
	}
	for _, p := range after.Packages {
		next[p.Name] = p
	}
	names := slices.AppendSeq(slices.Collect(maps.Keys(old)), maps.Keys(next))
	slices.Sort(names)
	changed := false
	for _, name := range slices.Compact(names) {
		a, b := old[name], next[name]
		if a == b {
			continue
		}
		changed = true
		fmt.Fprintf(out, "  %s: %s\n", name, DescribeChange(a, b))
	}
	if changed {
		fmt.Fprintf(out, "  affected image: %s (linux/%s)\n", image, after.Architecture)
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
