package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	const path = "../../images/static.toml"
	bad := filepath.Join(t.TempDir(), "invalid.toml")
	if err := os.WriteFile(bad, []byte(`base = "debian:13"`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		args   []string
		status int
		want   string
	}{
		{"help", []string{"--help"}, 0, "Usage:"},
		{"both platforms", []string{"validate", path}, 0, "scratch, trixie, linux/amd64, linux/arm64"},
		{"one platform", []string{"validate", "-platform", "linux/arm64", path}, 0, "trixie, linux/arm64, user 65532:65532"},
		{"unknown platform", []string{"validate", "-platform", "darwin/arm64", path}, 1, "unsupported platform"},
		{"missing recipe", []string{"validate", "missing.toml"}, 1, "missing.toml"},
		{"invalid recipe", []string{"validate", bad}, 1, bad},
		{"extra argument", []string{"validate", path, path}, 2, "Usage:"},
		{"unknown command", []string{"publish"}, 2, "unknown command"},
		{"unknown flag", []string{"validate", "-base", "scratch"}, 2, "flag provided but not defined"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			status := run(tc.args, &out, &errOut)
			output, other := out.String(), errOut.String()
			if tc.status != 0 {
				output, other = other, output
			}
			if status != tc.status || !strings.Contains(output, tc.want) || other != "" {
				t.Fatalf("status %d, stdout %q, stderr %q", status, out.String(), errOut.String())
			}
		})
	}
}
