package oci

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/opencontainers/go-digest"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/fewerparts/distroless/internal/inventory"
)

type Expected struct {
	Architecture string
	LockSHA256   string
	RecipeSHA256 string
	Entries      [][]inventory.Entry
}

type Image struct {
	Descriptor v1.Descriptor
	Manifest   v1.Manifest
	Config     v1.Image
	Provenance v1.Descriptor
	Inventory  inventory.Result
}

func (l *Layout) manifest(d v1.Descriptor) (v1.Manifest, error) {
	var m v1.Manifest
	raw, err := l.blob(d, v1.MediaTypeImageManifest)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	if m.SchemaVersion != 2 || m.MediaType != v1.MediaTypeImageManifest || len(m.Layers) < 1 || len(m.Layers) > 4 {
		return m, fmt.Errorf("%s: invalid OCI manifest or layer count", d.Digest)
	}
	return m, nil
}

func (l *Layout) verifyImage(descriptor v1.Descriptor, want Expected) (Image, error) {
	var image Image
	arch := want.Architecture
	if descriptor.Platform == nil || descriptor.Platform.OS != "linux" || descriptor.Platform.Architecture != arch || descriptor.Platform.Variant != "" {
		return image, fmt.Errorf("expected manifest for linux/%s", arch)
	}
	m, err := l.manifest(descriptor)
	if err != nil {
		return image, err
	}
	if m.Subject != nil || m.ArtifactType != "" || len(m.Layers) != len(want.Entries) {
		return image, fmt.Errorf("expected a runnable manifest with %d layers, got %d", len(want.Entries), len(m.Layers))
	}
	raw, err := l.blob(m.Config, v1.MediaTypeImageConfig)
	if err != nil {
		return image, err
	}
	var config v1.Image
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return image, err
	}
	expected := v1.ImageConfig{
		User: "65532:65532", WorkingDir: "/",
		Env:    []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"},
		Labels: map[string]string{"io.fewerparts.debian.lock.sha256": want.LockSHA256, v1.AnnotationSource: Source},
	}
	if config.OS != "linux" || config.Architecture != arch || config.Variant != "" ||
		!reflect.DeepEqual(config.Config, expected) || config.RootFS.Type != "layers" || len(config.RootFS.DiffIDs) != len(m.Layers) ||
		config.Created == nil || config.Created.Unix() != 0 {
		return image, fmt.Errorf("%s: image config disagrees with linux/%s, nonroot defaults or lock %s", descriptor.Digest, arch, want.LockSHA256)
	}
	var layers []inventory.Layer
	for i, layer := range m.Layers {
		data, err := l.blob(layer, v1.MediaTypeImageLayerGzip)
		if err != nil {
			return image, err
		}
		layers = append(layers, inventory.Layer{Digest: layer.Digest.String(), DiffID: config.RootFS.DiffIDs[i].String(), Data: data, Expected: want.Entries[i]})
	}
	header := inventory.Header{Format: 1, Platform: "linux/" + arch, Manifest: descriptor.Digest.String(), Config: m.Config.Digest.String(),
		RecipeSHA256: want.RecipeSHA256, LockSHA256: want.LockSHA256}
	result, err := inventory.Verify(header, layers)
	if err != nil {
		return image, err
	}
	return Image{Descriptor: descriptor, Manifest: m, Config: config, Inventory: result}, nil
}

func (l *Layout) verifyProvenance(d, subject v1.Descriptor) (v1.Manifest, error) {
	m, err := l.manifest(d)
	if err != nil {
		return m, err
	}
	if len(m.Layers) != 1 || d.Platform == nil || d.Platform.OS != "unknown" || d.Platform.Architecture != "unknown" ||
		d.Annotations["vnd.docker.reference.type"] != "attestation-manifest" || d.Annotations["vnd.docker.reference.digest"] != subject.Digest.String() ||
		m.ArtifactType != "application/vnd.docker.attestation.manifest.v1+json" || m.Subject == nil ||
		m.Subject.Digest != subject.Digest || m.Subject.Size != subject.Size || m.Subject.MediaType != subject.MediaType {
		return m, fmt.Errorf("%s: provenance subject mismatch", subject.Digest)
	}
	empty, err := l.blob(m.Config, "application/vnd.oci.empty.v1+json")
	if err != nil || string(empty) != "{}" {
		return m, errors.New("invalid attestation config")
	}
	raw, err := l.blob(m.Layers[0], "application/vnd.in-toto+json")
	if err != nil {
		return m, err
	}
	var statement struct {
		Type          string `json:"_type"`
		PredicateType string
		Predicate     struct {
			BuildDefinition struct {
				InternalParameters struct{ TargetPlatform string }
			}
		}
	}
	if err := json.Unmarshal(raw, &statement); err != nil {
		return m, err
	}
	if statement.Type != "https://in-toto.io/Statement/v1" || statement.PredicateType != "https://slsa.dev/provenance/v1" ||
		statement.Predicate.BuildDefinition.InternalParameters.TargetPlatform != "linux/"+subject.Platform.Architecture {
		return m, fmt.Errorf("%s: invalid provenance statement", subject.Digest)
	}
	return m, nil
}

func (l *Layout) Verify(expected []Expected) ([]Image, error) {
	if l.Index.Annotations[v1.AnnotationSource] != Source {
		return nil, errors.New("missing or incorrect OCI source")
	}
	if len(expected) == 0 || len(l.Index.Manifests) != 2*len(expected) {
		return nil, fmt.Errorf("expected exactly %d images and their provenance", len(expected))
	}
	seen := map[digest.Digest]bool{}
	var images []Image
	for i, want := range expected {
		d, att := l.Index.Manifests[2*i], l.Index.Manifests[2*i+1]
		img, err := l.verifyImage(d, want)
		if err != nil {
			return nil, fmt.Errorf("linux/%s: %w", want.Architecture, err)
		}
		m, err := l.verifyProvenance(att, d)
		if err != nil {
			return nil, err
		}
		img.Provenance = att
		for _, desc := range append([]v1.Descriptor{d, img.Manifest.Config, att, m.Config, m.Layers[0]}, img.Manifest.Layers...) {
			seen[desc.Digest] = true
		}
		images = append(images, img)
	}
	if len(seen) != len(l.Blobs) {
		return nil, errors.New("OCI archive contains unreferenced blobs")
	}
	return images, nil
}
