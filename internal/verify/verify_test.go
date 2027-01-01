package verify

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/inventory"
	"github.com/fewerparts/distroless/internal/oci"
	"github.com/fewerparts/distroless/internal/recipe"
)

func TestSizeLimits(t *testing.T) {
	limits, err := Budgets("../../policy/static.toml")
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range limits {
		if err := b.Check(inventory.Stats{Compressed: b.MaxCompressed, Uncompressed: b.MaxUncompressed}); err != nil {
			t.Fatal(err)
		}
		for _, bad := range []inventory.Stats{
			{Compressed: b.MaxCompressed + 1, Uncompressed: b.BaselineUncompressed},
			{Compressed: b.BaselineCompressed, Uncompressed: b.MaxUncompressed + 1},
			{},
		} {
			if err := b.Check(bad); err == nil {
				t.Errorf("accepted size %+v", bad)
			}
		}
	}
	raw, err := os.ReadFile("../../policy/static.toml")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "bad.toml")
	for _, input := range []string{strings.Split(string(raw), "[arm64]")[0], string(raw) + "\nlimit = 1\n", strings.ReplaceAll(string(raw), "max_compressed = ", "max_compressed = -")} {
		if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Budgets(path); err == nil {
			t.Errorf("accepted invalid policy %s", input)
		}
	}
}

func TestRebuildBoundary(t *testing.T) {
	makeCandidate := func() *candidate.Candidate {
		return &candidate.Candidate{
			Images: []oci.Image{{Inventory: inventory.Result{Data: []byte("inventory")}}},
			Summary: candidate.Summary{Platforms: []candidate.Platform{{
				Platform: "linux/amd64", Manifest: "manifest", Config: "config", Layer: "layer", DiffID: "diff", Inventory: "inventory",
			}}},
		}
	}
	a, b := makeCandidate(), makeCandidate()
	b.Summary.Index = "time-dependent index"
	b.Summary.Platforms[0].Provenance = "time-dependent provenance"
	if err := reproduces(a, b, 0); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*candidate.Platform){
		func(p *candidate.Platform) { p.Manifest = "different" },
		func(p *candidate.Platform) { p.Layer = "different" },
		func(p *candidate.Platform) { p.DiffID = "different" },
		func(p *candidate.Platform) { p.Config = "different" },
		func(p *candidate.Platform) { p.Inventory = "different" },
	} {
		b = makeCandidate()
		mutate(&b.Summary.Platforms[0])
		if err := reproduces(a, b, 0); err == nil {
			t.Errorf("accepted changed subject %+v", b.Summary)
		}
	}
	b = makeCandidate()
	b.Images[0].Inventory.Data[0] ^= 1
	if err := reproduces(a, b, 0); err == nil {
		t.Fatal("accepted altered inventory")
	}
}

func TestChanges(t *testing.T) {
	old := previous{manifest: "previous", size: oci.Size{Compressed: 5, Uncompressed: 25},
		packages: map[string]debian.Package{"demo": {Name: "demo", Version: "2", SHA256: "old"}, "former": {Name: "former", Version: "1"}},
		files: map[string]inventory.Entry{
			"/file": {Path: "/file", Type: "file", Size: 20, Mode: 0o644},
			"/link": {Path: "/link", Type: "symlink", Target: "file"},
			"/gone": {Path: "/gone", Type: "file", Size: 5},
		},
	}
	target := debian.Target{Archives: []debian.Archive{{Package: debian.Package{Name: "demo", Version: "1", SHA256: "new"}}}}
	current := inventory.Result{Stats: inventory.Stats{Compressed: 10, Uncompressed: 20}, Records: []inventory.Record{
		{Entry: inventory.Entry{Path: "/file", Type: "file", Size: 20, Mode: 0o600}},
		{Entry: inventory.Entry{Path: "/link", Type: "symlink", Target: "new"}},
		{Entry: inventory.Entry{Path: "/new", Type: "directory"}},
	}}
	d := changes(old, target, current)
	if d.Delta.Compressed != 5 || d.Delta.Uncompressed != -5 || d.Added != 1 || d.Removed != 1 || d.Modified != 2 || d.Largest[0].Path != "/file" ||
		!strings.Contains(d.Packages["demo"], "downgraded") || !strings.Contains(d.Packages["demo"], "SHA-256") || d.Packages["former"] != "removed 1" {
		t.Fatalf("unexpected changes: %+v", d)
	}
	if _, err := readPrevious(Platform{Subject: candidate.Platform{Inventory: "sha256:" + inventory.Hash([]byte("expected"))}}, []byte("tampered")); err == nil {
		t.Fatal("accepted different inventory in baseline")
	}
}

func TestFailedVerificationReplacesStaleSuccess(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "verification.json")
	if err := os.WriteFile(path, []byte(`{"status":"pass"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := recipe.Recipe{Name: "static", Suite: "trixie", Platforms: []string{"linux/amd64"}}
	err := Run(context.Background(), Options{Command: "verify", Dir: dir, Offline: true}, r, nil, io.Discard)
	if err == nil {
		t.Fatal("accepted missing inputs")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got Report
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != "fail" || got.Error == "" || got.Platforms[0].Checks["inputs"] != "fail" || got.Platforms[0].Checks["runtime"] != "pending" {
		t.Fatalf("misleading failure report: %s", data)
	}
}

func TestInventoryFailureIsScopedToSubject(t *testing.T) {
	dir := t.TempDir()
	c := &candidate.Candidate{}
	r := Report{}
	for _, arch := range []string{"amd64", "arm64"} {
		img := oci.Image{Inventory: inventory.Result{Data: []byte(arch)}}
		img.Config.Architecture = arch
		c.Images = append(c.Images, img)
		c.Summary.Platforms = append(c.Summary.Platforms, candidate.Platform{Platform: "linux/" + arch, Manifest: "subject-" + arch})
		if err := candidate.Write(dir, arch+".inventory.jsonl.gz", []byte("amd64")); err != nil {
			t.Fatal(err)
		}
		r.Platforms = append(r.Platforms, Platform{Checks: map[string]string{}})
	}
	err := r.checkInventories(c, dir)
	if err == nil || !strings.Contains(err.Error(), "linux/arm64 subject-arm64") || r.Platforms[0].Checks["inventory"] != "pass" || r.Platforms[1].Checks["inventory"] != "fail" {
		t.Fatalf("expected only arm64 to fail, got %v and %+v", err, r)
	}
}

func TestChangesCountFinalDirectoryOnce(t *testing.T) {
	dir := inventory.Entry{Path: "/usr", Type: "directory", Mode: 0o755}
	current := inventory.Result{Records: []inventory.Record{{Layer: 0, Entry: dir}, {Layer: 1, Entry: dir}, {Layer: 2, Entry: dir}}}
	before := previous{files: map[string]inventory.Entry{dir.Path: dir}}
	if got := changes(before, debian.Target{}, current); got.Added != 0 || got.Modified != 0 || got.Removed != 0 {
		t.Errorf("unchanged image: %+v", got)
	}
	if got := changes(previous{}, debian.Target{}, current); got.Added != 1 || got.Modified != 0 || got.Removed != 0 {
		t.Errorf("new image: %+v", got)
	}
	dir.Mode = 0o700
	before.files[dir.Path] = dir
	if got := changes(before, debian.Target{}, current); got.Added != 0 || got.Modified != 1 || got.Removed != 0 {
		t.Errorf("changed permissions: %+v", got)
	}
}

func TestPreviousInventoryLayerBoundaries(t *testing.T) {
	p := Platform{Subject: candidate.Platform{Platform: "linux/arm64", Manifest: "manifest", Config: "config", LockSHA256: "lock", Layers: []candidate.Layer{{Digest: "first"}, {Digest: "second"}}, Stats: inventory.Stats{Paths: 1}}}
	dir := inventory.Entry{Path: "/usr", Type: "directory", Mode: 0o755}
	first := inventory.Record{Entry: dir, Platform: p.Platform, Layer: 0, Digest: "first"}
	second := inventory.Record{Entry: dir, Platform: p.Platform, Layer: 1, Digest: "second"}
	load := func(entries ...inventory.Record) error {
		t.Helper()
		var data bytes.Buffer
		w := gzip.NewWriter(&data)
		enc := json.NewEncoder(w)
		if err := enc.Encode(inventory.Header{Format: 1, Platform: p.Platform, Manifest: p.Manifest, Config: p.Config, LockSHA256: p.LockSHA256}); err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if err := enc.Encode(entry); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		p.Inventory = "sha256:" + inventory.Hash(data.Bytes())
		_, err := readPrevious(p, data.Bytes())
		return err
	}
	if err := load(first, second); err != nil {
		t.Fatal(err)
	}
	bad := second
	bad.Entry.Mode = 0o777
	for _, records := range [][]inventory.Record{{first}, {first, first, second}, {second, first}, {first, second, first}, {first, bad}} {
		if err := load(records...); err == nil {
			t.Error("accepted inconsistent baseline", records)
		}
	}
}
