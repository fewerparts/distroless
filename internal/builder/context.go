package builder

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/oci"
	"github.com/fewerparts/distroless/internal/recipe"
)

func dockerfile(image string) string {
	text := "FROM scratch\n"
	for _, layer := range recipe.Layers(image) {
		text += "ADD " + layer + ".tar /\n"
	}
	return text + "USER 65532:65532\n"
}

func bake(targets []debian.Target) ([]byte, error) {
	var names []string
	jobs := map[string]any{}
	for _, target := range targets {
		arch := target.Architecture
		if (arch != "amd64" && arch != "arm64") || jobs[arch] != nil {
			return nil, fmt.Errorf("invalid or repeated platform %q", arch)
		}
		names = append(names, arch)
		jobs[arch] = map[string]any{
			"context":    arch,
			"dockerfile": "Dockerfile",
			"platforms":  []string{"linux/" + arch},
			"args":       map[string]string{"SOURCE_DATE_EPOCH": "0"},
			"labels":     map[string]string{"io.fewerparts.debian.lock.sha256": target.LockSHA256, "org.opencontainers.image.source": oci.Source},
			"attest":     []map[string]string{{"type": "provenance", "mode": "min"}},
			"output":     []map[string]string{{"type": "oci", "dest": arch + ".tar", "compression": "gzip", "compression-level": "6", "force-compression": "true", "rewrite-timestamp": "true"}},
		}
	}
	if len(names) == 0 {
		return nil, errors.New("no targets")
	}
	return json.Marshal(map[string]any{"group": map[string]any{"default": map[string]any{"targets": names}}, "target": jobs})
}

func validateBake(want, got []byte) error {
	var expected, actual any
	if err := json.Unmarshal(want, &expected); err != nil {
		return err
	}
	if err := json.Unmarshal(got, &actual); err != nil {
		return err
	}
	if !reflect.DeepEqual(expected, actual) {
		return fmt.Errorf("resolved Bake configuration differs from scratch-only plan: %s", got)
	}
	return nil
}

func contextTar(image string, plan, source []byte, archives map[string][][]byte) ([]byte, error) {
	layers := recipe.Layers(image)
	if len(layers) == 0 || string(source) != dockerfile(image) {
		return nil, fmt.Errorf("build/%s.Dockerfile must only add the reviewed archives to scratch in order and set USER 65532:65532", image)
	}
	files := map[string][]byte{"docker-bake.json": plan}
	for arch, data := range archives {
		if arch != "amd64" && arch != "arm64" {
			return nil, fmt.Errorf("unexpected build context %q", arch)
		}
		files[arch+"/Dockerfile"] = source
		if len(data) != len(layers) {
			return nil, fmt.Errorf("%s: expected %d ordered archives", arch, len(layers))
		}
		for i, name := range layers {
			files[arch+"/"+name+".tar"] = data[i]
		}
	}
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		data := files[name]
		if err := tarFile(w, name, 0o644, int64(len(data)), bytes.NewReader(data)); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
