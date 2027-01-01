package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/engine"
	"github.com/fewerparts/distroless/internal/oci"
)

type Run struct {
	Dynamic map[string]digest.Digest `json:"dynamic,omitempty"`
	Fixture digest.Digest            `json:"fixture"`
	Result
}

func TestImage(ctx context.Context, layout *oci.Layout, img oci.Image, image string) (Run, error) {
	var run Run
	if img.Config.OS != "linux" || img.Config.Architecture != runtime.GOARCH {
		return run, fmt.Errorf("native linux/%s required, host is %s", img.Config.Architecture, runtime.GOARCH)
	}
	dir, err := os.MkdirTemp("", "distroless-probe-*")
	if err != nil {
		return run, err
	}
	defer os.RemoveAll(dir)
	binary := filepath.Join(dir, "fixture")
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-buildid=", "-o", binary, "./tests/fixture")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH, "GOFLAGS=", "GOPROXY=off", "GOWORK=off")
	if data, err := cmd.CombinedOutput(); err != nil {
		return run, fmt.Errorf("build fixture: %w: %s", err, data)
	}
	data, err := os.ReadFile(binary)
	if err != nil {
		return run, err
	}
	run.Fixture = digest.FromBytes(data)
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	docker, err := engine.Open(ctx)
	if err != nil {
		return run, err
	}
	defer docker.Close()
	name := engine.Name("probe")
	tag := name + ":local"
	archive, err := layout.DockerArchive(img, tag)
	if err != nil {
		return run, err
	}
	if _, err := docker.Run(ctx, bytes.NewReader(archive), "image", "load", "--quiet"); err != nil {
		return run, err
	}
	defer docker.Remove("image", "rm", tag)
	raw, err := docker.Run(ctx, nil, "image", "inspect", tag)
	if err != nil {
		return run, err
	}
	if err := CheckLoaded(raw, img); err != nil {
		return run, err
	}
	id, err := docker.Text(ctx, nil, "create", "--name", name, "--pull=never", "--network=none", "--read-only",
		"--cap-drop=ALL", "--security-opt=no-new-privileges", "--dns=127.0.0.1", "--sysctl=net.ipv4.ip_unprivileged_port_start=0",
		"--tmpfs=/tmp:rw,nosuid,nodev,noexec,mode=1777", "--mount=type=bind,source="+binary+",target=/fixture,readonly",
		"--entrypoint=/fixture", tag)
	if err != nil {
		return run, err
	}
	defer docker.Remove("rm", "-f", id)
	raw, err = docker.Run(ctx, nil, "start", "--attach", id)
	if err != nil {
		return run, err
	}
	if err := json.Unmarshal(raw, &run.Result); err != nil {
		return run, fmt.Errorf("runtime output: %w", err)
	}
	if err := run.Validate(img.Config.Architecture); err != nil {
		return run, err
	}
	if err := run.dynamic(ctx, docker, dir, tag, image, layout, img); err != nil {
		return run, err
	}
	return run, run.ValidateFor(image, img.Config.Architecture)
}

func CheckLoaded(raw []byte, img oci.Image) error {
	var loaded []struct {
		ID               digest.Digest
		OS, Architecture string
		RootFS           struct{ Layers []digest.Digest }
		Config           struct{ User string }
	}
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return err
	}
	if len(loaded) != 1 {
		return fmt.Errorf("expected one loaded image, got %d", len(loaded))
	}
	got := loaded[0]
	if (got.ID != img.Manifest.Config.Digest && got.ID != img.Descriptor.Digest) || got.OS != "linux" || got.Architecture != img.Config.Architecture ||
		got.Config.User != img.Config.Config.User || !slices.Equal(got.RootFS.Layers, img.Config.RootFS.DiffIDs) {
		return fmt.Errorf("expected linux/%s %s config %s user %s layers %v, loaded %+v", img.Config.Architecture, img.Descriptor.Digest, img.Manifest.Config.Digest, img.Config.Config.User, img.Config.RootFS.DiffIDs, got)
	}
	return nil
}
