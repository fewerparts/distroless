package scan

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/oci"
)

type Package struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	Arch          string `json:"arch"`
	Source        string `json:"source"`
	SourceVersion string `json:"source_version"`
}

type Finding struct {
	VulnerabilityID  string
	PkgName          string
	InstalledVersion string
	FixedVersion     string
	Severity         string
}

type Result struct {
	Trivy      string        `json:"trivy"`
	Syft       string        `json:"syft"`
	Database   Database      `json:"database"`
	OS         string        `json:"os"`
	Report     digest.Digest `json:"trivy_digest"`
	SBOM       digest.Digest `json:"sbom_digest"`
	Packages   []Package     `json:"packages"`
	Findings   []Finding     `json:"findings"`
	Exclusions []string      `json:"exclusions"`
	Exceptions []string      `json:"exceptions"`
}

func (s *Tools) Scan(ctx context.Context, layout *oci.Layout, img oci.Image, output string) (Result, error) {
	var result Result
	dir, err := os.MkdirTemp("", "distroless-subject-*")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(dir)
	image := filepath.Join(dir, "image")
	if err := os.MkdirAll(filepath.Join(image, "blobs", "sha256"), 0o700); err != nil {
		return result, err
	}
	// Trivy can select the first OCI manifest even with --platform set.
	files, err := layout.Single(img).Files()
	if err != nil {
		return result, err
	}
	for name, raw := range files {
		if err := os.WriteFile(filepath.Join(image, name), raw, 0o600); err != nil {
			return result, err
		}
	}
	arch := img.Config.Architecture
	trivy, err := s.run(ctx, image, "/trivy", "image", "--cache-dir=/cache", "--input", "/image", "--platform", "linux/"+arch,
		"--format", "json", "--list-all-pkgs", "--scanners", "vuln", "--pkg-types", "os", "--skip-db-update", "--skip-java-db-update",
		"--offline-scan", "--cache-backend", "memory", "--ignorefile=", "--skip-version-check", "--no-progress", "--disable-telemetry")
	if err != nil {
		return result, fmt.Errorf("Trivy: %w", err)
	}
	syft, err := s.run(ctx, image, "/syft", "scan", "oci-dir:/image", "--platform", "linux/"+arch, "--quiet", "-o", "cyclonedx-json")
	if err != nil {
		return result, fmt.Errorf("Syft: %w", err)
	}
	if err := candidate.Write(output, arch+".trivy.json", trivy); err != nil {
		return result, err
	}
	if err := candidate.Write(output, arch+".cdx.json", syft); err != nil {
		return result, err
	}
	return Parse(img, s.DB, trivy, syft)
}

func Parse(img oci.Image, db Database, trivy, syft []byte) (Result, error) {
	result := Result{Trivy: trivyVersion, Syft: syftVersion, Database: db, Report: digest.FromBytes(trivy), SBOM: digest.FromBytes(syft),
		Findings: []Finding{}, Exclusions: []string{}, Exceptions: []string{}}
	if err := result.readTrivy(img, trivy); err != nil {
		return result, err
	}
	return result, result.checkSBOM(img, syft)
}

func version(epoch int, version, release string) string {
	if epoch > 0 {
		version = fmt.Sprintf("%d:%s", epoch, version)
	}
	if release != "" {
		version += "-" + release
	}
	return version
}

func (r *Result) readTrivy(img oci.Image, data []byte) error {
	var doc struct {
		Trivy    struct{ Version string }
		Metadata struct {
			ImageID     digest.Digest
			ImageConfig struct{ Architecture string }
			DiffIDs     []digest.Digest
			OS          struct{ Family, Name string }
		}
		Results []struct {
			Type     string
			Packages []struct {
				Name, Version, Release, Arch, SrcName, SrcVersion, SrcRelease string
				Epoch, SrcEpoch                                               int
			}
			Vulnerabilities []Finding
		}
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("Trivy report: %w", err)
	}
	m := doc.Metadata
	if doc.Trivy.Version != trivyVersion || m.ImageID != img.Manifest.Config.Digest || m.ImageConfig.Architecture != img.Config.Architecture ||
		!slices.Equal(m.DiffIDs, img.Config.RootFS.DiffIDs) {
		return fmt.Errorf("Trivy %s expected %s config %s layers %v, got %s %s %s %v", trivyVersion, img.Config.Architecture, img.Manifest.Config.Digest, img.Config.RootFS.DiffIDs, doc.Trivy.Version, m.ImageConfig.Architecture, m.ImageID, m.DiffIDs)
	}
	r.OS = m.OS.Family + " " + m.OS.Name
	if m.OS.Family != "debian" || (m.OS.Name != "13" && !strings.HasPrefix(m.OS.Name, "13.")) {
		return fmt.Errorf("Trivy expected debian 13, got %q", r.OS)
	}
	seen := map[string]bool{}
	for _, res := range doc.Results {
		if res.Type != "debian" {
			return fmt.Errorf("unexpected Trivy result type %q", res.Type)
		}
		for _, p := range res.Packages {
			if seen[p.Name] || p.Name == "" || p.Version == "" || (p.Arch != "all" && p.Arch != img.Config.Architecture) {
				return fmt.Errorf("Trivy duplicate or invalid package %s %s %s for linux/%s", p.Name, p.Version, p.Arch, img.Config.Architecture)
			}
			seen[p.Name] = true
			r.Packages = append(r.Packages, Package{p.Name, version(p.Epoch, p.Version, p.Release), p.Arch, p.SrcName, version(p.SrcEpoch, p.SrcVersion, p.SrcRelease)})
		}
		r.Findings = append(r.Findings, res.Vulnerabilities...)
	}
	if len(r.Packages) == 0 {
		return errors.New("Trivy found no Debian packages")
	}
	return nil
}

func (r Result) checkSBOM(img oci.Image, data []byte) error {
	var doc struct {
		BomFormat string
		Metadata  struct {
			Component struct{ Version string }
			Tools     struct {
				Components []struct{ Name, Version string }
			}
		}
		Components []struct{ Type, Name, Version, PURL string }
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("Syft SBOM: %w", err)
	}
	tools := doc.Metadata.Tools.Components
	if doc.BomFormat != "CycloneDX" || len(tools) != 1 || tools[0].Name != "syft" || tools[0].Version != syftVersion ||
		doc.Metadata.Component.Version != img.Descriptor.Digest.String() {
		return fmt.Errorf("expected Syft %s CycloneDX SBOM for %s, got %v for %s", syftVersion, img.Descriptor.Digest, tools, doc.Metadata.Component.Version)
	}
	expected := map[string]Package{}
	for _, p := range r.Packages {
		expected[p.Name] = p
	}
	for _, c := range doc.Components {
		if c.Type == "file" || c.Type == "operating-system" {
			continue
		}
		if c.Type != "library" || !strings.HasPrefix(c.PURL, "pkg:deb/") {
			return fmt.Errorf("unexpected Syft component %s %s %q", c.Type, c.Name, c.PURL)
		}
		p, ok := expected[c.Name]
		u, err := url.Parse(c.PURL)
		if err != nil {
			return fmt.Errorf("Syft package %s: %w", c.Name, err)
		}
		name, err := url.PathUnescape(u.Opaque)
		if !ok || err != nil || c.Version != p.Version || name != "deb/debian/"+p.Name+"@"+p.Version ||
			u.Query().Get("arch") != p.Arch || cmp.Or(u.Query().Get("upstream"), c.Name) != p.Source {
			return fmt.Errorf("Syft %s: expected %+v from Trivy, got %s %s", c.Name, p, c.Version, c.PURL)
		}
		delete(expected, c.Name)
	}
	for _, p := range expected {
		return fmt.Errorf("Syft missed Debian package %s %s (%s)", p.Name, p.Version, p.Arch)
	}
	return nil
}

func (r Result) Check(target debian.Target) error {
	if len(target.Archives) == 0 {
		return errors.New("empty package lock")
	}
	got := map[string]Package{}
	for _, p := range r.Packages {
		got[p.Name] = p
	}
	for _, a := range target.Archives {
		want := Package{a.Name, a.Version, a.Architecture, a.Source, a.SourceVersion}
		if p, ok := got[a.Name]; !ok || p != want {
			return fmt.Errorf("scanner coverage for %s: expected %+v, got %+v", a.Name, want, p)
		}
		delete(got, a.Name)
	}
	for _, p := range got {
		return fmt.Errorf("unexpected Debian package %s %s in scan", p.Name, p.Version)
	}
	return nil
}
