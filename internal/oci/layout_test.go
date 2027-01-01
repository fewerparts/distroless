package oci

import (
	"testing"

	"github.com/opencontainers/go-digest"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
)

func TestDescriptorChecks(t *testing.T) {
	data := []byte("image config")
	d := v1.Descriptor{MediaType: v1.MediaTypeImageConfig, Size: int64(len(data)), Digest: digest.FromBytes(data)}
	l := New()
	l.Blobs[d.Digest] = data
	if _, err := l.blob(d, d.MediaType); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*v1.Descriptor){
		func(d *v1.Descriptor) { d.Size++ },
		func(d *v1.Descriptor) { d.MediaType = v1.MediaTypeImageLayer },
		func(d *v1.Descriptor) { d.Data = []byte("changed") },
		func(d *v1.Descriptor) { d.URLs = []string{"https://example.org/untrusted"} },
		func(d *v1.Descriptor) { d.Digest = digest.FromString("other") },
	} {
		other := d
		change(&other)
		if _, err := l.blob(other, d.MediaType); err == nil {
			t.Fatalf("accepted altered descriptor %+v", other)
		}
	}
	l.Blobs[d.Digest][0] ^= 1
	if _, err := l.blob(d, d.MediaType); err == nil {
		t.Fatal("accepted corrupt blob")
	}
}

func TestRejectSwappedAndMissingManifests(t *testing.T) {
	l := New()
	if _, err := l.Verify([]Expected{{Architecture: "arm64"}}); err == nil {
		t.Fatal("accepted missing manifest")
	}
	d := v1.Descriptor{Platform: &v1.Platform{OS: "linux", Architecture: "amd64"}}
	if _, err := l.verifyImage(d, Expected{Architecture: "arm64"}); err == nil {
		t.Fatal("accepted swapped manifest")
	}
}
