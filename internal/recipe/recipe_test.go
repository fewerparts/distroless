package recipe

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func staticRecipe(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../images/static.toml")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestStaticRecipe(t *testing.T) {
	source := staticRecipe(t)
	r, err := Decode(strings.NewReader(source))
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "static" || r.Suite != "trixie" || r.User != (User{UID: 65532, GID: 65532}) {
		t.Fatalf("unexpected static configuration: %+v", r)
	}
	if len(r.Platforms) != 2 || len(r.Packages) != 6 || len(r.Files) != 5 || len(r.Directories) != 3 {
		t.Fatalf("incomplete static recipe: %+v", r)
	}
	reversed := strings.Replace(source, `"linux/amd64", "linux/arm64"`, `"linux/arm64", "linux/amd64"`, 1)
	if _, err := Decode(strings.NewReader(reversed)); err != nil {
		t.Errorf("reversed platform order: %v", err)
	}
}

func TestInvalidRecipe(t *testing.T) {
	source := staticRecipe(t)
	for _, tc := range []struct{ name, from, to, want string }{
		{"registry parent", "name =", "base = \"debian:13\"\nname =", "base"},
		{"unknown field", "name =", "allow_shell = true\nname =", "allow_shell"},
		{"unknown nested field", "[user]", "[user]\nroot = true", "root"},
		{"unknown package field", "[[package]]", "[[package]]\nurl = \"unexpected\"", "url"},
		{"bad TOML", "[user]", "[user", "toml"},
		{"duplicate key", "[user]", "[user]\nuid = 0", "uid"},
		{"case collision", "[user]", "[user]\nUID = 0", "UID"},
		{"wrong type", "uid = 65532", `uid = "65532"`, "uid"},
		{"wrong image", `"static"`, `"unknown"`, "name"},
		{"unstable suite", `"trixie"`, `"stable"`, "suite"},
		{"missing arm64", `, "linux/arm64"`, "", "platforms"},
		{"missing amd64", `"linux/amd64", `, "", "platforms"},
		{"repeated platform", "linux/amd64", "linux/arm64", "platforms"},
		{"extra platform", `"linux/amd64"`, `"linux/amd64", "linux/386"`, "platforms"},
		{"root user", "uid = 65532", "uid = 0", "user.uid"},
		{"root group", "gid = 65532", "gid = 0", "user.gid"},
		{"missing uid", "uid = 65532", "", "user.uid"},
		{"different group", "gid = 65532", "gid = 10", "user.gid"},
		{"unapproved package", "base-files", "bash", "package[0].name"},
		{"duplicate package", "media-types", "netbase", "duplicate package"},
		{"blank reason", "Identify the Debian release to applications and scanners", "   ", "package[0].reason"},
		{"missing license", `, "/usr/share/doc/base-files/copyright"`, "", "package[0].paths"},
		{"payload outside data", "/etc/debian_version", "/bin/sh", "package[0].paths"},
		{"duplicate selection", "/etc/debian_version", "/etc/os-release", "package[0].paths"},
		{"broad selection", "/usr/share/zoneinfo/", "/usr/", "paths"},
		{"unknown generator", `generator = "passwd"`, `generator = "script"`, "generator"},
		{"wrong identity input", `"user.uid"`, `"user.name"`, "inputs"},
		{"undeclared generator package", "ca-certificates:", "unknown:", "inputs"},
		{"broad generator input", "mozilla/*.crt", "*", "inputs"},
		{"missing package", source[strings.Index(source, "[[package]]"):strings.Index(source, "[[file]]")], "", "missing required package"},
		{"unsafe file path", "/etc/passwd", "/../etc/passwd", "file[0].path"},
		{"duplicate file", "/etc/group", "/etc/passwd", "duplicate path"},
		{"setuid", "0o644", "0o4644", "file[0].mode"},
		{"blank file reason", "Resolve the nonroot group", " ", "file[1].reason"},
		{"missing sticky bit", "0o1777", "0o777", "directory[1].mode"},
		{"missing directory", source[strings.LastIndex(source, "[[directory]]"):], "", "missing required directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := strings.Replace(source, tc.from, tc.to, 1)
			if input == source {
				t.Fatal("test did not change the recipe")
			}
			_, err := Decode(strings.NewReader(input))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte(`base = "debian:13"`))
	f.Add([]byte("[[package]]\nname = 123"))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = Decode(bytes.NewReader(data))
	})
}
