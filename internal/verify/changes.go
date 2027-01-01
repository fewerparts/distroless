package verify

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/inventory"
	"github.com/fewerparts/distroless/internal/oci"
)

type FileChange struct {
	Path   string `json:"path"`
	Action string `json:"action"`
	Before int64  `json:"before"`
	After  int64  `json:"after"`
}

type Changes struct {
	Baseline string            `json:"baseline"`
	Delta    oci.Size          `json:"delta"`
	Packages map[string]string `json:"packages"`
	Added    int               `json:"added"`
	Removed  int               `json:"removed"`
	Modified int               `json:"modified"`
	Largest  []FileChange      `json:"largest"`
}

type previous struct {
	manifest string
	size     oci.Size
	packages map[string]debian.Package
	files    map[string]inventory.Entry
}

func loadPrevious(dir, image, arch string, b Budget) (previous, error) {
	before := previous{size: oci.Size{Compressed: b.BaselineCompressed, Uncompressed: b.BaselineUncompressed}}
	if dir == "" {
		return before, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, "verification.json"))
	if err != nil {
		return before, err
	}
	var report Report
	if err := json.Unmarshal(raw, &report); err != nil {
		return before, err
	}
	if report.Format != 1 || report.Image != image || report.Status != "pass" || report.Command != "verify" {
		return before, errors.New("expected a successful verification report v1 for the same image as baseline")
	}
	for _, p := range report.Platforms {
		if p.Platform != "linux/"+arch {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, arch+".inventory.jsonl.gz"))
		if err != nil {
			return before, err
		}
		return readPrevious(p, data)
	}
	return before, fmt.Errorf("missing linux/%s baseline", arch)
}

func readPrevious(p Platform, data []byte) (previous, error) {
	before := previous{manifest: p.Manifest, size: oci.Size{Compressed: p.Stats.Compressed, Uncompressed: p.Stats.Uncompressed},
		packages: map[string]debian.Package{}, files: map[string]inventory.Entry{}}
	if got := "sha256:" + inventory.Hash(data); got != p.Inventory {
		return before, fmt.Errorf("baseline inventory expected %s, got %s", p.Inventory, got)
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return before, err
	}
	defer gz.Close()
	stream := &io.LimitedReader{R: gz, N: 128 << 20}
	dec := json.NewDecoder(stream)
	var h inventory.Header
	if err := dec.Decode(&h); err != nil {
		return before, err
	}
	if h.Format != 1 || h.Platform != p.Platform || h.Manifest != p.Manifest || h.Config != p.Config || h.LockSHA256 != p.LockSHA256 {
		return before, fmt.Errorf("baseline inventory header disagrees with %s %s", p.Platform, p.Manifest)
	}
	for _, pkg := range p.Scan.Packages {
		before.packages[pkg.Name] = debian.Package{Name: pkg.Name, Version: pkg.Version, Architecture: pkg.Arch, Source: pkg.Source, SourceVersion: pkg.SourceVersion}
	}
	layers := p.OrderedLayers()
	last := -1
	seen := map[string]bool{}
	for {
		var r inventory.Record
		if err := dec.Decode(&r); err == io.EOF {
			break
		} else if err != nil {
			return before, err
		}
		if r.Layer == last+1 {
			clear(seen)
			last = r.Layer
		}
		if r.Platform != h.Platform || r.Layer < 0 || r.Layer != last || r.Layer >= len(layers) || r.Digest != layers[r.Layer].Digest || r.Path == "" || seen[r.Path] ||
			(before.files[r.Path].Path != "" && !inventory.SameDirectory(before.files[r.Path], r.Entry)) {
			return before, fmt.Errorf("unexpected baseline entry %s", r.Path)
		}
		seen[r.Path] = true
		if pkg := r.Origin.Package; pkg != nil {
			src := before.packages[pkg.Name]
			if src.Name != pkg.Name || src.Version != pkg.Version || src.Architecture != pkg.Architecture || (src.SHA256 != "" && src.SHA256 != pkg.ArchiveSHA256) {
				return before, fmt.Errorf("baseline %s disagrees with package %s", r.Path, pkg.Name)
			}
			src.SHA256 = pkg.ArchiveSHA256
			before.packages[pkg.Name] = src
		}
		before.files[r.Path] = r.Entry
	}
	if last+1 != len(layers) {
		return before, fmt.Errorf("expected %d baseline layers, got %d", len(layers), last+1)
	}
	if stream.N <= 0 || len(before.files) != p.Stats.Paths || p.Stats.Paths == 0 {
		return before, fmt.Errorf("expected %d baseline paths, got %d", p.Stats.Paths, len(before.files))
	}
	for _, pkg := range before.packages {
		if pkg.SHA256 == "" {
			return before, fmt.Errorf("missing baseline package digest for %s", pkg.Name)
		}
	}
	return before, nil
}

func changes(before previous, target debian.Target, current inventory.Result) Changes {
	delta := Changes{Baseline: before.manifest, Packages: map[string]string{},
		Delta: oci.Size{Compressed: current.Stats.Compressed - before.size.Compressed, Uncompressed: current.Stats.Uncompressed - before.size.Uncompressed}}
	packages := maps.Clone(before.packages)
	for _, a := range target.Archives {
		old := packages[a.Name]
		now := debian.Package{Name: a.Name, Version: a.Version, Architecture: a.Architecture, Source: a.Source, SourceVersion: a.SourceVersion, SHA256: a.SHA256}
		if old != now {
			delta.Packages[a.Name] = debian.DescribeChange(old, now)
		}
		delete(packages, a.Name)
	}
	for name, old := range packages {
		delta.Packages[name] = debian.DescribeChange(old, debian.Package{})
	}
	files := maps.Clone(before.files)
	countedDirs := map[string]bool{}
	for _, r := range current.Records {
		if r.Type == "directory" {
			if countedDirs[r.Path] {
				continue
			}
			countedDirs[r.Path] = true
		}
		old, ok := files[r.Path]
		delete(files, r.Path)
		action := "added"
		if !ok {
			delta.Added++
		} else if old.Type != r.Type || old.UID != r.UID || old.GID != r.GID || old.Mode != r.Mode || old.Target != r.Target || old.Size != r.Size || old.SHA256 != r.SHA256 {
			delta.Modified++
			action = "modified"
		} else {
			continue
		}
		if old.Type == "file" || r.Type == "file" {
			delta.Largest = append(delta.Largest, FileChange{r.Path, action, old.Size, r.Size})
		}
	}
	delta.Removed = len(files)
	for path, old := range files {
		if old.Type == "file" {
			delta.Largest = append(delta.Largest, FileChange{path, "removed", old.Size, 0})
		}
	}
	slices.SortFunc(delta.Largest, func(a, b FileChange) int {
		if n := cmp.Compare(max(b.Before, b.After), max(a.Before, a.After)); n != 0 {
			return n
		}
		return strings.Compare(a.Path, b.Path)
	})
	delta.Largest = delta.Largest[:min(5, len(delta.Largest))]
	return delta
}

func CompareFiles(old, current inventory.Result) Changes {
	before := previous{size: oci.Size{Compressed: old.Stats.Compressed, Uncompressed: old.Stats.Uncompressed}, files: map[string]inventory.Entry{}}
	for _, r := range old.Records {
		before.files[r.Path] = r.Entry
	}
	return changes(before, debian.Target{}, current)
}
