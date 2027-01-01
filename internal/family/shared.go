package family

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"

	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/recipe"
)

func Shared(out io.Writer) error {
	var builds []candidate.Summary
	for _, image := range recipe.Images {
		r, raw, err := recipe.Load(filepath.Join("images", image+".toml"))
		if err != nil {
			return err
		}
		targets, err := debian.Inputs(r, "", true, io.Discard)
		if err != nil {
			return err
		}
		c, err := candidate.Inspect(candidate.Inputs{Recipe: raw, Targets: targets}, filepath.Join("out", image))
		if err != nil {
			return fmt.Errorf("%s: %w", image, err)
		}
		builds = append(builds, c.Summary)
	}
	return compare(builds, out)
}

func compare(builds []candidate.Summary, out io.Writer) error {
	if len(builds) != len(recipe.Images) {
		return fmt.Errorf("expected all four images")
	}
	for i, build := range builds {
		if build.Image != recipe.Images[i] || len(build.Platforms) != 2 {
			return fmt.Errorf("expected %s for both platforms", recipe.Images[i])
		}
		for j, arch := range []string{"amd64", "arm64"} {
			p := build.Platforms[j]
			layers := p.OrderedLayers()
			if p.Platform != "linux/"+arch || len(layers) != i+1 {
				return fmt.Errorf("%s: expected linux/%s with %d layers", build.Image, arch, i+1)
			}
			if i > 0 && !slices.Equal(layers[:i], builds[i-1].Platforms[j].OrderedLayers()) {
				return fmt.Errorf("%s linux/%s: shared layer digests differ from %s", build.Image, arch, builds[i-1].Image)
			}
			fmt.Fprintf(out, "%s linux/%s: %d shared layers verified, %s %s\n", build.Image, arch, i, recipe.Layers(build.Image)[i], layers[i].Digest)
		}
	}
	return nil
}
