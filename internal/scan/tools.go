package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/fewerparts/distroless/internal/engine"
	"github.com/fewerparts/distroless/internal/tool"
)

const trivyVersion = "0.77.0"
const syftVersion = "1.58.0"

func artifacts(arch string) map[string]tool.Artifact {
	trivyArch := map[string]string{"amd64": "64bit", "arm64": "ARM64"}[arch]
	return map[string]tool.Artifact{
		"trivy": {Release: "aquasecurity/trivy/releases/download/v" + trivyVersion,
			Filename: "trivy_" + trivyVersion + "_Linux-" + trivyArch + ".tar.gz",
			SHA256: map[string]string{
				"amd64": "c9504e6ff8184b91e8e7266c84ad8538f76347f1e5488e07cb083855883cd9a6",
				"arm64": "fd74c0251b136a68532f1cdbe38c3a52c2da1b4f11b0b81f643babfbc36ca595",
			}[arch]},
		"syft": {Release: "anchore/syft/releases/download/v" + syftVersion,
			Filename: "syft_" + syftVersion + "_linux_" + arch + ".tar.gz",
			SHA256: map[string]string{
				"amd64": "8bf6b1b9f1cd0b9eaca595f8f4b45f5d2815850a5b0f78d31fac0023772d24e8",
				"arm64": "3d9c44f7ce58599d3bd81461dfec1db79d0df5590485376831b079896448b1e2",
			}[arch]},
	}
}

type Database struct {
	Version      int
	UpdatedAt    time.Time
	NextUpdate   time.Time
	DownloadedAt time.Time
}

type Tools struct {
	docker        engine.Engine
	worker, cache string
	DB            Database
}

func Open(ctx context.Context, offline bool, log io.Writer) (*Tools, error) {
	docker, err := engine.Open(ctx)
	if err != nil {
		return nil, err
	}
	worker, err := tool.Worker(ctx, docker, artifacts(runtime.GOARCH), offline, log)
	if err != nil {
		docker.Close()
		return nil, fmt.Errorf("stage scanners with make scan-tools: %w", err)
	}
	s := &Tools{docker: docker, worker: worker}
	if err := s.prepare(ctx, offline, log); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Tools) Close() {
	s.docker.Remove("image", "rm", s.worker)
	s.docker.Close()
}

func (s *Tools) prepare(ctx context.Context, offline bool, log io.Writer) error {
	cache, err := filepath.Abs(".cache/trivy")
	if err != nil {
		return err
	}
	s.cache = cache
	if !offline {
		if err := os.MkdirAll(cache, 0o755); err != nil {
			return err
		}
		if _, err := s.run(ctx, "", "/trivy", "image", "--cache-dir=/cache", "--skip-version-check", "--no-progress", "--disable-telemetry", "--download-db-only"); err != nil {
			return err
		}
	}
	raw, err := os.ReadFile(filepath.Join(cache, "db", "metadata.json"))
	if err != nil {
		return fmt.Errorf("stage Trivy database with make scan-tools: %w", err)
	}
	if err := json.Unmarshal(raw, &s.DB); err != nil {
		return err
	}
	stat, err := os.Stat(filepath.Join(cache, "db", "trivy.db"))
	if err != nil {
		return err
	}
	if !stat.Mode().IsRegular() || stat.Size() == 0 || s.DB.Version != 2 || s.DB.UpdatedAt.IsZero() || s.DB.DownloadedAt.IsZero() || !s.DB.NextUpdate.After(s.DB.UpdatedAt) {
		return fmt.Errorf("invalid Trivy database or metadata in %s", cache)
	}
	fmt.Fprintf(log, "Trivy DB v%d updated %s\n", s.DB.Version, s.DB.UpdatedAt.Format(time.RFC3339))
	return nil
}

func (s *Tools) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	opts := []string{"run", "--rm", "--pull=never", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--read-only",
		"--tmpfs=/tmp:rw,nosuid,nodev,noexec,mode=1777", "-e", "HOME=/tmp", "-e", "SYFT_CHECK_FOR_APP_UPDATE=false",
		fmt.Sprintf("--user=%d:%d", os.Getuid(), os.Getgid())}
	if dir == "" {
		opts = append(opts, "--mount=type=bind,source="+s.cache+",target=/cache")
	} else {
		opts = append(opts, "--network=none", "--mount=type=bind,source="+dir+",target=/image,readonly",
			"--mount=type=bind,source="+s.cache+"/db,target=/cache/db,readonly")
	}
	return s.docker.Run(ctx, nil, append(append(opts, s.worker), args...)...)
}
