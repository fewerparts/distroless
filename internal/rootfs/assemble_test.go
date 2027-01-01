package rootfs

import (
	"archive/tar"
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/inventory"
	"github.com/fewerparts/distroless/internal/recipe"
)

func TestRejectUnsafeInputs(t *testing.T) {
	for _, header := range []tar.Header{
		{Name: "../etc/shadow", Typeflag: tar.TypeReg},
		{Name: "/etc/shadow", Typeflag: tar.TypeReg},
		{Name: "usr/../../passwd", Typeflag: tar.TypeReg},
		{Name: "usr/./a", Typeflag: tar.TypeReg},
		{Name: "dev/null", Typeflag: tar.TypeChar},
		{Name: "fifo", Typeflag: tar.TypeFifo},
		{Name: "a", Typeflag: tar.TypeReg, Mode: 0o4755},
		{Name: "a", Typeflag: tar.TypeReg, Mode: 0o2755},
		{Name: "a", Typeflag: tar.TypeReg, Xattrs: map[string]string{"security.capability": "data"}},
		{Name: "a", Typeflag: tar.TypeReg, PAXRecords: map[string]string{"SCHILY.xattr.security.capability": "data"}},
		{Name: "a", Typeflag: tar.TypeLink, Linkname: "../b"},
		{Name: "a/.wh.b", Typeflag: tar.TypeReg},
	} {
		if _, err := inventory.Describe(&header); err == nil {
			t.Errorf("accepted unsafe header %+v", header)
		}
	}
	for _, n := range []node{
		{inventory.Entry{Path: "/etc/data", Type: "file", Mode: 0o755}, []byte("data")},
		{inventory.Entry{Path: "/etc/data", Type: "file", Mode: 0o644}, []byte("#!/bin/sh\n")},
		{inventory.Entry{Path: "/etc/data", Type: "file", Mode: 0o644}, []byte("\x7fELF")},
	} {
		if err := (tree{}).add(n); err == nil {
			t.Errorf("accepted %+v", n)
		}
	}
}

func TestRejectCollisionAndLinkParent(t *testing.T) {
	files := tree{}
	first := node{Entry: inventory.Entry{Path: "/etc", Type: "symlink", Target: "/elsewhere"}}
	if err := files.add(first); err != nil {
		t.Fatal(err)
	}
	if err := files.add(first); err == nil {
		t.Error("accepted duplicate path")
	}
	if err := files.add(node{Entry: inventory.Entry{Path: "/etc/file", Type: "file", Mode: 0o644}}); err != nil {
		t.Fatal(err)
	}
	if err := files.parents(); err == nil {
		t.Fatal("accepted a symlink in a parent path")
	}
}

func TestMetadataAndOrdering(t *testing.T) {
	files := tree{}
	data := []byte("types\n")
	pkg := debian.Package{Name: "media-types", Version: "13.0", Source: "media-types", SourceVersion: "13.0", Architecture: "all", SHA256: inventory.Hash(nil)}
	raw := new(bytes.Buffer)
	w := tar.NewWriter(raw)
	for _, name := range []string{"./etc/mime.types", "./usr/bin/ignored"} {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := files.selectPackage(tar.NewReader(raw), pkg, recipe.Package{Paths: []string{"/etc/mime.types"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := files.parents(); err != nil {
		t.Fatal(err)
	}
	if _, ok := files["/usr/bin/ignored"]; ok {
		t.Fatal("unselected file")
	}
	sums := files["/var/lib/dpkg/status.d/media-types.md5sums"]
	if !bytes.Contains(sums.data, []byte("  etc/mime.types\n")) || bytes.Contains(sums.data, []byte("ignored")) {
		t.Fatalf("incorrect sums %s", sums.data)
	}
	first, err := files.write(true)
	if err != nil {
		t.Fatal(err)
	}
	second, err := files.write(true)
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatalf("unstable archive: %v", err)
	}
	for _, e := range first.Entries {
		if e.Path == "/etc/mime.types" && (e.SHA256 != inventory.Hash(data) || e.Origin.SHA256 != e.SHA256 || e.Origin.Package.ArchiveSHA256 != pkg.SHA256) {
			t.Fatalf("bad package provenance: %+v", e)
		}
	}
}

func TestMissingGeneratorInputs(t *testing.T) {
	for _, spec := range []recipe.Entry{
		{Path: "/etc/localtime", Generator: "localtime", Inputs: []string{"tzdata:/usr/share/zoneinfo/Etc/UTC"}},
		{Path: "/etc/ssl/certs/ca-certificates.crt", Generator: "ca-bundle"},
	} {
		err := (tree{}).generate(recipe.Recipe{Files: []recipe.Entry{spec}}, nil)
		if err == nil || !strings.Contains(err.Error(), "generator input") {
			t.Errorf("%s: expected missing inputs error, got %v", spec.Generator, err)
		}
	}
}
