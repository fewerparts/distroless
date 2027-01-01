package tool

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"runtime"

	"github.com/fewerparts/distroless/internal/engine"
)

func Worker(ctx context.Context, docker engine.Engine, tools map[string]Artifact, offline bool, log io.Writer) (string, error) {
	file, err := os.CreateTemp("", "distroless-worker-*.tar")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	w := tar.NewWriter(file)
	add := func(name string, size int64, src io.Reader) error {
		if err := w.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: size}); err != nil {
			return err
		}
		_, err := io.CopyN(w, src, size)
		return err
	}
	if err := w.WriteHeader(&tar.Header{Name: "work/", Typeflag: tar.TypeDir, Uid: 65532, Gid: 65532, Mode: 0o755}); err != nil {
		return "", err
	}
	bundle := "/etc/ssl/certs/ca-certificates.crt"
	if runtime.GOOS == "darwin" {
		bundle = "/etc/ssl/cert.pem"
	}
	roots, err := os.ReadFile(bundle)
	if err != nil {
		return "", err
	}
	if err := add("etc/ssl/certs/ca-certificates.crt", int64(len(roots)), bytes.NewReader(roots)); err != nil {
		return "", err
	}
	for name, a := range tools {
		raw, err := a.Read(ctx, offline)
		if err != nil {
			return "", err
		}
		if err := Extract(raw, []string{name}, add); err != nil {
			return "", err
		}
		fmt.Fprintf(log, "verified %s (%s)\n", a.Filename, a.SHA256)
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	name := engine.Name("worker")
	if _, err := docker.Run(ctx, file, "image", "import", "-", name); err != nil {
		return "", err
	}
	return name, nil
}
