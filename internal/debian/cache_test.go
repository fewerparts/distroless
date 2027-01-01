package debian

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestCache(t *testing.T) {
	t.Chdir(t.TempDir())
	const content = "payload"
	const size = int64(len(content))
	sha := digest([]byte(content))
	name := filepath.Join(cacheDir, sha)
	live := newCache(false)
	offline := newCache(true)
	const url = "https://snapshot.debian.org/payload"
	live.client.Transport = http.NewFileTransportFS(fstest.MapFS{"payload": {Data: []byte(content)}})
	_, err := offline.get(url, sha, size)
	requireError(t, err, "offline cache miss")
	_, err = live.get(url, "../escape", size)
	requireError(t, err, "invalid SHA-256")
	_, err = live.get(url+"-missing", sha, size)
	requireError(t, err, "404")
	_, err = live.get(url, sha, size-1)
	requireError(t, err, "exceeds")
	_, err = live.get(url, sha, size+1)
	requireError(t, err, "expected 8 bytes")
	wrong := digest([]byte("changed"))
	_, err = live.get(url, wrong, size)
	requireError(t, err, "expected SHA-256")
	for _, key := range []string{wrong, sha} {
		if _, err := os.Stat(filepath.Join(cacheDir, key)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cached invalid download %s: %v", key, err)
		}
	}
	for _, source := range []cache{live, offline} {
		data, err := source.get(url, sha, size)
		if err != nil || string(data) != content {
			t.Fatalf("offline=%v: %q, %v", source.offline, data, err)
		}
	}
	if err := os.WriteFile(name, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, source := range []cache{live, offline} {
		_, err := source.get(url, sha, size)
		requireError(t, err, "expected SHA-256")
	}
}

func TestSnapshotRedirects(t *testing.T) {
	client := newCache(false).client
	for _, location := range []string{"https://snapshot.debian.org/file/a",
		"http://snapshot.debian.org/file/a", "https://snapshot.debian.org.example.org/",
		"https://other@snapshot.debian.org/file/a", "https://snapshot.debian.org:443/file/a"} {
		req, err := http.NewRequest("GET", location, nil)
		if err != nil {
			t.Fatal(err)
		}
		allowed := client.CheckRedirect(req, nil) == nil
		if allowed != (location == "https://snapshot.debian.org/file/a") {
			t.Errorf("unexpected redirect decision %s: %v", location, allowed)
		}
	}
}
