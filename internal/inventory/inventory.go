package inventory

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
)

type Header struct {
	Format       int    `json:"format"`
	Platform     string `json:"platform"`
	Manifest     string `json:"manifest"`
	Config       string `json:"config"`
	RecipeSHA256 string `json:"recipe_sha256"`
	LockSHA256   string `json:"lock_sha256"`
}

type Record struct {
	Platform string `json:"platform"`
	Layer    int    `json:"layer"`
	Digest   string `json:"layer_digest"`
	Entry
}

type Layer struct {
	Digest   string
	DiffID   string
	Data     []byte
	Expected []Entry
}

type Stats struct {
	Paths        int   `json:"paths"`
	Payload      int64 `json:"payload_bytes"`
	Compressed   int64 `json:"compressed_bytes"`
	Uncompressed int64 `json:"uncompressed_bytes"`
	Inventory    int   `json:"inventory_bytes"`
	Gzip         int   `json:"inventory_gzip_bytes"`
}

type Result struct {
	Stats   Stats
	Records []Record
	Data    []byte
}

func SameDirectory(a, b Entry) bool { return a.Type == "directory" && reflect.DeepEqual(a, b) }

func Verify(header Header, layers []Layer) (Result, error) {
	var result Result
	if len(layers) == 0 {
		return result, errors.New("empty image")
	}
	final := make(map[string]Entry)
	var raw bytes.Buffer
	encoder := json.NewEncoder(&raw)
	if err := encoder.Encode(header); err != nil {
		return result, err
	}
	for i, l := range layers {
		ordered, size, err := checkLayer(l)
		if err != nil {
			return result, fmt.Errorf("%s layer %d (%s): %w", header.Platform, i, l.Digest, err)
		}
		result.Stats.Compressed += int64(len(l.Data))
		result.Stats.Uncompressed += size
		for _, e := range ordered {
			if old, exists := final[e.Path]; exists && !SameDirectory(old, e) {
				return result, fmt.Errorf("unexpected replacement of %s", e.Path)
			}
			if e.Type == "hardlink" && final[e.Target].Type != "file" {
				return result, fmt.Errorf("%s: missing hard link source %s", e.Path, e.Target)
			}
			final[e.Path] = e
			result.Stats.Payload += e.Size
			record := Record{header.Platform, i, l.Digest, e}
			if err := encoder.Encode(record); err != nil {
				return result, err
			}
			result.Records = append(result.Records, record)
		}
	}
	if err := CheckLinks(final); err != nil {
		return result, err
	}
	var compressed bytes.Buffer
	result.Stats.Inventory = raw.Len()
	w := gzip.NewWriter(&compressed)
	if _, err := raw.WriteTo(w); err != nil {
		return result, err
	}
	if err := w.Close(); err != nil {
		return result, err
	}
	result.Data = compressed.Bytes()
	result.Stats.Paths = len(final)
	result.Stats.Gzip = len(result.Data)
	return result, nil
}

func checkLayer(l Layer) ([]Entry, int64, error) {
	if "sha256:"+Hash(l.Data) != l.Digest {
		return nil, 0, errors.New("compressed layer digest mismatch")
	}
	src := bytes.NewReader(l.Data)
	gz, err := gzip.NewReader(src)
	if err != nil {
		return nil, 0, err
	}
	defer gz.Close()
	gz.Multistream(false)
	const maxLayer = 128 << 20
	limited := &io.LimitedReader{R: gz, N: maxLayer + 1}
	hash := sha256.New()
	stream := io.TeeReader(limited, hash)
	reader := tar.NewReader(stream)
	expected := make(map[string]Entry)
	for _, e := range l.Expected {
		if _, ok := expected[e.Path]; ok {
			return nil, 0, fmt.Errorf("duplicate expected path %s", e.Path)
		}
		expected[e.Path] = e
	}
	var ordered []Entry
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, err
		}
		got, err := Describe(h)
		if err != nil {
			return nil, 0, err
		}
		want, ok := expected[got.Path]
		if !ok {
			return nil, 0, fmt.Errorf("unexpected or duplicate path %s", got.Path)
		}
		delete(expected, got.Path)
		if h.ModTime.Unix() != 0 {
			return nil, 0, fmt.Errorf("%s: unexpected timestamp %s", got.Path, h.ModTime)
		}
		if got.Type == "file" {
			content := sha256.New()
			if _, err := io.Copy(content, reader); err != nil {
				return nil, 0, err
			}
			got.SHA256 = fmt.Sprintf("%x", content.Sum(nil))
		}
		got.Origin = want.Origin
		if !reflect.DeepEqual(want, got) {
			return nil, 0, fmt.Errorf("%s: expected %s mode %#o owner %d:%d size %d hash %s link %q, got %s mode %#o owner %d:%d size %d hash %s link %q",
				got.Path, want.Type, want.Mode, want.UID, want.GID, want.Size, want.SHA256, want.Target,
				got.Type, got.Mode, got.UID, got.GID, got.Size, got.SHA256, got.Target)
		}
		ordered = append(ordered, got)
	}
	for name := range expected {
		return nil, 0, fmt.Errorf("missing path %s", name)
	}
	padding, err := io.ReadAll(io.LimitReader(stream, 1<<20))
	if err != nil {
		return nil, 0, err
	}
	if len(bytes.Trim(padding, "\x00")) != 0 || len(padding) == 1<<20 || src.Len() != 0 || limited.N == 0 {
		return nil, 0, errors.New("trailing data or oversized layer")
	}
	if fmt.Sprintf("sha256:%x", hash.Sum(nil)) != l.DiffID {
		return nil, 0, errors.New("uncompressed layer digest mismatch")
	}
	return ordered, maxLayer + 1 - limited.N, nil
}

func (r Result) Compare(data []byte) error {
	if bytes.Equal(data, r.Data) {
		return nil
	}
	return fmt.Errorf("%s: inventory differs from verified package and generator inputs, expected sha256:%s, got sha256:%s", r.difference(data), Hash(r.Data), Hash(data))
}

func (r Result) difference(data []byte) string {
	got, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return "invalid gzip header"
	}
	defer got.Close()
	want, err := gzip.NewReader(bytes.NewReader(r.Data))
	if err != nil {
		return "invalid expected inventory"
	}
	defer want.Close()
	a, b := bufio.NewScanner(want), bufio.NewScanner(io.LimitReader(got, int64(r.Stats.Inventory)+1))
	a.Buffer(nil, 2<<20)
	b.Buffer(nil, 2<<20)
	if !a.Scan() || !b.Scan() || !bytes.Equal(a.Bytes(), b.Bytes()) {
		return "header"
	}
	for _, record := range r.Records {
		if !a.Scan() || !b.Scan() || !bytes.Equal(a.Bytes(), b.Bytes()) {
			return record.Path
		}
	}
	return "compressed inventory"
}
