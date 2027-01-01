package debian

import (
	"bytes"
	"os"
	"slices"
	"testing"

	"github.com/fewerparts/distroless/internal/recipe"
)

func TestFamilyLocks(t *testing.T) {
	t.Chdir("../..")
	all, _, err := recipe.Load("images/cc.toml")
	if err != nil {
		t.Fatal(err)
	}
	locks, err := readPair(all)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range locks {
		if len(l.Packages) != 14 {
			t.Fatal("incomplete catalog")
		}
		prev, err := os.ReadFile("tests/release/previous/" + l.Architecture + ".lock.toml")
		if err != nil {
			t.Fatal(err)
		}
		older, err := decodeLock(l.Architecture, prev)
		if err != nil {
			t.Fatal(err)
		}
		if len(older.Packages) != len(l.Packages) {
			t.Fatal("incomplete seed lock")
		}
		raw, _ := l.encode()
		other := l
		other.Packages = slices.Clone(l.Packages)
		for i, p := range other.Packages {
			if p.Name == "libstdc++6" {
				other.Packages[i].SHA256 = digest([]byte("new archive"))
			}
			if p.Name == "zlib1g" || p.Name == "libstdc++6" {
				spec := all.Packages[slices.IndexFunc(all.Packages, func(x recipe.Package) bool { return x.Name == p.Name })]
				if p.checkDependencies(spec) != nil {
					t.Error("wrong native dependency", p.Name)
				}
				if l.Architecture == "arm64" {
					p.Architecture = "amd64"
				} else {
					p.Architecture = "arm64"
				}
				if p.checkDependencies(spec) == nil {
					t.Error("accepted other platform's dependencies")
				}
			}
		}
		changed, _ := other.encode()
		pkgs, err := ChangedPackages(l.Architecture, raw, changed)
		if err != nil || !slices.Equal(pkgs, []string{"libstdc++6"}) {
			t.Fatal(pkgs, err)
		}
		for _, name := range recipe.Images {
			r, _, err := recipe.Load("images/" + name + ".toml")
			if err != nil {
				t.Fatal(err)
			}
			a, _ := l.forImage(r).encode()
			b, _ := other.forImage(r).encode()
			if (name == "cc") == bytes.Equal(a, b) {
				t.Errorf("%s: wrong lock impact from a cc-only change", name)
			}
		}
	}
}
