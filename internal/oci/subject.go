package oci

import (
	"encoding/json"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"
)

func (l *Layout) Single(img Image) *Layout {
	single := New()
	single.Index.Manifests = []v1.Descriptor{img.Descriptor}
	for _, d := range append([]v1.Descriptor{img.Descriptor, img.Manifest.Config}, img.Manifest.Layers...) {
		single.Blobs[d.Digest] = l.Blobs[d.Digest]
	}
	return single
}

func (l *Layout) DockerArchive(img Image, tag string) ([]byte, error) {
	single := l.Single(img)
	single.Index.Manifests[0].Annotations = map[string]string{
		v1.AnnotationRefName: tag, "io.containerd.image.name": "docker.io/library/" + tag,
	}
	files, err := single.Files()
	if err != nil {
		return nil, err
	}
	var layers []string
	for _, d := range img.Manifest.Layers {
		layers = append(layers, "blobs/sha256/"+d.Digest.Encoded())
	}
	// Docker's classic image store needs the legacy manifest alongside the OCI index.
	files["manifest.json"], err = json.Marshal([]struct {
		Config   string
		RepoTags []string
		Layers   []string
	}{{"blobs/sha256/" + img.Manifest.Config.Digest.Encoded(), []string{tag}, layers}})
	if err != nil {
		return nil, err
	}
	return TarFiles(files)
}
