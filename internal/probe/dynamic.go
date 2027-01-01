package probe

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/engine"
	"github.com/fewerparts/distroless/internal/oci"
	"github.com/fewerparts/distroless/internal/recipe"
)

func programs(image string) []string {
	switch image {
	case "base-nossl", "base":
		return []string{"c", "cgo"}
	case "cc":
		return []string{"c", "cgo", "c++"}
	default:
		return nil
	}
}

func (r Run) ValidateFor(image, arch string) error {
	if err := r.Validate(arch); err != nil {
		return err
	}
	if !slices.Contains(recipe.Images, image) || len(r.Dynamic) != len(programs(image)) {
		return fmt.Errorf("%s: unexpected native fixtures", image)
	}
	for _, name := range programs(image) {
		if r.Dynamic[name].Validate() != nil || r.Checks[name] != "pass" {
			return fmt.Errorf("%s: missing linux/%s %s fixture", image, arch, name)
		}
	}
	if image != "static" && r.Checks["loader"] != "pass" {
		return errors.New("missing native loader test")
	}
	if (image == "base" || image == "cc") && (r.Checks["openssl"] != "pass" || r.Checks["compression"] != "pass") {
		return errors.New("missing OpenSSL or compression test")
	}
	if image == "cc" && r.Checks["openmp"] != "pass" {
		return errors.New("missing OpenMP test")
	}
	return nil
}

func (r *Run) dynamic(ctx context.Context, docker engine.Engine, dir, tag, image string, l *oci.Layout, img oci.Image) error {
	r.Dynamic = map[string]digest.Digest{}
	for _, name := range programs(image) {
		binary := filepath.Join(dir, name)
		if err := compile(ctx, name, binary, l, img); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		raw, err := os.ReadFile(binary)
		if err != nil {
			return err
		}
		if err := interpreter(raw, runtime.GOARCH); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		result, err := docker.Text(ctx, nil, "run", "--rm", "--pull=never", "--network=none", "--read-only", "--cap-drop=ALL",
			"--security-opt=no-new-privileges", "--tmpfs=/tmp:rw,nosuid,nodev,noexec,mode=1777", "--env=GODEBUG=netdns=cgo",
			"--mount=type=bind,source="+binary+",target=/fixture,readonly", "--entrypoint=/fixture", tag, image)
		if err != nil {
			return fmt.Errorf("%s runtime: %w", name, err)
		}
		if result != "ok" {
			return fmt.Errorf("%s runtime: expected ok, got %q", name, result)
		}
		r.Dynamic[name] = digest.FromBytes(raw)
		r.Checks[name] = "pass"
		r.Checks["loader"] = "pass"
		if name == "c" && (image == "base" || image == "cc") {
			r.Checks["openssl"] = "pass"
			r.Checks["compression"] = "pass"
		}
		if name == "c++" {
			r.Checks["openmp"] = "pass"
		}
	}
	return nil
}

func interpreter(raw []byte, arch string) error {
	f, err := elf.NewFile(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	defer f.Close()
	want := "/" + recipe.Linux(arch).Link
	for _, prog := range f.Progs {
		if prog.Type != elf.PT_INTERP {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(prog.Open(), 1024))
		if err != nil {
			return err
		}
		if string(data) != want+"\x00" {
			return fmt.Errorf("expected loader %s, got %q", want, data)
		}
		return nil
	}
	return errors.New("fixture must be dynamically linked")
}

func compile(ctx context.Context, name, binary string, l *oci.Layout, img oci.Image) error {
	cc := []string{"cc"}
	cxx := []string{"c++"}
	link := []string{"-fopenmp"}
	if runtime.GOOS != "linux" {
		target := strings.Split(recipe.Linux(runtime.GOARCH).Triplet, "-")[0] + "-linux-gnu.2.41"
		cc = []string{"zig", "cc", "-target", target}
		cxx = []string{"zig", "c++", "-target", target, "-nostdlib++", "-nostdinc++", "-fexceptions"}
		if name == "c++" {
			var err error
			link, err = linkLibraries(filepath.Dir(binary), l, img)
			if err != nil {
				return err
			}
		}
	}
	var cmd *exec.Cmd
	switch name {
	case "c":
		cmd = exec.CommandContext(ctx, cc[0], append(cc[1:], "-O2", "-o", binary, "./tests/dynamic/fixture.c", "-ldl")...)
	case "c++":
		args := append(cxx[1:], "-O2", "-o", binary, "./tests/dynamic/fixture.cc")
		cmd = exec.CommandContext(ctx, cxx[0], append(args, link...)...)
	case "cgo":
		cmd = exec.CommandContext(ctx, "go", "build", "-tags=netcgo", "-trimpath", "-buildvcs=false", "-ldflags=-buildid=", "-o", binary, "./tests/cgo")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=1", "CC="+strings.Join(cc, " "), "GOOS=linux", "GOARCH="+runtime.GOARCH, "GOPROXY=off", "GOFLAGS=", "GOWORK=off")
	default:
		return fmt.Errorf("unknown fixture %q", name)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build fixture: %w: %s", err, out)
	}
	return nil
}

func linkLibraries(dir string, l *oci.Layout, img oci.Image) ([]string, error) {
	last := img.Manifest.Layers[len(img.Manifest.Layers)-1]
	raw := l.Blobs[last.Digest]
	if digest.FromBytes(raw) != last.Digest {
		return nil, errors.New("C++ layer digest mismatch")
	}
	z, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	reader := tar.NewReader(z)
	var libs []string
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		name := path.Base(h.Name)
		if h.Typeflag != tar.TypeReg || !strings.HasPrefix(h.Name, "usr/lib/") || !strings.Contains(name, ".so.") {
			continue
		}
		if h.Size > 16<<20 {
			return nil, errors.New("oversize C++ library")
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			return nil, err
		}
		dest := filepath.Join(dir, name)
		if err := os.WriteFile(dest, data, 0o600); err != nil {
			return nil, err
		}
		libs = append(libs, dest)
	}
	if len(libs) != 3 {
		return nil, fmt.Errorf("expected three C++ runtime libraries, got %d", len(libs))
	}
	return libs, nil
}
