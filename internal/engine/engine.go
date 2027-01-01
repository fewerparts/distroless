package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type Engine struct {
	endpoint string
	config   string
}

func Open(ctx context.Context) (Engine, error) {
	host := os.Getenv("DOCKER_HOST")
	if host == "" || os.Getenv("DOCKER_CONTEXT") != "" {
		data, err := exec.CommandContext(ctx, "docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}").Output()
		if err != nil {
			return Engine{}, fmt.Errorf("inspect local Docker context: %w", err)
		}
		host = strings.TrimSpace(string(data))
	}
	if !strings.HasPrefix(host, "unix:///") {
		return Engine{}, fmt.Errorf("expected local Docker Unix socket")
	}
	dir, err := os.MkdirTemp("", "distroless-docker-*")
	if err != nil {
		return Engine{}, err
	}
	e := Engine{host, dir}
	platform, err := e.Text(ctx, nil, "version", "--format", "{{.Server.Os}}/{{.Server.Arch}}")
	if err != nil {
		e.Close()
		return Engine{}, err
	}
	if platform != "linux/"+runtime.GOARCH {
		e.Close()
		return Engine{}, fmt.Errorf("need native linux/%s Docker, got %s", runtime.GOARCH, platform)
	}
	return e, nil
}

func (e Engine) Close() { os.RemoveAll(e.config) }

func (e Engine) Run(ctx context.Context, in io.Reader, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "docker", append([]string{"--config", e.config, "--host", e.endpoint}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + e.config}
	cmd.Stdin = in
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return data, nil
}

func (e Engine) Text(ctx context.Context, in io.Reader, args ...string) (string, error) {
	data, err := e.Run(ctx, in, args...)
	return strings.TrimSpace(string(data)), err
}

func Name(role string) string {
	return "fewerparts-" + role + "-" + strings.ToLower(rand.Text())
}

func (e Engine) Remove(args ...string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := e.Run(ctx, nil, args...); err != nil {
		fmt.Fprintf(os.Stderr, "cleanup: %v\n", err)
	}
}
