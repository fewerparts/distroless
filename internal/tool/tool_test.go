package tool

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPinnedSize(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(".cache/tools", 0o700); err != nil {
		t.Fatal(err)
	}
	a := Artifact{SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("abc"))), Size: 3}
	for _, data := range []string{"abc", "ab", "abcd", "xyz"} {
		if err := os.WriteFile(filepath.Join(".cache/tools", a.SHA256), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Read(t.Context(), true); (err == nil) != (data == "abc") {
			t.Errorf("content %q: %v", data, err)
		}
	}
}
