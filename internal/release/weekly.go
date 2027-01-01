package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/family"
	"github.com/fewerparts/distroless/internal/recipe"
	"github.com/fewerparts/distroless/internal/scan"
)

type PlanOptions struct {
	Operation, Image, Tag, Expected string
	Scheduled                       bool
}

func (o PlanOptions) validate(c Catalog, now time.Time) (string, error) {
	if o.Scheduled && o.Operation != "weekly" || !o.Scheduled && o.Operation == "weekly" {
		return "", errors.New("weekly mode is reserved for the scheduler")
	}
	if o.Image != "" && o.Image != "all" && !slices.Contains(recipe.Images, o.Image) {
		return "", errors.New("unknown image")
	}
	if o.Scheduled && o.Image != "" && o.Image != "all" {
		return "", errors.New("weekly checks must include the entire catalog")
	}
	reuse := o.Operation == "rollback" || o.Operation == "launch"
	if reuse != (o.Tag != "") || !reuse && o.Operation != "recover" && o.Expected != "" {
		return "", errors.New("supply a dated tag only for launch or rollback and an expected digest only for launch, rollback or recovery")
	}
	if reuse {
		if _, err := dateOrder(o.Tag); err != nil {
			return "", err
		}
	}
	if o.Operation == "check" || o.Operation == "weekly" && !c.Automatic {
		if now.UTC().Format(time.DateOnly) > c.SupportUntil {
			return "", fmt.Errorf("support ended %s", c.SupportUntil)
		}
		return "check", nil
	}
	mode := o.Operation
	switch mode {
	case "weekly", "publish", "urgent":
		mode = "release"
	case "launch", "rollback", "recover":
		if !slices.Contains(recipe.Images, o.Image) || o.Expected == "" {
			return "", errors.New("select one image and its current digest or none")
		}
		if o.Expected != "none" {
			if _, err := parseDigest(o.Expected); err != nil {
				return "", err
			}
		}
		if mode == "rollback" && o.Expected == "none" || mode == "launch" && o.Expected != "none" {
			return "", errors.New("rollback requires an existing digest and launch requires none")
		}
	case "stage":
	default:
		return "", fmt.Errorf("unknown operation %q", mode)
	}
	return mode, c.validateMode(mode, o.Scheduled, now)
}

type history struct {
	store    repository
	tags     []string
	previous *receipt
}

func readHistory(ctx context.Context, v checks, repo repository) (history, error) {
	h := history{store: repo}
	err := repo.Tags(ctx, "", func(tags []string) error {
		for _, tag := range tags {
			if strings.HasPrefix(tag, rolling+"-") {
				if _, err := dateOrder(tag); err != nil {
					return err
				}
				h.tags = append(h.tags, tag)
			}
		}
		return nil
	})
	if err != nil {
		return h, err
	}
	d, err := resolve(ctx, repo, rolling)
	if err != nil || d == "" {
		return h, err
	}
	prev, err := v.read(ctx, repo, d.String(), "", "", false)
	if err != nil {
		return h, err
	}
	if !slices.Contains(h.tags, prev.statement.Tag) {
		return h, errors.New("missing dated release for rolling digest")
	}
	if err := requireTag(ctx, repo, prev.statement.Tag, d); err != nil {
		return h, err
	}
	h.previous = &prev
	return h, nil
}

func (h history) supported(retention int, now time.Time) ([]string, error) {
	cutoff := now.UTC().AddDate(0, 0, -retention).Format("20060102")
	tags := slices.Clone(h.tags)
	if _, _, err := nextTag(tags, now); err != nil {
		return nil, err
	}
	slices.SortFunc(tags, func(a, b string) int {
		n, _ := dateOrder(a)
		m, _ := dateOrder(b)
		if n > m {
			return -1
		}
		if n < m {
			return 1
		}
		return 0
	})
	var supported []string
	for i, t := range tags {
		if i < 2 || h.previous != nil && t == h.previous.statement.Tag || dated.FindStringSubmatch(t)[1] >= cutoff {
			supported = append(supported, t)
		}
	}
	return supported, nil
}

type audit struct {
	tools   *scan.Tools
	out     io.Writer
	high    map[string][]string
	blocked bool
}

func (a *audit) check(ctx context.Context, v checks, h history, retention int, now time.Time) error {
	tags, err := h.supported(retention, now)
	if err != nil {
		return err
	}
	for _, tag := range tags {
		var r receipt
		if h.previous != nil && tag == h.previous.statement.Tag {
			r = *h.previous
		} else {
			r, err = v.read(ctx, h.store, tag, tag, "", false)
			if err != nil {
				return fmt.Errorf("%s: %w", tag, err)
			}
		}
		for i, img := range r.Images {
			dir, err := os.MkdirTemp("", "rescan-*")
			if err != nil {
				return err
			}
			result, err := a.tools.Scan(ctx, r.Layout, img, dir)
			os.RemoveAll(dir)
			if err != nil {
				return err
			}
			original, err := r.packages(i)
			if err != nil {
				return err
			}
			if err := a.record(v, r.statement, img.Descriptor.Digest, img.Config.Architecture, original, result, now); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *audit) record(v checks, s statement, manifest digest.Digest, arch string, original []scan.Package, result scan.Result, now time.Time) error {
	if !slices.Equal(result.Packages, original) {
		return fmt.Errorf("rescan %s %s differs from signed package coverage", s.Tag, arch)
	}
	var err error
	result.Exceptions, err = v.policy.Evaluate(v.image, result, now, true)
	if err != nil {
		if !errors.Is(err, scan.ErrBlocked) {
			return err
		}
		a.blocked = true
	}
	data, marshalErr := json.Marshal(result)
	if marshalErr != nil {
		return marshalErr
	}
	fmt.Printf("RESCAN %s %s %s %s linux/%s %s %s\n", now.UTC().Format(time.RFC3339), s.Image, s.Tag, s.Index, arch, manifest, data)
	fmt.Fprintf(a.out, "| %s | %s | %s | %s | %d | %d |\n", s.Image, s.Tag, arch, manifest.Encoded()[:12], len(result.Packages), len(result.Findings))
	for _, finding := range result.Findings {
		if finding.Severity != "HIGH" && finding.Severity != "CRITICAL" {
			continue
		}
		fix := finding.FixedVersion
		if fix == "" {
			fix = "no fix reported"
		}
		key := fmt.Sprintf("%s %s in %s %s (%s)", finding.Severity, finding.VulnerabilityID, finding.PkgName, finding.InstalledVersion, fix)
		location := s.Image + ":" + s.Tag
		if !slices.Contains(a.high[key], location) {
			a.high[key] = append(a.high[key], location)
		}
	}
	return nil
}

func (a *audit) findings() string {
	var keys []string
	for k := range a.high {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "* %s — %s\n", k, strings.Join(a.high[k], ", "))
	}
	return b.String()
}

func Plan(ctx context.Context, opts PlanOptions, summary io.Writer) ([]Task, string, bool, error) {
	if err := TrustedCatalog(ctx); err != nil {
		return nil, "", false, err
	}
	c, err := LoadCatalog()
	if err != nil {
		return nil, "", false, err
	}
	now := time.Now().UTC()
	mode, err := opts.validate(c, now)
	if err != nil {
		return nil, "", false, err
	}
	dir, err := os.MkdirTemp("", "catalog-*")
	if err != nil {
		return nil, "", false, err
	}
	defer os.RemoveAll(dir)
	signer, err := install(ctx, dir)
	if err != nil {
		return nil, "", false, err
	}
	a := audit{out: summary, high: map[string][]string{}}
	if mode != "rollback" {
		a.tools, err = scan.Open(ctx, false, os.Stdout)
		if err != nil {
			return nil, "", false, err
		}
		defer a.tools.Close()
		fmt.Fprintf(summary, "## %s release scans\n\nTrivy database %s. Support through %s.\n\n| Image | Tag | Architecture | Manifest | Packages | Findings |\n| --- | --- | --- | --- | ---: | ---: |\n", now.Format(time.DateOnly), a.tools.DB.UpdatedAt.Format(time.RFC3339), c.SupportUntil)
	}
	tasks := []Task{}
	var failures []error
	for _, image := range recipe.Images {
		if opts.Image != "" && opts.Image != "all" && opts.Image != image {
			continue
		}
		task, err := c.inspect(ctx, signer, mode, image, opts, &a, now)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", image, err))
			continue
		}
		if task.Image != "" {
			tasks = append(tasks, task)
		}
	}
	if len(failures) != 0 {
		return nil, a.findings(), a.blocked, errors.Join(failures...)
	}
	fmt.Fprintln(summary, "\n## Release plan")
	for _, task := range tasks {
		fmt.Fprintf(summary, "\n* %s %s %s with expected rolling index %s\n", task.Mode, task.Image, task.Tag, task.Expected)
	}
	if len(tasks) == 0 {
		fmt.Fprintln(summary, "\nNo release requested. All existing tags stay in place.")
	}
	return tasks, a.findings(), a.blocked, nil
}

func (c Catalog) inspect(ctx context.Context, signer signatures, mode, image string, opts PlanOptions, a *audit, now time.Time) (Task, error) {
	v, err := c.newChecks(image, signer, now)
	if err != nil {
		return Task{}, err
	}
	name := c.name(image)
	public := c.Channel == "public"
	exists, err := packageExists(ctx, name, public, true)
	if err != nil {
		return Task{}, err
	}
	var prev *statement
	var h history
	if exists {
		repo, err := connect(name, !public)
		if err != nil {
			return Task{}, err
		}
		h, err = readHistory(ctx, v, repo)
		if err != nil {
			return Task{}, err
		}
		if h.previous != nil {
			prev = &h.previous.statement
		}
		if mode != "rollback" {
			if err := a.check(ctx, v, h, c.RetentionDays, now); err != nil {
				return Task{}, err
			}
			if mode == "launch" && a.blocked {
				return Task{}, errors.New("current scans block first public launch")
			}
		}
	}
	if mode == "check" {
		return Task{}, nil
	}
	if public && prev == nil && mode != "launch" {
		return Task{}, errors.New("public catalog needs a manually verified launch")
	}
	var inputs digest.Digest
	if mode != "rollback" {
		inputs, err = family.Inputs(image)
		if err != nil {
			return Task{}, err
		}
	}
	return planTask(mode, image, opts.Expected, opts.Tag, inputs, prev, h.tags, now)
}
