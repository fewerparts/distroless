package recipe

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestFamily(t *testing.T) {
	for i, name := range Images {
		r, raw, err := Load("../../images/" + name + ".toml")
		if err != nil {
			t.Fatal(err)
		}
		if r.Name != name || len(r.Packages) != []int{6, 7, 10, 14}[i] || len(Layers(name)) != i+1 {
			t.Fatalf("unexpected %s recipe", name)
		}
		decoded, err := Decode(bytes.NewReader(raw))
		if err != nil || !reflect.DeepEqual(r, decoded) {
			t.Fatalf("%s round trip: %v", name, err)
		}
		for _, pkg := range r.Packages {
			idx := PackageLayer(pkg.Name)
			if idx < 0 || idx > i {
				t.Errorf("%s includes %s", name, pkg.Name)
			}
			for _, arch := range []string{"amd64", "arm64"} {
				paths := pkg.ForArch(arch).Paths
				for _, p := range paths {
					if strings.ContainsAny(p, "{}") {
						t.Errorf("unexpanded path %s", p)
					}
				}
				if pkg.Name == "libc6" && !slices.Contains(paths, "/usr/"+Linux(arch).Link) {
					t.Errorf("no %s loader", arch)
				}
			}
		}
	}
}

func TestExtensionRejectsExtraInputs(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "static.toml"), []byte(staticRecipe(t)), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../images/base-nossl.toml")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"base = \"debian:13\"\n" + string(data),
		strings.Replace(string(data), "libc.so.6", "libevil.so", 1),
		strings.Replace(string(data), "libc6", "libgcc-s1", 1),
		strings.Replace(string(data), "/usr/{loader_link}", "/bin/sh", 1),
		strings.Replace(string(data), "name =", "Name =", 1),
		string(data) + "\n[[file]]\npath=\"/unexpected\"\n",
	} {
		file := filepath.Join(dir, "base-nossl.toml")
		if err := os.WriteFile(file, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Load(file); err == nil {
			t.Error("unapproved inputs accepted", bad)
		}
	}
}
