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
	data, err := contextTar(plan, source, map[string][]byte{"amd64": {}, "arm64": {}})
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
	for _, bad := range []string{"FROM debian:13\n", "# syntax=docker/dockerfile:1\n" + dockerfile, dockerfile + "COPY --from=remote / /\n", dockerfile + "ADD https://example.org/root.tar /\n"} {
		if _, err := contextTar(plan, []byte(bad), nil); err == nil {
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
