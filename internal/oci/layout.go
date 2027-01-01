package oci

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/opencontainers/go-digest"
	"github.com/opencontainers/image-spec/specs-go"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
)

const Source = "https://github.com/fewerparts/distroless"

type Layout struct {
	Index       v1.Index
	IndexDigest digest.Digest
	Blobs       map[digest.Digest][]byte
}

func New() *Layout {
	return &Layout{Index: v1.Index{Versioned: specs.Versioned{SchemaVersion: 2}, MediaType: v1.MediaTypeImageIndex}, Blobs: make(map[digest.Digest][]byte)}
}

func Read(data []byte) (*Layout, error) {
	return read(data, false)
}

func read(data []byte, dockerCopy bool) (*Layout, error) {
	l := New()
	r := tar.NewReader(bytes.NewReader(data))
	seen := map[string]bool{}
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if dockerCopy {
			if h.Typeflag == tar.TypeDir && h.Name == "./" {
				continue
			}
			h.Name = strings.TrimPrefix(h.Name, "./")
		}
		if h.Typeflag == tar.TypeDir && (h.Name == "blobs/" || h.Name == "blobs/sha256/") {
			continue
		}
		if h.Typeflag != tar.TypeReg || seen[h.Name] || h.Size > 128<<20 {
			return nil, fmt.Errorf("invalid or duplicate OCI entry %q", h.Name)
		}
		seen[h.Name] = true
		raw, err := io.ReadAll(r)
		if err != nil {
			return nil, err
		}
		switch h.Name {
		case "index.json":
			var idx v1.Index
			if err := json.Unmarshal(raw, &idx); err != nil {
				return nil, err
			}
			if idx.SchemaVersion != 2 || idx.MediaType != v1.MediaTypeImageIndex || len(idx.Manifests) == 0 {
				return nil, errors.New("expected a populated OCI v1 index")
			}
			l.Index = idx
			l.IndexDigest = digest.FromBytes(raw)
		case "oci-layout":
			var file v1.ImageLayout
			if err := json.Unmarshal(raw, &file); err != nil || file.Version != v1.ImageLayoutVersion {
				return nil, errors.New("invalid OCI layout version")
			}
		default:
			d := digest.FromBytes(raw)
			if h.Name != "blobs/sha256/"+d.Encoded() {
				return nil, fmt.Errorf("unexpected OCI entry or digest mismatch: %q", h.Name)
			}
			l.Blobs[d] = raw
		}
	}
	if !seen["oci-layout"] || !seen["index.json"] {
		return nil, errors.New("incomplete OCI layout")
	}
	return l, nil
}

func (l *Layout) blob(d v1.Descriptor, media string) ([]byte, error) {
	raw, ok := l.Blobs[d.Digest]
	if !ok || d.MediaType != media || d.Size != int64(len(raw)) || d.Digest != digest.FromBytes(raw) ||
		len(d.URLs) != 0 || (d.Data != nil && !bytes.Equal(d.Data, raw)) {
		return nil, fmt.Errorf("invalid %s descriptor %s (expected local content with %d bytes)", media, d.Digest, d.Size)
	}
	return raw, nil
}

func (l *Layout) addExport(raw []byte) error {
	part, err := Read(raw)
	if err != nil {
		return err
	}
	if len(part.Index.Manifests) != 1 {
		return errors.New("expected one BuildKit index")
	}
	descriptor := part.Index.Manifests[0]
	nested, err := part.blob(descriptor, v1.MediaTypeImageIndex)
	if err != nil {
		return err
	}
	var idx v1.Index
	if err := json.Unmarshal(nested, &idx); err != nil {
		return err
	}
	if idx.MediaType != v1.MediaTypeImageIndex || idx.SchemaVersion != 2 || len(idx.Manifests) != 2 {
		return errors.New("expected a runnable manifest and its provenance")
	}
	l.Index.Manifests = append(l.Index.Manifests, idx.Manifests...)
	delete(part.Blobs, descriptor.Digest)
	maps.Copy(l.Blobs, part.Blobs)
	return nil
}

func Combine(exports ...[]byte) ([]byte, error) {
	l := New()
	l.Index.Annotations = map[string]string{v1.AnnotationSource: Source}
	for _, raw := range exports {
		if err := l.addExport(raw); err != nil {
			return nil, err
		}
	}
	return l.Tar()
}

func (l *Layout) Files() (map[string][]byte, error) {
	index, err := json.Marshal(l.Index)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{"index.json": index, "oci-layout": []byte(`{"imageLayoutVersion":"1.0.0"}`)}
	for d, b := range l.Blobs {
		if d != digest.FromBytes(b) {
			return nil, fmt.Errorf("invalid digest %s", d)
		}
		files["blobs/sha256/"+d.Encoded()] = b
	}
	return files, nil
}

func (l *Layout) Tar() ([]byte, error) {
	files, err := l.Files()
	if err != nil {
		return nil, err
	}
	return TarFiles(files)
}

func TarFiles(files map[string][]byte) ([]byte, error) {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		data := files[name]
		if strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
			return nil, fmt.Errorf("invalid blob name %q", name)
		}
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Typeflag: tar.TypeReg, Size: int64(len(data))}); err != nil {
			return nil, err
		}
		if _, err := w.Write(data); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
