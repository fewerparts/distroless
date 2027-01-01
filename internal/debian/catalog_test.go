package debian

import (
	"bytes"
	"net/textproto"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/fewerparts/distroless/internal/recipe"
)

func TestRefreshChanges(t *testing.T) {
	t.Chdir("../..")
	for _, arch := range architectures {
		file, err := os.ReadFile(lockPath(arch))
		if err != nil {
			t.Fatal(err)
		}
		prior, err := decodeLock(arch, file)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name         string
			version, sha string
			ok           bool
			count        int
		}{
			{"same", prior.Packages[0].Version, prior.Packages[0].SHA256, true, 0},
			{"upgrade", "1", strings.Repeat("a", 64), true, 1},
			{"downgrade", "1000", strings.Repeat("a", 64), false, 0},
			{"replacement", prior.Packages[0].Version, strings.Repeat("a", 64), false, 0},
		} {
			t.Run(arch+"/"+tc.name, func(t *testing.T) {
				old := prior
				old.Packages = slices.Clone(old.Packages)
				old.Packages[0].SHA256 = tc.sha
				old.Packages[0].Version = tc.version
				data, err := old.encode()
				if err != nil {
					t.Fatal(err)
				}
				changes, err := refreshChanges(arch, data, file)
				if (err == nil) != tc.ok || len(changes) != tc.count {
					t.Fatalf("%v %v", changes, err)
				}
				same, err := SamePackages(arch, data, file)
				if err != nil || same != bytes.Equal(file, data) {
					t.Fatal(same, err)
				}
			})
		}
	}
}

func TestSourceChecksums(t *testing.T) {
	good := " " + strings.Repeat("a", 64) + " 69 sample.dsc\n " + strings.Repeat("b", 64) + " 90 sample.orig.tar.gz"
	for _, tc := range []struct {
		dir, hashes string
		ok          bool
	}{
		{"pool/main/s/sample", good, true},
		{"pool/updates/main/s/sample", good, true},
		{"pool/main/s/other", good, false},
		{"pool/main/../sample", good, false},
		{"pool/main/s/sample", strings.Replace(good, "sample.orig", "../sample.orig", 1), false},
		{"pool/main/s/sample", strings.Replace(good, ".dsc", ".tar", 1), false},
		{"pool/main/s/sample", good + good, false},
		{"pool/main/s/sample", good[3:], false},
	} {
		h := textproto.MIMEHeader{"Package": {"sample"}, "Directory": {tc.dir}, "Checksums-Sha256": {tc.hashes}}
		files, err := sourceFiles(h, "https://snapshot.debian.org/")
		if (err == nil) != tc.ok || tc.ok && len(files) != 2 {
			t.Fatal(tc, err)
		}
	}
}

func TestSourceCatalog(t *testing.T) {
	if os.Getenv("VERIFY_DEBIAN_SOURCES") != "1" {
		t.Skip("requires Debian Snapshot")
	}
	t.Chdir("../..")
	r, _, err := recipe.Load("images/cc.toml")
	if err != nil {
		t.Fatal(err)
	}
	sources, err := Sources(r, false)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	for _, s := range sources {
		count += len(s.Files)
		t.Log(s.Name, s.Version, len(s.Files))
	}
	if len(sources) < 1 || count < 2 {
		t.Fatal("empty catalog")
	}
}
