package oci

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"

	"github.com/opencontainers/go-digest"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
)

type Size struct {
	Compressed   int64 `json:"compressed_bytes"`
	Uncompressed int64 `json:"uncompressed_bytes"`
}

func ReadReference(data []byte, arch, pin string) (*Layout, Image, Size, error) {
	var img Image
	var size Size
	layout, err := read(data, true)
	if err != nil {
		return nil, img, size, err
	}
	if len(layout.Index.Manifests) != 1 {
		return nil, img, size, fmt.Errorf("expected one pinned reference for linux/%s", arch)
	}
	d := layout.Index.Manifests[0]
	if d.Digest.String() != pin || d.Platform == nil || d.Platform.OS != "linux" || d.Platform.Architecture != arch {
		return nil, img, size, fmt.Errorf("expected linux/%s reference %s, got %+v %s", arch, pin, d.Platform, d.Digest)
	}
	img.Descriptor = d
	raw, err := layout.blob(d, v1.MediaTypeImageManifest)
	if err != nil {
		return nil, img, size, err
	}
	if err := json.Unmarshal(raw, &img.Manifest); err != nil {
		return nil, img, size, err
	}
	m := img.Manifest
	if m.SchemaVersion != 2 || m.MediaType != v1.MediaTypeImageManifest || len(m.Layers) == 0 {
		return nil, img, size, fmt.Errorf("invalid OCI reference manifest %s", pin)
	}
	raw, err = layout.blob(m.Config, v1.MediaTypeImageConfig)
	if err != nil {
		return nil, img, size, err
	}
	if err := json.Unmarshal(raw, &img.Config); err != nil {
		return nil, img, size, err
	}
	if img.Config.Architecture != arch || img.Config.OS != "linux" || len(img.Config.RootFS.DiffIDs) != len(m.Layers) || img.Config.RootFS.Type != "layers" {
		return nil, img, size, fmt.Errorf("expected reference config for linux/%s with %d layers", arch, len(m.Layers))
	}
	for i, layer := range m.Layers {
		data, err := layout.blob(layer, v1.MediaTypeImageLayerGzip)
		if err != nil {
			return nil, img, size, err
		}
		r, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, img, size, err
		}
		h := digest.SHA256.Digester()
		n, err := io.Copy(h.Hash(), io.LimitReader(r, 128<<20))
		r.Close()
		if err != nil {
			return nil, img, size, err
		}
		if n >= 128<<20 || h.Digest() != img.Config.RootFS.DiffIDs[i] {
			return nil, img, size, fmt.Errorf("reference layer %d: expected %s, got %s after %d bytes", i, img.Config.RootFS.DiffIDs[i], h.Digest(), n)
		}
		size.Compressed += layer.Size
		size.Uncompressed += n
	}
	return layout, img, size, nil
}
