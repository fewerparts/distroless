package comparison

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/oci"
	"github.com/fewerparts/distroless/internal/probe"
	"github.com/fewerparts/distroless/internal/scan"
	"github.com/fewerparts/distroless/internal/verify"
)

type Match struct {
	Manifest     string   `json:"candidate_manifest"`
	Workdir      string   `json:"candidate_working_dir"`
	Delta        oci.Size `json:"candidate_minus_reference"`
	SamePackages bool     `json:"same_packages"`
}

type Report struct {
	Match    *Match        `json:"comparison,omitempty"`
	Format   int           `json:"format"`
	Image    string        `json:"image"`
	Index    string        `json:"index"`
	Platform string        `json:"platform"`
	Manifest string        `json:"manifest"`
	Config   digest.Digest `json:"config"`
	Layers   int           `json:"layers"`
	Size     oci.Size      `json:"size"`
	Runtime  probe.Run     `json:"runtime"`
	Scan     scan.Result   `json:"scan"`
	Status   string        `json:"status"`
	Error    string        `json:"error,omitempty"`
}

func Run(ctx context.Context, against string, log io.Writer) error {
	arch := runtime.GOARCH
	dir := filepath.Join("out", "comparison", arch)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	r := Report{Format: 1, Image: repository, Index: index, Platform: "linux/" + arch, Manifest: manifests[arch]}
	err := r.test(ctx, dir, log)
	if err == nil {
		err = r.compare(against)
	}
	r.Status = "pass"
	if err != nil {
		r.Status = "fail"
		r.Error = err.Error()
	}
	raw, saveErr := json.Marshal(r)
	if saveErr == nil {
		saveErr = candidate.Write(dir, "reference.json", append(raw, '\n'))
	}
	if saveErr != nil {
		return errors.Join(err, saveErr)
	}
	fmt.Fprintf(log, "Reference %s %s %s (%d compressed, %d uncompressed bytes, %d packages, %d findings)\n",
		r.Platform, r.Manifest, r.Status, r.Size.Compressed, r.Size.Uncompressed, len(r.Scan.Packages), len(r.Scan.Findings))
	if m := r.Match; m != nil {
		fmt.Fprintf(log, "Candidate %s (%+d compressed, %+d uncompressed bytes, same packages %t, working directory %s vs %s)\n",
			m.Manifest, m.Delta.Compressed, m.Delta.Uncompressed, m.SamePackages, m.Workdir, r.Runtime.WorkingDir)
	}
	fmt.Fprintf(log, "Report %s/reference.json\n", dir)
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		fmt.Fprintf(log, "REFERENCE %s\n", raw)
	}
	return err
}

func (r *Report) test(ctx context.Context, dir string, log io.Writer) error {
	raw, err := pull(ctx, log)
	if err != nil {
		return err
	}
	layout, img, size, err := oci.ReadReference(raw, runtime.GOARCH, r.Manifest)
	if err != nil {
		return err
	}
	r.Size, r.Layers, r.Config = size, len(img.Manifest.Layers), img.Manifest.Config.Digest
	run, runtimeErr := probe.TestImage(ctx, layout, img, "static")
	r.Runtime = run
	scanners, err := scan.Open(ctx, true, log)
	if err != nil {
		return errors.Join(runtimeErr, err)
	}
	defer scanners.Close()
	r.Scan, err = scanners.Scan(ctx, layout, img, dir)
	return errors.Join(runtimeErr, err)
}

func (r *Report) compare(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("run make verify before comparing: %w", err)
	}
	var report verify.Report
	if err := json.Unmarshal(raw, &report); err != nil {
		return err
	}
	if report.Format != 1 || report.Status != "pass" || report.Command != "verify" || report.Image != "static" {
		return fmt.Errorf("expected successful static verification v1 in %s", path)
	}
	for _, p := range report.Platforms {
		if p.Platform != r.Platform {
			continue
		}
		if p.Runtime == nil || p.Checks["runtime"] != "pass" || p.Checks["scanner_coverage"] != "pass" || p.Manifest == "" {
			return fmt.Errorf("incomplete native results for %s in %s", r.Platform, path)
		}
		if p.Runtime.Fixture != r.Runtime.Fixture || p.Runtime.Fixture == "" {
			return fmt.Errorf("expected fixture %s, got %s", p.Runtime.Fixture, r.Runtime.Fixture)
		}
		a, b := p.Scan, r.Scan
		if a.Trivy != b.Trivy || a.Syft != b.Syft || a.Database.Version != b.Database.Version || !a.Database.UpdatedAt.Equal(b.Database.UpdatedAt) {
			return fmt.Errorf("expected Trivy %s Syft %s DB %d %s, got %s %s DB %d %s", a.Trivy, a.Syft, a.Database.Version, a.Database.UpdatedAt, b.Trivy, b.Syft, b.Database.Version, b.Database.UpdatedAt)
		}
		r.Match = &Match{Manifest: p.Manifest, Workdir: p.Runtime.WorkingDir, SamePackages: slices.Equal(a.Packages, b.Packages),
			Delta: oci.Size{Compressed: p.Stats.Compressed - r.Size.Compressed, Uncompressed: p.Stats.Uncompressed - r.Size.Uncompressed}}
		return nil
	}
	return fmt.Errorf("no %s verification in %s", r.Platform, path)
}
