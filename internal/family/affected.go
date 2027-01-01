package family

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"

	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/recipe"
)

func Affected(ctx context.Context, base string) ([]string, error) {
	git := func(args ...string) ([]byte, error) {
		data, err := exec.CommandContext(ctx, "git", args...).Output()
		if err != nil {
			return nil, fmt.Errorf("git %s: %w", args[0], err)
		}
		return data, nil
	}
	ref, err := git("rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("cannot resolve baseline %q: %w", base, err)
	}
	sha := strings.TrimSpace(string(ref))
	tracked, err := git("diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", sha, "--")
	if err != nil {
		return nil, err
	}
	newFiles, err := git("ls-files", "--others", "--exclude-standard", "-z", "--", "images", "build", "policy", "packages", "cmd", "internal", "rootfs", "tests", ".github")
	if err != nil {
		return nil, err
	}
	paths := strings.Split(string(bytes.Join([][]byte{tracked, newFiles}, nil)), "\x00")
	return affected(paths, func(name string) ([]string, error) {
		old, err := git("show", sha+":"+name)
		if err != nil {
			return nil, err
		}
		next, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		arch := strings.TrimSuffix(path.Base(name), ".lock.toml")
		return debian.ChangedPackages(arch, old, next)
	}), nil
}

func affected(paths []string, changed func(string) ([]string, error)) []string {
	first := len(recipe.Images)
	for _, name := range paths {
		switch {
		case name == "" || strings.HasSuffix(name, ".md"):
			continue
		case name == "packages/trixie/amd64.lock.toml" || name == "packages/trixie/arm64.lock.toml":
			pkgs, err := changed(name)
			if err != nil {
				return slices.Clone(recipe.Images)
			}
			for _, pkg := range pkgs {
				first = min(first, max(0, recipe.PackageLayer(pkg)))
			}
		default:
			idx := slices.IndexFunc(recipe.Images, func(image string) bool {
				return name == "images/"+image+".toml" || name == "build/"+image+".Dockerfile" || name == "policy/"+image+".toml"
			})
			first = min(first, max(0, idx))
		}
	}
	return slices.Clone(recipe.Images[first:])
}
