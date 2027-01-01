package family

import (
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/recipe"
)

func TestAffected(t *testing.T) {
	const lock = "packages/trixie/arm64.lock.toml"
	for _, tc := range []struct {
		label           string
		files, packages []string
		want            []string
	}{
		{"cc recipe", []string{"images/cc.toml"}, nil, []string{"cc"}},
		{"shared static", []string{"images/static.toml"}, nil, recipe.Images},
		{"shared glibc", []string{"images/base-nossl.toml"}, nil, recipe.Images[1:]},
		{"cc only package", []string{lock}, []string{"libstdc++6"}, []string{"cc"}},
		{"package union", []string{lock, "images/cc.toml"}, []string{"libgomp1", "libssl3t64"}, recipe.Images[2:]},
		{"static package", []string{lock}, []string{"tzdata"}, recipe.Images},
		{"no effective change", []string{lock, "README.md"}, nil, nil},
		{"builder pin", []string{"internal/builder/tools.go"}, nil, recipe.Images},
		{"generator", []string{"internal/rootfs/generate.go"}, nil, recipe.Images},
		{"unknown package", []string{lock}, []string{"unreviewed"}, recipe.Images},
		{"unknown path", []string{"build/other"}, nil, recipe.Images},
	} {
		t.Run(tc.label, func(t *testing.T) {
			got := affected(tc.files, func(string) ([]string, error) { return tc.packages, nil })
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
	if got := affected([]string{lock}, func(string) ([]string, error) { return nil, errors.New("unreadable") }); !slices.Equal(got, recipe.Images) {
		t.Fatal("an uncertain lock must select the entire catalog")
	}
}

func TestSharedLayers(t *testing.T) {
	var builds []candidate.Summary
	for i, image := range recipe.Images {
		b := candidate.Summary{Image: image}
		for _, arch := range []string{"amd64", "arm64"} {
			p := candidate.Platform{Platform: "linux/" + arch}
			for _, id := range recipe.Layers(image) {
				p.Layers = append(p.Layers, candidate.Layer{Digest: id + "-" + arch, DiffID: arch + "-" + id})
			}
			if i == 0 {
				p.Layer, p.DiffID, p.Layers = p.Layers[0].Digest, p.Layers[0].DiffID, nil
			}
			b.Platforms = append(b.Platforms, p)
		}
		builds = append(builds, b)
	}
	if err := compare(builds, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := compare(builds[:3], io.Discard); err == nil {
		t.Error("accepted missing image")
	}
	for i := range 2 {
		layer := &builds[3].Platforms[i].Layers[1]
		saved := *layer
		layer.Digest = "changed"
		if err := compare(builds, io.Discard); err == nil {
			t.Error("accepted mismatched compressed layer")
		}
		*layer = saved
		layer.DiffID = "changed"
		if err := compare(builds, io.Discard); err == nil {
			t.Error("accepted mismatched uncompressed layer")
		}
		*layer = saved
	}
}
