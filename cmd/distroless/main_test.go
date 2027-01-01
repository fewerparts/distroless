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
		{"lock help", []string{"help"}, 0, "lock -check"},
		{"lock partial update", []string{"lock", "-platform", "linux/arm64", path}, 2, "updates both platforms"},
		{"offline update", []string{"lock", "-offline", path}, 2, "updates both platforms"},
		{"bad snapshot", []string{"lock", "-snapshot", "latest", path}, 1, "invalid snapshot"},
		{"future snapshot", []string{"lock", "-snapshot", "29990101T000000Z", path}, 1, "invalid snapshot"},
		{"override reviewed snapshot", []string{"lock", "-check", "-snapshot", "20260101T000000Z", path}, 2, "omit -snapshot"},
		{"fetch cannot update", []string{"fetch", "-snapshot", "20260101T000000Z", path}, 2, "flag provided but not defined"},
		{"invalid fetch recipe", []string{"fetch", bad}, 1, bad},
		{"fetch unsupported target", []string{"fetch", "-platform", "linux/arm", path}, 1, "unsupported platform"},
		{"unsupported build target", []string{"build", "-platform", "linux/arm", path}, 1, "unsupported platform"},
		{"no build overrides", []string{"build", "-context", "docker-image://debian:13"}, 2, "flag provided but not defined"},
		{"bad inspect recipe", []string{"inspect", bad}, 1, bad},
		{"tools command", []string{"tools", path}, 2, "Usage:"},
		{"scan tools command", []string{"scan-tools", path}, 2, "Usage:"},
		{"scan recipe", []string{"scan", bad}, 1, bad},
		{"verify unsupported platform", []string{"verify", "-platform", "linux/riscv64", path}, 1, "unsupported platform"},
		{"compare cannot override reference", []string{"compare", "-image", "foo"}, 2, "flag provided but not defined"},
		{"compare cannot run offline", []string{"compare", "-offline"}, 1, "requires network access"},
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
