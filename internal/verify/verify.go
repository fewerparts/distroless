package verify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"time"

	"github.com/fewerparts/distroless/internal/builder"
	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/probe"
	"github.com/fewerparts/distroless/internal/recipe"
	"github.com/fewerparts/distroless/internal/scan"
)

type Options struct {
	Command  string
	Dir      string
	Baseline string
	Offline  bool
	Platform string
}

type Report struct {
	Format    int                 `json:"format"`
	Command   string              `json:"command"`
	Image     string              `json:"image"`
	Index     string              `json:"index"`
	Status    string              `json:"status"`
	Error     string              `json:"error,omitempty"`
	Platforms []Platform          `json:"platforms"`
	Rebuilds  []candidate.Summary `json:"rebuilds,omitempty"`
}

type Subject = candidate.Platform

type Platform struct {
	Subject
	Checks  map[string]string `json:"checks"`
	Budget  Budget            `json:"budget"`
	Changes Changes           `json:"changes"`
	Scan    scan.Result       `json:"scan"`
	Runtime *probe.Run        `json:"runtime,omitempty"`
}

func (p *Platform) check(name string, err error) error {
	p.Checks[name] = "pass"
	if err != nil {
		p.Checks[name] = "fail"
		return fmt.Errorf("%s %s %s: %w", p.Platform, p.Manifest, name, err)
	}
	return nil
}

func Run(ctx context.Context, opts Options, recipe recipe.Recipe, raw []byte, log io.Writer) error {
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return err
	}
	evidence := opts.Dir
	name := "verification.json"
	if opts.Command == "scan" {
		name = "scan.json"
		evidence = filepath.Join(opts.Dir, "scan")
		if err := os.MkdirAll(evidence, 0o755); err != nil {
			return err
		}
	}
	r := Report{Format: 1, Command: opts.Command, Image: recipe.Name}
	for _, platform := range recipe.Platforms {
		if opts.Platform == "" || opts.Platform == platform {
			r.Platforms = append(r.Platforms, Platform{Subject: candidate.Platform{Platform: platform}, Checks: map[string]string{
				"inputs": "pending", "archive": "pending", "inventory": "pending", "size": "pending", "scanner_coverage": "pending", "vulnerabilities": "pending", "runtime": "pending", "reproducibility": "pending",
			}})
		}
	}
	err := r.run(ctx, opts, recipe, raw, evidence, log)
	r.Status = "pass"
	if err != nil {
		r.Status = "fail"
		r.Error = err.Error()
	}
	r.print(log, filepath.Join(evidence, name))
	data, saveErr := json.MarshalIndent(r, "", "  ")
	if saveErr == nil {
		saveErr = candidate.Write(evidence, name, append(data, '\n'))
	}
	return errors.Join(err, saveErr)
}

func (r *Report) run(ctx context.Context, opts Options, recipe recipe.Recipe, raw []byte, evidence string, log io.Writer) error {
	targets, err := debian.Inputs(recipe, opts.Platform, opts.Offline, log)
	for i := range r.Platforms {
		r.Platforms[i].check("inputs", err)
	}
	if err != nil {
		return err
	}
	in := candidate.Inputs{Recipe: raw, Targets: targets}
	c, err := candidate.InspectArchive(in, opts.Dir)
	for i := range r.Platforms {
		r.Platforms[i].check("archive", err)
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("incomplete build at %s, run make build: %w", opts.Dir, err)
		}
		return fmt.Errorf("inspect %s/oci.tar: %w", opts.Dir, err)
	}
	if err := r.checkInventories(c, opts.Dir); err != nil {
		return err
	}
	if opts.Command == "verify" {
		limits, err := Budgets(filepath.Join("policy", recipe.Name+".toml"))
		if err != nil {
			return err
		}
		for i, target := range targets {
			p := &r.Platforms[i]
			p.Budget = limits[target.Architecture]
			prev, err := loadPrevious(opts.Baseline, recipe.Name, target.Architecture, p.Budget)
			if err != nil {
				return p.check("size", err)
			}
			p.Changes = changes(prev, target, c.Images[i].Inventory)
			if err := p.check("size", p.Budget.Check(p.Stats)); err != nil {
				return err
			}
			if opts.Platform != "" && target.Architecture != runtime.GOARCH {
				return p.check("runtime", fmt.Errorf("native %s required, host is %s", opts.Platform, runtime.GOARCH))
			}
		}
	}
	policy, err := scan.LoadPolicy("policy/vulnerabilities.toml", time.Now())
	if err != nil {
		return err
	}
	scanners, err := scan.Open(ctx, opts.Offline, log)
	if err != nil {
		return err
	}
	defer scanners.Close()
	for i, img := range c.Images {
		p := &r.Platforms[i]
		p.Scan, err = scanners.Scan(ctx, c.Layout, img, evidence)
		if err == nil {
			err = p.Scan.Check(targets[i])
		}
		if err := p.check("scanner_coverage", err); err != nil {
			return err
		}
		if opts.Command == "verify" {
			p.Scan.Exceptions, err = policy.Evaluate(recipe.Name, p.Scan, time.Now(), false)
			if err := p.check("vulnerabilities", err); err != nil {
				return err
			}
		}
	}
	if opts.Command == "scan" {
		return nil
	}
	native := false
	for i, img := range c.Images {
		if img.Config.Architecture != runtime.GOARCH {
			continue
		}
		native = true
		p := &r.Platforms[i]
		run, err := probe.TestImage(ctx, c.Layout, img, r.Image)
		p.Runtime = &run
		if err := p.check("runtime", err); err != nil {
			return err
		}
	}
	if !native {
		return fmt.Errorf("no native runtime check for linux/%s", runtime.GOARCH)
	}
	if err := builder.Prepare(ctx, opts.Offline, log); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "distroless-rebuild-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	for n := 1; n <= 2; n++ {
		fmt.Fprintf(log, "Clean offline build %d of 2\n", n)
		rebuild, err := candidate.Build(ctx, in, true, filepath.Join(work, fmt.Sprint(n)), log)
		if err != nil {
			return fmt.Errorf("clean build %d: %w", n, err)
		}
		r.Rebuilds = append(r.Rebuilds, rebuild.Summary)
		if len(rebuild.Images) != len(c.Images) {
			return fmt.Errorf("build %d expected %d platforms, got %d", n, len(c.Images), len(rebuild.Images))
		}
		for i := range c.Images {
			if err := reproduces(c, rebuild, i); err != nil {
				return r.Platforms[i].check("reproducibility", fmt.Errorf("build %d: %w", n, err))
			}
		}
	}
	for i := range r.Platforms {
		r.Platforms[i].check("reproducibility", nil)
	}
	return nil
}

func (r *Report) checkInventories(c *candidate.Candidate, dir string) error {
	r.Index = c.Summary.Index
	var failures []error
	for i, subject := range c.Summary.Platforms {
		p := &r.Platforms[i]
		p.Subject = subject
		if err := p.check("inventory", c.CheckInventory(dir, i)); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func reproduces(want, got *candidate.Candidate, i int) error {
	a, b := want.Summary.Platforms[i], got.Summary.Platforms[i]
	a.Provenance, b.Provenance = "", ""
	if !reflect.DeepEqual(a, b) {
		return fmt.Errorf("runnable image or inventory changed: expected %+v, got %+v", a, b)
	}
	if !bytes.Equal(want.Images[i].Inventory.Data, got.Images[i].Inventory.Data) {
		return errors.New("inventory bytes differ from the candidate")
	}
	return nil
}
