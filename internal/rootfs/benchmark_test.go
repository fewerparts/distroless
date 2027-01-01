package rootfs

import (
	"bytes"
	"compress/gzip"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/inventory"
	"github.com/fewerparts/distroless/internal/oci"
	"github.com/fewerparts/distroless/internal/recipe"
)

type benchmarkInput struct {
	Entries []inventory.Entry
	Payload [][]byte
	Header  inventory.Header
	Layer   inventory.Layer
}

type measurement struct {
	MedianNS int64  `json:"median_ns"`
	PeakRSS  int64  `json:"peak_rss_bytes"`
	Digest   string `json:"-"`
}

func TestInventoryBenchmark(t *testing.T) {
	if os.Getenv("INVENTORY_BENCHMARK") != "1" {
		t.Skip("run make benchmark with a verified local build")
	}
	if stage := os.Getenv("INVENTORY_STAGE"); stage != "" {
		measure(t, stage)
		return
	}
	t.Chdir("../..")
	for _, name := range []string{"static", "small", "large"} {
		files, header, layer := fixture(t, name)
		var write benchmarkInput
		for _, n := range files {
			write.Entries = append(write.Entries, n.Entry)
			write.Payload = append(write.Payload, n.data)
		}
		plain := subprocess(t, "plain", write)
		recorded := subprocess(t, "record", write)
		if plain.Digest != recorded.Digest {
			t.Fatal("inventory recording changed the archive")
		}
		checked := subprocess(t, "verify", benchmarkInput{Header: header, Layer: layer})
		verified, err := inventory.Verify(header, []inventory.Layer{layer})
		if err != nil {
			t.Fatal(err)
		}
		if checked.Digest != inventory.Hash(verified.Data) {
			t.Fatal("benchmark inventory changed")
		}
		if name == "static" {
			existing, err := os.ReadFile(filepath.Join(benchmarkDir(t), runtime.GOARCH+".inventory.jsonl.gz"))
			if err != nil {
				t.Fatal(err)
			}
			if err := verified.Compare(existing); err != nil {
				t.Fatal(err)
			}
		}
		data, err := json.Marshal(map[string]any{
			"platform": header.Platform, "fixture": name, "samples": 7, "stats": verified.Stats,
			"plain": plain, "record": recorded, "verify": checked, "overhead_ns": recorded.MedianNS - plain.MedianNS,
		})
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("BENCHMARK %s\n", data)
	}
}

func subprocess(t *testing.T, stage string, input benchmarkInput) measurement {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err := gob.NewEncoder(&data).Encode(input); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestInventoryBenchmark$")
	cmd.Env = append(os.Environ(), "INVENTORY_STAGE="+stage)
	cmd.Stdin = &data
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v: %s", stage, err, output)
	}
	var result struct {
		NS     int64
		Peak   int64
		Digest string
	}
	if err := json.NewDecoder(bytes.NewReader(output)).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.NS <= 0 || result.Peak <= 0 || result.Digest == "" {
		t.Fatalf("incomplete benchmark %s: %+v", stage, result)
	}
	return measurement{result.NS, result.Peak, result.Digest}
}

func measure(t *testing.T, stage string) {
	var input benchmarkInput
	if err := gob.NewDecoder(os.Stdin).Decode(&input); err != nil {
		t.Fatal(err)
	}
	files := tree{}
	for i, e := range input.Entries {
		files[e.Path] = node{e, input.Payload[i]}
	}
	var times []int64
	var raw []byte
	for sample := 0; sample <= 7; sample++ {
		raw = nil
		runtime.GC()
		start := time.Now()
		if stage == "verify" {
			result, err := inventory.Verify(input.Header, []inventory.Layer{input.Layer})
			if err != nil {
				t.Fatal(err)
			}
			raw = result.Data
		} else {
			archive, err := files.write(stage == "record")
			if err != nil {
				t.Fatal(err)
			}
			raw = archive.Tar
		}
		elapsed := time.Since(start)
		if sample != 0 {
			times = append(times, elapsed.Nanoseconds())
		}
	}
	slices.Sort(times)
	if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"NS": times[len(times)/2], "Peak": peakRSS(t), "Digest": inventory.Hash(raw)}); err != nil {
		t.Fatal(err)
	}
}

func peakRSS(t *testing.T) int64 {
	if runtime.GOOS == "linux" {
		// wait4 can include the parent process's RSS from before exec.
		data, err := os.ReadFile("/proc/self/status")
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			if rest, ok := strings.CutPrefix(line, "VmHWM:"); ok {
				var kib int64
				if _, err := fmt.Sscanf(rest, "%d kB", &kib); err != nil {
					t.Fatal(err)
				}
				return kib * 1024
			}
		}
		t.Fatal("missing VmHWM in /proc/self/status")
	}
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		t.Fatal(err)
	}
	return usage.Maxrss
}

func benchmarkDir(t *testing.T) string {
	platform := os.Getenv("PLATFORM")
	if platform == "" {
		return "out/static"
	}
	if platform != "linux/"+runtime.GOARCH {
		t.Fatalf("benchmark requires the native platform linux/%s, got %s", runtime.GOARCH, platform)
	}
	return "out/static-" + runtime.GOARCH
}

func fixture(t *testing.T, name string) (tree, inventory.Header, inventory.Layer) {
	h := inventory.Header{Format: 1, Platform: "linux/" + runtime.GOARCH}
	if name == "static" {
		raw, err := os.ReadFile("images/static.toml")
		if err != nil {
			t.Fatal(err)
		}
		r, err := recipe.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		targets, err := debian.Inputs(r, h.Platform, true, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		layers, err := plan(Request{Recipe: raw, Target: targets[0]})
		if err != nil {
			t.Fatal(err)
		}
		files := layers[0]
		archive, err := files.write(true)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(benchmarkDir(t), "oci.tar"))
		if err != nil {
			t.Fatal(err)
		}
		l, err := oci.Read(data)
		if err != nil {
			t.Fatal(err)
		}
		h.LockSHA256, h.RecipeSHA256 = targets[0].LockSHA256, inventory.Hash(raw)
		for _, d := range l.Index.Manifests {
			if d.Platform == nil || d.Platform.OS != "linux" || d.Platform.Architecture != runtime.GOARCH {
				continue
			}
			var m v1.Manifest
			if err := json.Unmarshal(l.Blobs[d.Digest], &m); err != nil {
				t.Fatal(err)
			}
			if len(m.Layers) != 1 {
				t.Fatal("expected one runtime layer")
			}
			h.Manifest, h.Config = d.Digest.String(), m.Config.Digest.String()
			var cfg v1.Image
			if err := json.Unmarshal(l.Blobs[m.Config.Digest], &cfg); err != nil || len(cfg.RootFS.DiffIDs) != 1 {
				t.Fatal("invalid rootfs")
			}
			return files, h, inventory.Layer{Data: l.Blobs[m.Layers[0].Digest], Digest: m.Layers[0].Digest.String(), DiffID: cfg.RootFS.DiffIDs[0].String(), Expected: archive.Entries}
		}
		t.Fatal("missing native manifest")
	}
	count, size := 8192, 64
	if name == "large" {
		count, size = 4, 2<<20
	}
	files := tree{}
	for i := range count {
		path := fmt.Sprintf("/data-%05d", i)
		n := node{Entry: inventory.Entry{Path: path, Type: "file", Mode: 0o644, Origin: generated("benchmark", path)}, data: bytes.Repeat([]byte{byte(i)}, size)}
		if err := files.add(n); err != nil {
			t.Fatal(err)
		}
	}
	archive, err := files.write(true)
	if err != nil {
		t.Fatal(err)
	}
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write(archive.Tar); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	layer := inventory.Layer{Data: compressed.Bytes(), Digest: "sha256:" + inventory.Hash(compressed.Bytes()), DiffID: "sha256:" + inventory.Hash(archive.Tar), Expected: archive.Entries}
	return files, h, layer
}
