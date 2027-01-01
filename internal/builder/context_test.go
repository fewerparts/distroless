package builder

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/recipe"
)

func TestScratchContext(t *testing.T) {
	source, err := os.ReadFile("../../build/static.Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := bake([]debian.Target{{Architecture: "amd64"}, {Architecture: "arm64"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := validateBake(plan, plan); err != nil {
		t.Fatal(err)
	}
	data, err := contextTar("static", plan, source, map[string][][]byte{"amd64": {{}}, "arm64": {{}}})
	if err != nil {
		t.Fatal(err)
	}
	reader := tar.NewReader(bytes.NewReader(data))
	var paths []string
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, h.Name)
	}
	want := []string{"amd64/Dockerfile", "amd64/static.tar", "arm64/Dockerfile", "arm64/static.tar", "docker-bake.json"}
	if !slices.Equal(paths, want) {
		t.Fatal(paths)
	}
	dockerfile := dockerfile("static")
	for _, bad := range []string{"FROM debian:13\n", "# syntax=docker/dockerfile:1\n" + dockerfile, dockerfile + "COPY --from=remote / /\n", dockerfile + "ADD https://example.org/root.tar /\n"} {
		if _, err := contextTar("static", plan, []byte(bad), nil); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, extra := range []string{`"contexts":{"scratch":"docker-image://debian:13"},`, `"context2":"https://example.org",`, `"cache-from":["type=registry,ref=evil"],`, `"dockerfile-inline":"FROM other",`} {
		resolved := strings.Replace(string(plan), `"context":`, extra+`"context":`, 1)
		if err := validateBake(plan, []byte(resolved)); err == nil {
			t.Errorf("accepted %s", extra)
		}
	}
}

func TestFamilyContexts(t *testing.T) {
	for _, image := range recipe.Images {
		file, err := os.ReadFile("../../build/" + image + ".Dockerfile")
		if err != nil {
			t.Fatal(err)
		}
		layers := recipe.Layers(image)
		contents := map[string][][]byte{"amd64": {}}
		for _, layer := range layers {
			contents["amd64"] = append(contents["amd64"], []byte(layer))
		}
		data, err := contextTar(image, nil, file, contents)
		if err != nil {
			t.Fatal(err)
		}
		reader := tar.NewReader(bytes.NewReader(data))
		count := 0
		for {
			h, err := reader.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(h.Name, ".tar") {
				data, err := io.ReadAll(reader)
				if err != nil || h.Name != "amd64/"+string(data)+".tar" {
					t.Fatalf("bad layer %s: %v", h.Name, err)
				}
				count++
			}
		}
		if count != len(layers) {
			t.Error("missing archive", image)
		}
		if _, err = contextTar(image, nil, bytes.Replace(file, []byte("FROM scratch"), []byte("FROM debian:13"), 1), contents); err == nil {
			t.Error("accepted a parent image", image)
		}
		contents["amd64"] = append(contents["amd64"], []byte("extra"))
		if _, err := contextTar(image, nil, file, contents); err == nil {
			t.Error("accepted extra layer", image)
		}
	}
}
