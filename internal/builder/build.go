package builder

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/engine"
	"github.com/fewerparts/distroless/internal/inventory"
	"github.com/fewerparts/distroless/internal/recipe"
	"github.com/fewerparts/distroless/internal/rootfs"
)

type Export struct {
	Target   debian.Target
	Expected [][]inventory.Entry
	OCI      []byte
}

func Build(ctx context.Context, rawRecipe []byte, targets []debian.Target, offline bool, log io.Writer) ([]Export, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	plan, err := bake(targets)
	if err != nil {
		return nil, err
	}
	r, err := recipe.Decode(bytes.NewReader(rawRecipe))
	if err != nil {
		return nil, err
	}
	source, err := os.ReadFile("build/" + r.Name + ".Dockerfile")
	if err != nil {
		return nil, err
	}
	if string(source) != dockerfile(r.Name) {
		return nil, fmt.Errorf("unexpected %s Dockerfile", r.Name)
	}
	docker, err := engine.Open(ctx)
	if err != nil {
		return nil, err
	}
	defer docker.Close()
	dir, err := os.MkdirTemp("", "distroless-export-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	fmt.Fprintln(log, "Preparing pinned BuildKit and Buildx binaries")
	image, err := toolImage(ctx, dir, offline)
	if err != nil {
		return nil, err
	}
	defer image.Close()
	name := engine.Name("tools")
	if _, err := docker.Run(ctx, image, "image", "import", "-", name); err != nil {
		return nil, err
	}
	defer docker.Remove("image", "rm", name)
	archives := map[string][][]byte{}
	var exports []Export
	for _, t := range targets {
		input, err := json.Marshal(rootfs.Request{Recipe: rawRecipe, Target: t})
		if err != nil {
			return nil, err
		}
		raw, err := docker.Run(ctx, bytes.NewReader(input), "run", "--rm", "-i", "--network=none", "--pull=never", "--read-only", "--user=65532:65532", "--cap-drop=ALL", "--security-opt=no-new-privileges", name, "/bin/assemble")
		if err != nil {
			return nil, fmt.Errorf("assemble linux/%s: %w", t.Architecture, err)
		}
		var layers []rootfs.Archive
		if err := json.Unmarshal(raw, &layers); err != nil {
			return nil, err
		}
		var expected [][]inventory.Entry
		for i, layer := range layers {
			fmt.Fprintf(log, "linux/%s: assembled layer %d with %d entries from verified archives offline\n", t.Architecture, i, len(layer.Entries))
			archives[t.Architecture] = append(archives[t.Architecture], layer.Tar)
			expected = append(expected, layer.Entries)
		}
		exports = append(exports, Export{Target: t, Expected: expected})
	}
	inputs, err := contextTar(r.Name, plan, source, archives)
	if err != nil {
		return nil, err
	}
	// Docker's default AppArmor profile denies snapshot mounts even with SYS_ADMIN.
	id, err := docker.Text(ctx, nil, "create", "--network=none", "--pull=never", "--security-opt=no-new-privileges",
		"--cap-drop=ALL", "--cap-add=SYS_ADMIN", "--cap-add=SYS_CHROOT", "--cap-add=CHOWN", "--cap-add=DAC_OVERRIDE", "--cap-add=FOWNER", "--security-opt=apparmor=unconfined",
		"-w", "/work", "-e", "PATH=/bin", "-e", "HOME=/tmp/home", name, "/bin/buildkitd", "--oci-worker-snapshotter=native", "--oci-worker-net=host", "--containerd-worker=false", "--addr", "unix:///tmp/bk.sock")
	if err != nil {
		return nil, err
	}
	defer docker.Remove("container", "rm", "-f", id)
	if _, err := docker.Run(ctx, bytes.NewReader(inputs), "cp", "-", id+":/work"); err != nil {
		return nil, err
	}
	if _, err := docker.Run(ctx, nil, "start", id); err != nil {
		return nil, err
	}
	buildx := func(args ...string) ([]byte, error) {
		return docker.Run(ctx, nil, append([]string{"exec", id, "/bin/buildx"}, args...)...)
	}
	if _, err := buildx("create", "--name", "offline", "--driver", "remote", "unix:///tmp/bk.sock"); err != nil {
		return nil, err
	}
	resolved, err := buildx("bake", "-f", "docker-bake.json", "--builder", "offline", "--print")
	if err != nil {
		return nil, err
	}
	if err := validateBake(plan, resolved); err != nil {
		return nil, err
	}
	if _, err := buildx("bake", "-f", "docker-bake.json", "--builder", "offline", "--progress=plain"); err != nil {
		return nil, err
	}
	for i, exp := range exports {
		file := exp.Target.Architecture + ".tar"
		data, err := docker.Run(ctx, nil, "cp", id+":/work/"+file, "-")
		if err != nil {
			return nil, err
		}
		r := tar.NewReader(bytes.NewReader(data))
		h, err := r.Next()
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg || h.Name != file || h.Size > 128<<20 {
			return nil, fmt.Errorf("unexpected OCI export %q", h.Name)
		}
		exports[i].OCI, err = io.ReadAll(r)
		if err != nil {
			return nil, err
		}
	}
	return exports, nil
}
