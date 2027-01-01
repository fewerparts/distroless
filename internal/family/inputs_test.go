package family

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/recipe"
)

func TestEffectiveInputs(t *testing.T) {
	t.Chdir("../..")
	dir := t.TempDir()
	for _, name := range []string{"cmd", "internal", "images", "build", "packages"} {
		if err := os.CopyFS(filepath.Join(dir, name), os.DirFS(name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	ids := func() map[string]digest.Digest {
		t.Helper()
		m := map[string]digest.Digest{}
		for _, image := range recipe.Images {
			id, err := Inputs(image)
			if err != nil {
				t.Fatal(err)
			}
			m[image] = id
		}
		return m
	}
	start := ids()
	if _, err := Inputs("../unknown"); err == nil {
		t.Fatal("accepted unknown image")
	}
	for _, tc := range []struct {
		path, pkg string
		want      []string
	}{
		{"images/cc.toml", "", recipe.Images[3:]},
		{"build/base.Dockerfile", "", recipe.Images[2:]},
		{"images/static.toml", "", recipe.Images},
		{"internal/builder/tools.go", "", recipe.Images},
		{"internal/release/catalog.go", "", nil},
		{"internal/builder/context_test.go", "", nil},
		{"packages/trixie/amd64.lock.toml", "libstdc++6", recipe.Images[3:]},
		{"packages/trixie/arm64.lock.toml", "libc6", recipe.Images[1:]},
		{"packages/trixie/arm64.lock.toml", "base-files", recipe.Images},
		{"packages/trixie/arm64.lock.toml", "metadata", nil},
	} {
		t.Run(tc.path+"/"+tc.pkg, func(t *testing.T) {
			before, err := os.ReadFile(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			var after []byte
			if tc.pkg == "" {
				after = append(slices.Clone(before), '\n')
			} else {
				key := `name = "` + tc.pkg + `"`
				want := `sha256 = "`
				if tc.pkg == "metadata" {
					key, want = "[[repository]]", `index_sha256 = "`
				}
				_, section, ok := strings.Cut(string(before), key)
				sha := regexp.MustCompile(want + `[a-f0-9]{64}`).FindString(section)
				if !ok || sha == "" {
					t.Fatal("missing package or checksum")
				}
				after = bytes.Replace(before, []byte(sha), []byte(want+strings.Repeat("a", 64)), 1)
			}
			if err := os.WriteFile(tc.path, after, 0600); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.WriteFile(tc.path, before, 0600); err != nil {
					t.Error(err)
				}
			})
			end := ids()
			var changed []string
			for _, image := range recipe.Images {
				if start[image] != end[image] {
					changed = append(changed, image)
				}
			}
			if !slices.Equal(changed, tc.want) {
				t.Fatalf("got %v, want %v", changed, tc.want)
			}
		})
	}
}
