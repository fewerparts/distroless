package oci

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"testing"

	"github.com/opencontainers/go-digest"
	"github.com/opencontainers/image-spec/specs-go"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
)

func TestPinnedReferenceAndIsolatedSubject(t *testing.T) {
	layout := New()
	add := func(media string, data []byte) v1.Descriptor {
		d := v1.Descriptor{MediaType: media, Size: int64(len(data)), Digest: digest.FromBytes(data)}
		layout.Blobs[d.Digest] = data
		return d
	}
	marshal := func(value any) []byte {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	platform := v1.Platform{OS: "linux", Architecture: "arm64", Variant: "v8"}
	cfg := v1.Image{Platform: platform, RootFS: v1.RootFS{Type: "layers"}}
	manifest := v1.Manifest{Versioned: specs.Versioned{SchemaVersion: 2}, MediaType: v1.MediaTypeImageManifest}
	var size Size
	for _, content := range []string{"first", "second"} {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		manifest.Layers = append(manifest.Layers, add(v1.MediaTypeImageLayerGzip, buf.Bytes()))
		cfg.RootFS.DiffIDs = append(cfg.RootFS.DiffIDs, digest.FromString(content))
		size.Compressed += int64(buf.Len())
		size.Uncompressed += int64(len(content))
	}
	archive := func() ([]byte, string) {
		manifest.Config = add(v1.MediaTypeImageConfig, marshal(cfg))
		ref := add(v1.MediaTypeImageManifest, marshal(manifest))
		ref.Platform = &platform
		layout.Index.Manifests = []v1.Descriptor{ref}
		raw, err := layout.Tar()
		if err != nil {
			t.Fatal(err)
		}
		return raw, ref.Digest.String()
	}
	raw, pin := archive()
	_, img, got, err := ReadReference(raw, "arm64", pin)
	if err != nil || size != got {
		t.Fatalf("expected %+v, got %+v %v", size, got, err)
	}
	if _, _, _, err := ReadReference(raw, "amd64", pin); err == nil {
		t.Fatal("accepted wrong platform")
	}
	if _, _, _, err := ReadReference(raw, "arm64", digest.FromString("changed").String()); err == nil {
		t.Fatal("accepted wrong pin")
	}
	other := add(v1.MediaTypeImageManifest, []byte("other architecture"))
	layout.Index.Manifests = append(layout.Index.Manifests, other)
	single := layout.Single(img)
	if len(single.Index.Manifests) != 1 || len(single.Blobs) != 4 || single.Blobs[other.Digest] != nil {
		t.Fatal("leaked another platform into scan")
	}
	if _, err := layout.DockerArchive(img, "local:test"); err != nil {
		t.Fatal(err)
	}
	if layout.Index.Manifests[0].Annotations != nil {
		t.Fatal("loading a local tag mutated the subject")
	}
	cfg.RootFS.DiffIDs[0] = digest.FromString("wrong")
	raw, pin = archive()
	if _, _, _, err := ReadReference(raw, "arm64", pin); err == nil {
		t.Fatal("accepted wrong uncompressed digest")
	}
}
