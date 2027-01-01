package builder

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/fewerparts/distroless/internal/tool"
)

func tools(arch string) []tool.Artifact {
	return []tool.Artifact{
		{Release: "moby/buildkit/releases/download/v0.35.2", Filename: "buildkit-v0.35.2.linux-" + arch + ".tar.gz", SHA256: map[string]string{
			"amd64": "4c4f173e211d644cc02b04f6af5701d570888edcc28509e2b2835fa1cff49b67",
			"arm64": "57def7822b3159b49843bcce41adde80f5622d0f28352acd5779a082b6ab9eb1",
		}[arch]},
		{Release: "docker/buildx/releases/download/v0.39.1", Filename: "buildx-v0.39.1.linux-" + arch, SHA256: map[string]string{
			"amd64": "903090816da68f8bc1a2ff5346dd163a5adacfce4548d003c75df42cd47a9bf4",
			"arm64": "05c88e0f9152825e609a1cdb391faf14d5f94d23d071eaecb87bae69d98da8b8",
		}[arch]},
	}
}

func Prepare(ctx context.Context, offline bool, out io.Writer) error {
	for _, a := range tools(runtime.GOARCH) {
		if _, err := a.Read(ctx, offline); err != nil {
			return err
		}
		fmt.Fprintf(out, "verified %s (%s)\n", a.Filename, a.SHA256)
	}
	return nil
}

func tarFile(w *tar.Writer, name string, mode, size int64, r io.Reader) error {
	if err := w.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: size, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err := io.CopyN(w, r, size)
	return err
}

func toolImage(ctx context.Context, dir string, offline bool) (*os.File, error) {
	bin := filepath.Join(dir, "assemble")
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-buildvcs=false", "-o", bin, "./cmd/assemble")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH, "GOFLAGS=", "GOPROXY=off", "GOWORK=off")
	if output, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("build assembler: %w: %s", err, output)
	}
	f, err := os.CreateTemp(dir, "builder-*.tar")
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
		}
	}()
	w := tar.NewWriter(f)
	add := func(name string, size int64, r io.Reader) error { return tarFile(w, name, 0o755, size, r) }
	for _, a := range tools(runtime.GOARCH) {
		data, err := a.Read(ctx, offline)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(a.Filename, ".tar.gz") {
			err = tool.Extract(data, []string{"bin/buildkitd", "bin/buildkit-runc"}, add)
		} else {
			err = add("bin/buildx", int64(len(data)), bytes.NewReader(data))
		}
		if err != nil {
			return nil, err
		}
	}
	data, err := os.ReadFile(bin)
	if err != nil {
		return nil, err
	}
	if err := add("bin/assemble", int64(len(data)), bytes.NewReader(data)); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	ok = true
	return f, nil
}
