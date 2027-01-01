package tool

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Artifact struct {
	Release  string
	Filename string
	SHA256   string
	Size     int64
}

func (a Artifact) Read(ctx context.Context, offline bool) ([]byte, error) {
	if len(a.SHA256) != 64 {
		return nil, fmt.Errorf("unsupported platform for %s", a.Filename)
	}
	name := filepath.Join(".cache", "tools", a.SHA256)
	file, err := os.Open(name)
	miss := errors.Is(err, os.ErrNotExist)
	var src io.ReadCloser
	switch {
	case miss && offline:
		return nil, fmt.Errorf("offline tool cache miss for %s, stage the required tools first", a.Filename)
	case miss:
		req, err := http.NewRequestWithContext(ctx, "GET", "https://github.com/"+a.Release+"/"+a.Filename, nil)
		if err != nil {
			return nil, err
		}
		client := http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 5 || r.URL.Scheme != "https" || (r.URL.Host != "github.com" && r.URL.Host != "release-assets.githubusercontent.com" && r.URL.Host != "objects.githubusercontent.com") {
				return errors.New("unexpected release asset redirect")
			}
			return nil
		}}
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("download %s: %w", a.Filename, err)
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return nil, fmt.Errorf("%s: %s", a.Filename, resp.Status)
		}
		src = resp.Body
	case err != nil:
		return nil, err
	default:
		src = file
	}
	defer src.Close()
	limit := int64(128 << 20)
	if a.Size < 0 || a.Size > 192<<20 {
		return nil, fmt.Errorf("%s: invalid pinned size %d", a.Filename, a.Size)
	}
	if a.Size > 0 {
		limit = a.Size
	}
	data, err := io.ReadAll(io.LimitReader(src, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit || a.Size > 0 && int64(len(data)) != a.Size {
		return nil, fmt.Errorf("%s: unexpected size %d (limit %d, pinned %d)", a.Filename, len(data), limit, a.Size)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != a.SHA256 {
		return nil, fmt.Errorf("%s: expected SHA-256 %s, got %s", a.Filename, a.SHA256, got)
	}
	if miss {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return nil, err
		}
		tmp, err := os.CreateTemp(filepath.Dir(name), ".download-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(tmp.Name())
		if _, err := tmp.Write(data); err != nil {
			tmp.Close()
			return nil, err
		}
		if err := tmp.Close(); err != nil {
			return nil, err
		}
		if err := os.Rename(tmp.Name(), name); err != nil {
			return nil, err
		}
	}
	return data, nil
}

func Extract(data []byte, binaries []string, write func(string, int64, io.Reader) error) error {
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer z.Close()
	needed := map[string]bool{}
	for _, name := range binaries {
		needed[name] = true
	}
	tr := tar.NewReader(z)
	for len(needed) > 0 {
		h, err := tr.Next()
		if err == io.EOF {
			return fmt.Errorf("missing binary in tool archive: %v", needed)
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(h.Name, "./")
		if !needed[name] {
			continue
		}
		if h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > 256<<20 {
			return fmt.Errorf("invalid binary %s", name)
		}
		if err := write(name, h.Size, tr); err != nil {
			return err
		}
		delete(needed, name)
	}
	return nil
}
