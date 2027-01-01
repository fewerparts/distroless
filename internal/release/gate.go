package release

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"time"

	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/inventory"
	"github.com/fewerparts/distroless/internal/oci"
	"github.com/fewerparts/distroless/internal/scan"
	"github.com/fewerparts/distroless/internal/verify"
)

var architectures = []string{"amd64", "arm64"}

type Files map[string][]byte

func inventoryExpectation(arch string, data []byte) (oci.Expected, error) {
	var expected oci.Expected
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return expected, fmt.Errorf("%s inventory: %w", arch, err)
	}
	defer z.Close()
	limited := &io.LimitedReader{R: z, N: 128 << 20}
	d := json.NewDecoder(limited)
	d.DisallowUnknownFields()
	var h inventory.Header
	if err := d.Decode(&h); err != nil {
		return expected, err
	}
	if h.Format != 1 || h.Platform != "linux/"+arch || len(h.RecipeSHA256) != 64 || len(h.LockSHA256) != 64 {
		return expected, fmt.Errorf("%s inventory header for %s", arch, h.Platform)
	}
	expected = oci.Expected{Architecture: arch, LockSHA256: h.LockSHA256, RecipeSHA256: h.RecipeSHA256}
	for {
		var r inventory.Record
		if err := d.Decode(&r); err == io.EOF {
			break
		} else if err != nil {
			return expected, err
		}
		if r.Platform != h.Platform || r.Layer < 0 || r.Layer >= 4 || r.Layer > len(expected.Entries) || r.Layer < len(expected.Entries)-1 || r.Origin.Rule == "" {
			return expected, fmt.Errorf("invalid inventory origin or layer for %s", r.Path)
		}
		if r.Layer == len(expected.Entries) {
			expected.Entries = append(expected.Entries, nil)
		}
		expected.Entries[r.Layer] = append(expected.Entries[r.Layer], r.Entry)
	}
	if limited.N <= 0 || len(expected.Entries) == 0 {
		return expected, errors.New("oversized or empty inventory")
	}
	return expected, nil
}

func replay(raw []byte, files Files) (*candidate.Candidate, error) {
	var expected []oci.Expected
	for _, arch := range architectures {
		e, err := inventoryExpectation(arch, files[arch+".inventory.jsonl.gz"])
		if err != nil {
			return nil, err
		}
		expected = append(expected, e)
	}
	c, err := candidate.VerifyArchive(raw, expected)
	if err != nil {
		return nil, err
	}
	for _, img := range c.Images {
		if err := img.Inventory.Compare(files[img.Config.Architecture+".inventory.jsonl.gz"]); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func gate(c *candidate.Candidate, files Files, policy scan.Policy, budgets map[string]verify.Budget, now time.Time, fresh bool) error {
	if len(c.Summary.Platforms) != 2 || len(c.Images) != 2 || len(files) != 8 {
		return errors.New("expected both platforms with inventory, report, Trivy and SBOM")
	}
	for i, arch := range architectures {
		p := c.Summary.Platforms[i]
		if p.Platform != "linux/"+arch {
			return fmt.Errorf("missing linux/%s", arch)
		}
		if err := c.Images[i].Inventory.Compare(files[arch+".inventory.jsonl.gz"]); err != nil {
			return fmt.Errorf("%s inventory disagrees with candidate: %w", arch, err)
		}
		var r verify.Report
		if err := json.Unmarshal(files[arch+".verification.json"], &r); err != nil {
			return fmt.Errorf("%s report: %w", arch, err)
		}
		if r.Format != 1 || r.Status != "pass" || r.Error != "" || r.Command != "verify" || r.Image != c.Summary.Image || r.Index != c.Summary.Index ||
			len(r.Platforms) != 2 || len(r.Rebuilds) != 2 {
			return fmt.Errorf("%s: expected two clean builds and passing verification for %s %s", arch, c.Summary.Image, c.Summary.Index)
		}
		for j, subject := range c.Summary.Platforms {
			checked := r.Platforms[j]
			if !reflect.DeepEqual(checked.Subject, subject) {
				return fmt.Errorf("%s report subject mismatch for %s, expected %s", arch, subject.Platform, subject.Manifest)
			}
			for _, name := range []string{"archive", "inputs", "inventory", "size", "scanner_coverage", "vulnerabilities", "reproducibility"} {
				if checked.Checks[name] != "pass" {
					return fmt.Errorf("%s %s %s: expected pass, got %q", arch, subject.Platform, name, checked.Checks[name])
				}
			}
			for n, b := range r.Rebuilds {
				if len(b.Platforms) != 2 || b.Image != c.Summary.Image || b.Format != 1 || b.Index == "" || b.Platforms[j].Provenance == "" {
					return fmt.Errorf("missing clean build %d evidence", n+1)
				}
				other := b.Platforms[j]
				other.Provenance = subject.Provenance
				if !reflect.DeepEqual(other, subject) {
					return fmt.Errorf("%s clean build %d changed %s", arch, n+1, subject.Manifest)
				}
			}
		}
		native := r.Platforms[i]
		if native.Runtime == nil || native.Checks["runtime"] != "pass" || native.Runtime.Fixture.Validate() != nil || native.Runtime.TrustedRoots < 1 {
			return fmt.Errorf("%s has no successful native test", p.Platform)
		}
		if err := native.Runtime.ValidateFor(c.Summary.Image, arch); err != nil {
			return err
		}
		if err := budgets[arch].Check(p.Stats); err != nil {
			return fmt.Errorf("%s: %w", arch, err)
		}
		raw, err := scan.Parse(c.Images[i], native.Scan.Database, files[arch+".trivy.json"], files[arch+".cdx.json"])
		if err != nil {
			return fmt.Errorf("%s scan: %w", arch, err)
		}
		raw.Exceptions, err = policy.Evaluate(c.Summary.Image, raw, now, fresh)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(raw, native.Scan) {
			return fmt.Errorf("%s scanner evidence differs from report", arch)
		}
		if err := coverage(c.Images[i], raw); err != nil {
			return err
		}
	}
	return nil
}

func coverage(img oci.Image, r scan.Result) error {
	names := make(map[string]inventory.Package)
	for _, record := range img.Inventory.Records {
		if p := record.Origin.Package; p != nil {
			if prev, ok := names[p.Name]; ok && prev != *p {
				return fmt.Errorf("conflicting origins for %s", p.Name)
			}
			names[p.Name] = *p
		}
	}
	if len(names) != len(r.Packages) {
		return fmt.Errorf("inventory has %d packages, scan has %d", len(names), len(r.Packages))
	}
	for _, p := range names {
		if !slices.ContainsFunc(r.Packages, func(found scan.Package) bool {
			return found.Name == p.Name && found.Version == p.Version && found.Arch == p.Architecture
		}) {
			return fmt.Errorf("missing package in scan: %s %s %s", p.Name, p.Version, p.Architecture)
		}
	}
	return nil
}
