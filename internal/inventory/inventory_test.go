package inventory

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"slices"
	"strings"
	"testing"
)

type testEntry struct {
	header  tar.Header
	content string
}

func layer(t *testing.T, files []testEntry, expected []Entry) Layer {
	t.Helper()
	var raw, compressed bytes.Buffer
	w := tar.NewWriter(&raw)
	for _, f := range files {
		f.header.Size = int64(len(f.content))
		if err := w.WriteHeader(&f.header); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(f.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write(raw.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return Layer{Digest: "sha256:" + Hash(compressed.Bytes()), DiffID: "sha256:" + Hash(raw.Bytes()), Data: compressed.Bytes(), Expected: expected}
}

func TestVerifyChecksEachLayerBeforeApplyingLaterChanges(t *testing.T) {
	h := Header{Format: 1, Platform: "linux/amd64"}
	files := []testEntry{
		{tar.Header{Name: "d/", Mode: 0o755, Typeflag: tar.TypeDir}, ""},
		{tar.Header{Name: "d/file", Mode: 0o644, Typeflag: tar.TypeReg}, "ok"},
		{tar.Header{Name: "d/other", Mode: 0o644, Typeflag: tar.TypeReg}, "no"},
		{tar.Header{Name: "d/hard", Mode: 0o644, Typeflag: tar.TypeLink, Linkname: "d/file"}, ""},
		{tar.Header{Name: "d/sym", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "file"}, ""},
	}
	want := []Entry{
		{Path: "/d", Mode: 0o755, Type: "directory"},
		{Path: "/d/file", Mode: 0o644, Type: "file", Size: 2, SHA256: Hash([]byte("ok"))},
		{Path: "/d/other", Mode: 0o644, Type: "file", Size: 2, SHA256: Hash([]byte("no"))},
		{Path: "/d/hard", Mode: 0o644, Type: "hardlink", Target: "/d/file"},
		{Path: "/d/sym", Mode: 0o777, Type: "symlink", Target: "file"},
	}
	good := layer(t, files, want)
	result, err := Verify(h, []Layer{good})
	if err != nil || result.Stats.Paths != 5 || result.Stats.Payload != 4 {
		t.Fatalf("valid layer: %+v %v", result.Stats, err)
	}
	for name, mutate := range map[string]func([]testEntry){
		"bytes":    func(f []testEntry) { f[1].content = "no" },
		"mode":     func(f []testEntry) { f[1].header.Mode = 0o600 },
		"owner":    func(f []testEntry) { f[1].header.Uid = 42 },
		"group":    func(f []testEntry) { f[1].header.Gid = 42 },
		"hardlink": func(f []testEntry) { f[3].header.Linkname = "d/other" },
		"symlink":  func(f []testEntry) { f[4].header.Linkname = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := slices.Clone(files)
			mutate(bad)
			_, err := Verify(h, []Layer{layer(t, bad, want)})
			if err == nil || !strings.Contains(err.Error(), "/d/") {
				t.Fatalf("expected path error, got %v", err)
			}
		})
	}
	bad := append(slices.Clone(files), testEntry{tar.Header{Name: "d/hidden", Mode: 0o644, Typeflag: tar.TypeReg}, "hidden"})
	remove := layer(t, []testEntry{{tar.Header{Name: "d/.wh.hidden", Typeflag: tar.TypeReg}, ""}}, nil)
	if _, err := Verify(h, []Layer{layer(t, bad, want), remove}); err == nil || !strings.Contains(err.Error(), "layer 0") || !strings.Contains(err.Error(), "/d/hidden") {
		t.Fatalf("expected layer 0 to reject the hidden path, got %v", err)
	}
	if _, err := Verify(h, []Layer{good, remove}); err == nil || !strings.Contains(err.Error(), "layer 1") {
		t.Fatalf("accepted deletion: %v", err)
	}
}

func TestInventoryReportsMissingGeneratorInput(t *testing.T) {
	header := Header{Format: 1, Platform: "linux/arm64"}
	file := testEntry{header: tar.Header{Name: "bundle", Mode: 0o644, Typeflag: tar.TypeReg}, content: "ca"}
	entry := Entry{Path: "/bundle", Type: "file", Mode: 0o644, Size: 2, SHA256: Hash([]byte("ca")), Origin: Origin{
		Generator: "ca-bundle", Inputs: []Input{{Path: "/cert.crt", SHA256: Hash([]byte("ca"))}},
	}}
	makeResult := func() Result {
		got, err := Verify(header, []Layer{layer(t, []testEntry{file}, []Entry{entry})})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	expected := makeResult()
	if err := expected.Compare(expected.Data); err != nil {
		t.Fatal(err)
	}
	entry.Origin.Inputs = nil
	if err := expected.Compare(makeResult().Data); err == nil || !strings.Contains(err.Error(), "/bundle") {
		t.Fatalf("missing generator input: %v", err)
	}
	header.Platform = "linux/amd64"
	if err := expected.Compare(makeResult().Data); err == nil || !strings.Contains(err.Error(), "header") {
		t.Fatalf("wrong platform: %v", err)
	}
}

func TestOnlyIdenticalDirectoriesCanRecur(t *testing.T) {
	h := Header{Format: 1, Platform: "linux/amd64"}
	dir := Entry{Path: "/lib", Type: "directory", Mode: 0o755, Origin: Origin{Rule: "loader"}}
	file := Entry{Path: "/lib/libc", Type: "file", Mode: 0o644, Size: 1, SHA256: Hash([]byte("c"))}
	entries := []testEntry{{tar.Header{Name: "lib/", Mode: 0o755, Typeflag: tar.TypeDir}, ""}, {tar.Header{Name: "lib/libc", Mode: 0o644, Typeflag: tar.TypeReg}, "c"}}
	first := layer(t, entries, []Entry{dir, file})
	second := layer(t, entries[:1], []Entry{dir})
	result, err := Verify(h, []Layer{first, second})
	if err != nil || len(result.Records) != 3 || result.Stats.Paths != 2 {
		t.Fatal(result.Stats, err)
	}
	if _, err = Verify(h, []Layer{first, first}); err == nil {
		t.Fatal("accepted a replaced file")
	}
	dir.Mode = 0o700
	entries[0].header.Mode = 0o700
	if _, err = Verify(h, []Layer{first, layer(t, entries[:1], []Entry{dir})}); err == nil {
		t.Fatal("accepted changed directory mode")
	}
	dir.Mode, entries[0].header.Mode = 0o755, 0o755
	dir.Origin.Rule = "different"
	if _, err = Verify(h, []Layer{first, layer(t, entries[:1], []Entry{dir})}); err == nil {
		t.Fatal("accepted changed directory origin")
	}
}
