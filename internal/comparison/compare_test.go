package comparison

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/probe"
	"github.com/fewerparts/distroless/internal/scan"
	"github.com/fewerparts/distroless/internal/verify"
)

func TestComparisonRequiresSameFixtureAndScannerData(t *testing.T) {
	ref := Report{Platform: "linux/arm64", Runtime: probe.Run{Fixture: digest.FromString("fixture")},
		Scan: scan.Result{Trivy: "v1", Syft: "v2", Database: scan.Database{Version: 2, UpdatedAt: time.Unix(1000, 0)}}}
	p := verify.Platform{Subject: verify.Subject{Platform: ref.Platform, Manifest: "subject"}, Runtime: &probe.Run{Fixture: ref.Runtime.Fixture},
		Checks: map[string]string{"runtime": "pass", "scanner_coverage": "pass"}, Scan: ref.Scan}
	file := filepath.Join(t.TempDir(), "verification.json")
	test := func(p verify.Platform) error {
		report := verify.Report{Format: 1, Image: "static", Command: "verify", Status: "pass", Platforms: []verify.Platform{p}}
		data, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return ref.compare(file)
	}
	if err := test(p); err != nil {
		t.Fatal(err)
	}
	if ref.Match.Manifest != "subject" {
		t.Fatalf("expected subject, got %+v", ref.Match)
	}
	for name, mutate := range map[string]func(*verify.Platform){
		"platform":       func(p *verify.Platform) { p.Platform = "linux/amd64" },
		"fixture":        func(p *verify.Platform) { p.Runtime = &probe.Run{Fixture: digest.FromString("other")} },
		"DB timestamp":   func(p *verify.Platform) { p.Scan.Database.UpdatedAt = p.Scan.Database.UpdatedAt.Add(time.Hour) },
		"Trivy":          func(p *verify.Platform) { p.Scan.Trivy = "changed" },
		"Syft":           func(p *verify.Platform) { p.Scan.Syft = "changed" },
		"missing checks": func(p *verify.Platform) { p.Checks = nil },
	} {
		changed := p
		mutate(&changed)
		if err := test(changed); err == nil {
			t.Errorf("accepted changed %s", name)
		}
	}
}
