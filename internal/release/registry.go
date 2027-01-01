package release

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/opencontainers/go-digest"
	"github.com/opencontainers/image-spec/specs-go"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"

	"github.com/fewerparts/distroless/internal/oci"
)

const evidenceType = "application/vnd.fewerparts.verification.v1"
const rolling = "debian13"

func resolve(ctx context.Context, store oras.ReadOnlyTarget, tag string) (digest.Digest, error) {
	d, err := store.Resolve(ctx, tag)
	if errors.Is(err, errdef.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if err := d.Digest.Validate(); err != nil {
		return "", err
	}
	return d.Digest, nil
}

func setTag(ctx context.Context, store oras.Target, tag string, d v1.Descriptor, previous digest.Digest) error {
	current, err := resolve(ctx, store, tag)
	if err != nil {
		return err
	}
	if current == d.Digest {
		return nil
	}
	if current != previous || (tag != rolling && current != "") {
		return fmt.Errorf("tag %s conflict: expected %q, found %q", tag, previous, current)
	}
	if err := store.Tag(ctx, d, tag); err != nil {
		return err
	}
	got, err := store.Resolve(ctx, tag)
	if err != nil {
		return err
	}
	if got.Digest != d.Digest {
		return fmt.Errorf("%s: expected %s, got %s", tag, d.Digest, got.Digest)
	}
	return nil
}

func push(ctx context.Context, dst oras.Target, d v1.Descriptor, data []byte) error {
	if d.Digest != digest.FromBytes(data) || int64(len(data)) != d.Size {
		return fmt.Errorf("content mismatch for %s", d.Digest)
	}
	if err := dst.Push(ctx, d, bytes.NewReader(data)); err != nil && !errors.Is(err, errdef.ErrAlreadyExists) {
		return err
	}
	return nil
}

func uploadImage(ctx context.Context, dst oras.Target, l *oci.Layout) (v1.Descriptor, error) {
	index, err := json.Marshal(l.Index)
	if err != nil {
		return v1.Descriptor{}, err
	}
	root := content.NewDescriptorFromBytes(v1.MediaTypeImageIndex, index)
	if root.Digest != l.IndexDigest {
		return root, errors.New("index encoding changed")
	}
	seen := map[digest.Digest]bool{}
	for _, d := range l.Index.Manifests {
		var m v1.Manifest
		if err := json.Unmarshal(l.Blobs[d.Digest], &m); err != nil {
			return root, err
		}
		for _, blob := range append(append([]v1.Descriptor{m.Config}, m.Layers...), d) {
			if !seen[blob.Digest] {
				if err := push(ctx, dst, blob, l.Blobs[blob.Digest]); err != nil {
					return root, err
				}
				seen[blob.Digest] = true
			}
		}
	}
	if len(seen) != len(l.Blobs) {
		return root, errors.New("unreferenced OCI content")
	}
	return root, push(ctx, dst, root, index)
}

func fetch(ctx context.Context, store oras.ReadOnlyTarget, d v1.Descriptor, maxSize int64) ([]byte, error) {
	if d.Size <= 0 || d.Size > maxSize || d.Digest.Validate() != nil || d.Digest.Algorithm() != digest.SHA256 || len(d.URLs) > 0 {
		return nil, fmt.Errorf("unexpected registry descriptor %s size %d", d.Digest, d.Size)
	}
	data, err := content.FetchAll(ctx, store, d)
	if err != nil {
		return nil, err
	}
	if d.Digest != digest.FromBytes(data) || int64(len(data)) != d.Size {
		return nil, fmt.Errorf("remote content mismatch for %s", d.Digest)
	}
	return data, nil
}

func downloadImage(ctx context.Context, store oras.ReadOnlyTarget, ref string) (*oci.Layout, error) {
	root, err := store.Resolve(ctx, ref)
	if err != nil {
		return nil, err
	}
	if root.MediaType != v1.MediaTypeImageIndex || (strings.HasPrefix(ref, "sha256:") && root.Digest.String() != ref) {
		return nil, fmt.Errorf("%s is not an OCI index", ref)
	}
	index, err := fetch(ctx, store, root, 1<<20)
	if err != nil {
		return nil, err
	}
	l := oci.New()
	l.IndexDigest = root.Digest
	if err := json.Unmarshal(index, &l.Index); err != nil {
		return nil, err
	}
	if l.Index.SchemaVersion != 2 || l.Index.MediaType != root.MediaType || len(l.Index.Manifests) != 4 || l.Index.Annotations[v1.AnnotationSource] != oci.Source {
		return nil, errors.New("expected two images and their two attestations from the reviewed source")
	}
	for _, d := range l.Index.Manifests {
		if d.MediaType != v1.MediaTypeImageManifest {
			return nil, errors.New("unexpected manifest type")
		}
		raw, err := fetch(ctx, store, d, 1<<20)
		if err != nil {
			return nil, err
		}
		l.Blobs[d.Digest] = raw
		var m v1.Manifest
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		if len(m.Layers) == 0 || len(m.Layers) > 4 {
			return nil, fmt.Errorf("unexpected layer count %d", len(m.Layers))
		}
		for _, blob := range append([]v1.Descriptor{m.Config}, m.Layers...) {
			data, err := fetch(ctx, store, blob, 128<<20)
			if err != nil {
				return nil, err
			}
			l.Blobs[blob.Digest] = data
		}
	}
	canonical, err := json.Marshal(l.Index)
	if err != nil || !bytes.Equal(canonical, index) {
		return nil, errors.New("unexpected OCI index encoding")
	}
	return l, nil
}

func descriptor(l *oci.Layout) v1.Descriptor {
	index, _ := json.Marshal(l.Index)
	return content.NewDescriptorFromBytes(v1.MediaTypeImageIndex, index)
}

func proofTag(d digest.Digest) string { return "sha256-" + d.Encoded() + ".evidence" }

func uploadFiles(ctx context.Context, store oras.Target, subject v1.Descriptor, tag string, files Files) (digest.Digest, error) {
	empty := v1.DescriptorEmptyJSON
	if err := push(ctx, store, empty, []byte("{}")); err != nil {
		return "", err
	}
	manifest := v1.Manifest{Versioned: specs.Versioned{SchemaVersion: 2}, MediaType: v1.MediaTypeImageManifest,
		ArtifactType: evidenceType, Subject: &subject, Config: empty, Annotations: map[string]string{v1.AnnotationSource: oci.Source}}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		data := files[name]
		d := content.NewDescriptorFromBytes("application/octet-stream", data)
		if err := push(ctx, store, d, data); err != nil {
			return "", err
		}
		d.Annotations = map[string]string{v1.AnnotationTitle: name}
		manifest.Layers = append(manifest.Layers, d)
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return "", err
	}
	d := content.NewDescriptorFromBytes(v1.MediaTypeImageManifest, raw)
	if err := push(ctx, store, d, raw); err != nil {
		return "", err
	}
	return d.Digest, setTag(ctx, store, tag, d, "")
}

func downloadFiles(ctx context.Context, store oras.ReadOnlyTarget, subject v1.Descriptor, tag string) (Files, error) {
	d, err := store.Resolve(ctx, tag)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(tag, "sha256:") && d.Digest.String() != tag {
		return nil, errors.New("evidence digest changed")
	}
	raw, err := fetch(ctx, store, d, 1<<20)
	if err != nil {
		return nil, err
	}
	var m v1.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if d.MediaType != v1.MediaTypeImageManifest || m.SchemaVersion != 2 || m.MediaType != d.MediaType || m.ArtifactType != evidenceType ||
		m.Subject == nil || m.Subject.Digest != subject.Digest || m.Subject.Size != subject.Size || m.Subject.MediaType != subject.MediaType ||
		m.Config.Digest != v1.DescriptorEmptyJSON.Digest || m.Annotations[v1.AnnotationSource] != oci.Source || len(m.Layers) > 16 {
		return nil, fmt.Errorf("invalid evidence for %s", subject.Digest)
	}
	if _, err := fetch(ctx, store, m.Config, 2); err != nil {
		return nil, err
	}
	files := Files{}
	for _, blob := range m.Layers {
		name := blob.Annotations[v1.AnnotationTitle]
		if name == "" || strings.ContainsAny(name, "/\\") || name == "." || name == ".." || files[name] != nil || blob.MediaType != "application/octet-stream" {
			return nil, fmt.Errorf("invalid evidence name %q", name)
		}
		files[name], err = fetch(ctx, store, blob, 32<<20)
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}
