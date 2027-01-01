package family

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/recipe"
)

func Inputs(image string) (digest.Digest, error) {
	i := slices.Index(recipe.Images, image)
	if i < 0 {
		return "", fmt.Errorf("unknown image %q", image)
	}
	r, _, err := recipe.Load("images/" + image + ".toml")
	if err != nil {
		return "", err
	}
	if r.Name != image {
		return "", fmt.Errorf("unexpected recipe %s for %s", r.Name, image)
	}
	packages, err := debian.LockedPackages(r)
	if err != nil {
		return "", err
	}
	paths := []string{"go.mod", "go.sum", "packages/keys/debian.gpg"}
	for _, name := range recipe.Images[:i+1] {
		paths = append(paths, "images/"+name+".toml", "build/"+name+".Dockerfile")
	}
	for _, dir := range []string{"cmd/assemble", "internal/builder", "internal/candidate", "internal/debian", "internal/inventory", "internal/oci", "internal/recipe", "internal/rootfs", "internal/tool"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return "", err
		}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
				paths = append(paths, filepath.Join(dir, e.Name()))
			}
		}
	}
	files := map[string]digest.Digest{}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		files[path] = digest.FromBytes(data)
	}
	data, err := json.Marshal(struct {
		Go       string
		Files    map[string]digest.Digest
		Packages map[string][]debian.Package
	}{runtime.Version(), files, packages})
	if err != nil {
		return "", err
	}
	return digest.FromBytes(data), nil
}
