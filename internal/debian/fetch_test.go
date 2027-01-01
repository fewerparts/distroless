package debian

import (
	"archive/tar"
	"bytes"
	"path/filepath"
	"testing"

	"github.com/fewerparts/distroless/internal/recipe"
)

func TestFetchRejectsModifiedArchive(t *testing.T) {
	t.Chdir(t.TempDir())
	pkg := Package{Name: "test", Suite: "trixie", Filename: "pool/main/t/test/test.deb", Size: 4, SHA256: digest([]byte("good"))}
	if err := writeFile(filepath.Join(cacheDir, pkg.SHA256), []byte("evil")); err != nil {
		t.Fatal(err)
	}
	_, err := newCache(true).fetch(recipe.Recipe{}, lock{Packages: []Package{pkg}})
	requireError(t, err, "expected SHA-256")
}

func TestSelectedPaths(t *testing.T) {
	contents := func(names ...string) *tar.Reader {
		t.Helper()
		var buf bytes.Buffer
		w := tar.NewWriter(&buf)
		for _, name := range names {
			h := &tar.Header{Name: name, Typeflag: tar.TypeReg}
			if name[len(name)-1] == '/' {
				h.Typeflag = tar.TypeDir
			}
			if err := w.WriteHeader(h); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return tar.NewReader(&buf)
	}
	paths := []string{"/etc/os-release", "/usr/share/zoneinfo/", "/roots/*.crt"}
	reader := contents("./etc/os-release", "./usr/share/zoneinfo/America/Chicago", "./roots/a.crt")
	if err := checkPaths(reader, paths); err != nil {
		t.Fatal(err)
	}
	requireError(t, checkPaths(contents("./etc/os-release", "./usr/share/zoneinfo/"), paths), "zoneinfo/")
	requireError(t, checkPaths(contents("./roots/other/a.crt"), paths[2:]), "*.crt")
	requireError(t, checkPaths(contents("./roots/../a.crt"), paths[2:]), "noncanonical")
}
