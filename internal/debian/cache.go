package debian

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	cacheDir   = ".cache/debian/sha256"
	maxRelease = 2 << 20
	maxIndex   = 32 << 20
	maxPackage = 64 << 20
)

var validDigest = regexp.MustCompile("^[a-f0-9]{64}$")

func digest(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

type cache struct {
	offline bool
	client  *http.Client
}

func newCache(offline bool) cache {
	return cache{offline: offline, client: &http.Client{
		Timeout: 90 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			u := req.URL
			if len(via) > 5 || u.Scheme != "https" || u.Host != "snapshot.debian.org" || u.User != nil {
				return errors.New("refusing Debian snapshot redirect")
			}
			return nil
		},
	}}
}

func (c cache) download(url string, limit int64) ([]byte, error) {
	if c.offline {
		return nil, fmt.Errorf("offline cache miss for %s", url)
	}
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * time.Second)
		}
		var resp *http.Response
		resp, err = c.client.Get(url)
		if err != nil {
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			err = fmt.Errorf("%s: %s", url, resp.Status)
			if resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
				break
			}
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		resp.Body.Close()
		if readErr != nil {
			err = fmt.Errorf("%s: %w", url, readErr)
			continue
		}
		if int64(len(data)) > limit {
			return nil, fmt.Errorf("%s exceeds %d bytes", url, limit)
		}
		return data, nil
	}
	return nil, err
}

func (c cache) get(url, sha string, size int64) ([]byte, error) {
	if !validDigest.MatchString(sha) {
		return nil, fmt.Errorf("invalid SHA-256 for %s", url)
	}
	name := filepath.Join(cacheDir, sha)
	f, err := os.Open(name)
	miss := errors.Is(err, os.ErrNotExist)
	var data []byte
	switch {
	case miss:
		data, err = c.download(url, size)
	case err == nil:
		defer f.Close()
		data, err = io.ReadAll(io.LimitReader(f, size+1))
	}
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != size {
		return nil, fmt.Errorf("%s: expected %d bytes, got %d", name, size, len(data))
	}
	if got := digest(data); got != sha {
		return nil, fmt.Errorf("%s: expected SHA-256 %s, got %s", name, sha, got)
	}
	if miss {
		if err := writeFile(name, data); err != nil {
			return nil, err
		}
	}
	return data, nil
}

func writeFile(name string, data []byte) error {
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".partial-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(0o644)
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), name)
}
