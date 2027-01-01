package debian

import (
	"fmt"
	"io"
	"slices"

	"github.com/fewerparts/distroless/internal/recipe"
)

func LockedPackages(r recipe.Recipe) (map[string][]Package, error) {
	all, err := catalog(r)
	if err != nil {
		return nil, err
	}
	pair, err := readPair(all)
	if err != nil {
		return nil, err
	}
	packages := map[string][]Package{}
	for _, l := range pair {
		packages[l.Architecture] = l.forImage(r).Packages
	}
	return packages, nil
}

func refreshChanges(arch string, prior, current []byte) ([]string, error) {
	old, err := decodeLock(arch, prior)
	if err != nil {
		return nil, err
	}
	now, err := decodeLock(arch, current)
	if err != nil {
		return nil, err
	}
	if len(old.Packages) != len(now.Packages) {
		return nil, fmt.Errorf("package set changed on %s, review the recipe", arch)
	}
	var updates []string
	for i, a := range old.Packages {
		b := now.Packages[i]
		if a == b {
			continue
		}
		if a.Name != b.Name || a.Architecture != b.Architecture || a.Source != b.Source || compareVersions(b.Version, a.Version) < 0 || compareVersions(b.SourceVersion, a.SourceVersion) < 0 ||
			(a.Version == b.Version && a.SHA256 != b.SHA256) {
			return nil, fmt.Errorf("%s %s needs manual review: %s", arch, a.Name, DescribeChange(a, b))
		}
		updates = append(updates, fmt.Sprintf("%s %s — %s", arch, a.Name, DescribeChange(a, b)))
	}
	return updates, nil
}

func SamePackages(arch string, data, current []byte) (bool, error) {
	old, err := decodeLock(arch, data)
	if err != nil {
		return false, err
	}
	now, err := decodeLock(arch, current)
	if err != nil {
		return false, err
	}
	return slices.Equal(old.Packages, now.Packages), nil
}

type Proposal struct {
	Changes []string
	Images  []string
	Locks   map[string][]byte
	after   []lock
}

func Propose(r recipe.Recipe) (Proposal, error) {
	before, after, err := resolveUpdate(r, "")
	if err != nil {
		return Proposal{}, err
	}
	return proposal(before, after)
}

func proposal(before, after []lock) (Proposal, error) {
	p := Proposal{Locks: map[string][]byte{}, after: after}
	first := len(recipe.Images)
	for i, l := range after {
		old, err := before[i].encode()
		if err != nil {
			return Proposal{}, err
		}
		data, err := l.encode()
		if err != nil {
			return Proposal{}, err
		}
		lines, err := refreshChanges(l.Architecture, old, data)
		if err != nil {
			return Proposal{}, err
		}
		p.Changes = append(p.Changes, lines...)
		p.Locks[l.Architecture] = data
		for _, name := range changes(before[i], l, io.Discard) {
			first = min(first, max(0, recipe.PackageLayer(name)))
		}
	}
	p.Images = slices.Clone(recipe.Images[first:])
	return p, nil
}

func (p Proposal) Targets(r recipe.Recipe) ([]Target, error) {
	var targets []Target
	for _, l := range p.after {
		target, err := newCache(false).fetch(r, l.forImage(r))
		if err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	return targets, nil
}
