package scan

import (
	"fmt"
	"strings"
	"testing"

	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/oci"
)

func TestScannerSubjectsAndCoverage(t *testing.T) {
	var img oci.Image
	img.Descriptor.Digest = digest.FromString("manifest")
	img.Manifest.Config.Digest = digest.FromString("config")
	img.Config.Architecture = "arm64"
	img.Config.RootFS.DiffIDs = []digest.Digest{digest.FromString("layer")}
	raw := fmt.Sprintf(`{"Trivy":{"Version":%q},"Metadata":{"ImageID":%q,
        "ImageConfig":{"architecture":"arm64"},"DiffIDs":[%q],"OS":{"Family":"debian","Name":"13.8"}},
        "Results":[{"Type":"debian","Packages":[{"Name":"tzdata-legacy","Arch":"all",
        "Version":"2026f","Release":"0+deb13u1","SrcName":"tzdata","SrcVersion":"2026f","SrcRelease":"0+deb13u1"}]}]}`,
		trivyVersion, img.Manifest.Config.Digest, img.Config.RootFS.DiffIDs[0])
	var r Result
	if err := r.readTrivy(img, []byte(raw)); err != nil {
		t.Fatal(err)
	}
	for original, changed := range map[string]string{
		"arm64":                               "amd64",
		img.Manifest.Config.Digest.String():   digest.FromString("another config").String(),
		img.Config.RootFS.DiffIDs[0].String(): digest.FromString("other layer").String(),
		"13.8":                                "12.1",
		"all":                                 "amd64",
		"Packages":                            "omitted",
	} {
		var bad Result
		if err := bad.readTrivy(img, []byte(strings.ReplaceAll(raw, original, changed))); err == nil {
			t.Errorf("accepted Trivy %s -> %s", original, changed)
		}
	}
	target := debian.Target{Architecture: "arm64", Archives: []debian.Archive{{Package: debian.Package{
		Name: "tzdata-legacy", Version: "2026f-0+deb13u1", Architecture: "all", Source: "tzdata", SourceVersion: "2026f-0+deb13u1",
	}}}}
	if err := r.Check(target); err != nil {
		t.Fatal(err)
	}
	if len(r.Findings) != 0 {
		t.Fatal("expected scan without findings")
	}
	target.Archives = append(target.Archives, debian.Archive{Package: debian.Package{Name: "base-files", Architecture: "arm64"}})
	if err := r.Check(target); err == nil || !strings.Contains(err.Error(), "base-files") {
		t.Fatalf("clean scan missed package: %v", err)
	}
	sbom := fmt.Sprintf(`{"bomFormat":"CycloneDX","metadata":{"component":{"version":%q},
        "tools":{"components":[{"name":"syft","version":%q}]}},"components":[{"type":"library","name":"tzdata-legacy",
        "version":"2026f-0+deb13u1","purl":"pkg:deb/debian/tzdata-legacy@2026f-0%%2Bdeb13u1?arch=all&upstream=tzdata"}]}`, img.Descriptor.Digest, syftVersion)
	if err := r.checkSBOM(img, []byte(sbom)); err != nil {
		t.Fatal(err)
	}
	for original, changed := range map[string]string{
		img.Descriptor.Digest.String(): digest.FromString("other manifest").String(),
		"2026f":                        "2025a", "arch=all": "arch=amd64", "upstream=tzdata": "upstream=other",
		`"type":"library"`: `"type":"file"`, "pkg:deb": "pkg:rpm",
	} {
		if err := r.checkSBOM(img, []byte(strings.ReplaceAll(sbom, original, changed))); err == nil {
			t.Errorf("accepted SBOM %s -> %s", original, changed)
		}
	}
	if got := version(2, "3.4", "1"); got != "2:3.4-1" {
		t.Fatal(got)
	}
}
