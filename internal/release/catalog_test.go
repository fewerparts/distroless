package release

import (
	"crypto/ed25519"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/family"
	"github.com/fewerparts/distroless/internal/recipe"
	"github.com/fewerparts/distroless/internal/scan"
	"github.com/fewerparts/distroless/internal/verify"
)

func TestScheduledWorkflowBoundary(t *testing.T) {
	for k, value := range map[string]string{
		"GITHUB_ACTIONS": "true", "GITHUB_EVENT_NAME": "schedule", "GITHUB_REPOSITORY": project,
		"GITHUB_REF": "refs/heads/main", "GITHUB_WORKFLOW_REF": catalogWorkflow, "GITHUB_TOKEN": "test",
		"GITHUB_ACTOR": "test", "GITHUB_SHA": strings.Repeat("a", 64),
	} {
		t.Setenv(k, value)
	}
	check(t, trusted())
	t.Setenv("CATALOG_CALL", "false")
	if err := Run(t.Context(), "stage"); err == nil || !strings.Contains(err.Error(), "caller") {
		t.Fatal("accepted weekly caller without catalog inputs", err)
	}
	t.Setenv("GITHUB_WORKFLOW_REF", strings.TrimPrefix(identity, "https://github.com/"))
	if trusted() == nil {
		t.Fatal("accepted scheduled legacy rehearsal")
	}
	t.Setenv("GITHUB_EVENT_NAME", "workflow_dispatch")
	t.Setenv("CATALOG_CALL", "true")
	if err := Run(t.Context(), "stage"); err == nil || !strings.Contains(err.Error(), "caller") {
		t.Fatal("accepted catalog inputs in a legacy rehearsal", err)
	}
}

func TestCatalogPolicy(t *testing.T) {
	t.Chdir(t.TempDir())
	check(t, os.Mkdir("policy", 0755))
	const valid = `format = 1
channel = "private"
automatic = true
support_until = "2027-12-31"
retention_days = 90
`
	for _, tc := range []struct{ from, to string }{
		{"private", "prod"}, {"private", "staging"}, {"90", "0"}, {"90", "366"}, {"2027-12-31", "2027-02-29"}, {"automatic", "typo"}, {"automatic = true", ""},
	} {
		check(t, os.WriteFile("policy/catalog.toml", []byte(strings.Replace(valid, tc.from, tc.to, 1)), 0600))
		if _, err := LoadCatalog(); err == nil {
			t.Errorf("accepted %q", tc.to)
		}
	}
	check(t, os.WriteFile("policy/catalog.toml", []byte(valid), 0600))
	c, err := LoadCatalog()
	check(t, err)
	if c.name("cc") != "distroless-weekly-cc" || c.RetentionDays != 90 {
		t.Fatalf("unexpected private policy %+v", c)
	}
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	d := digest.FromString("old").String()
	const tag = "debian13-20261231.1"
	for _, tc := range []struct {
		channel string
		auto    bool
		opts    PlanOptions
		want    string
	}{
		{"private", true, PlanOptions{Operation: "weekly", Scheduled: true}, "release"},
		{"private", false, PlanOptions{Operation: "weekly", Scheduled: true}, "check"},
		{"private", true, PlanOptions{Operation: "weekly", Scheduled: true, Image: "cc"}, ""},
		{"private", true, PlanOptions{Operation: "weekly"}, ""},
		{"private", true, PlanOptions{Operation: "urgent", Scheduled: true}, ""},
		{"private", true, PlanOptions{Operation: "urgent"}, "release"},
		{"private", true, PlanOptions{Operation: "check", Image: "../cc"}, ""},
		{"private", true, PlanOptions{Operation: "publish", Tag: tag}, ""},
		{"private", true, PlanOptions{Operation: "stage"}, ""},
		{"staging", false, PlanOptions{Operation: "stage"}, "stage"},
		{"staging", false, PlanOptions{Operation: "publish"}, ""},
		{"staging", false, PlanOptions{Operation: "recover", Image: "cc", Expected: d}, ""},
		{"private", false, PlanOptions{Operation: "launch", Image: "cc", Tag: tag, Expected: "none"}, ""},
		{"public", true, PlanOptions{Operation: "launch", Image: "cc", Tag: tag, Expected: "none"}, ""},
		{"public", false, PlanOptions{Operation: "launch", Image: "cc", Tag: tag, Expected: "none"}, "launch"},
		{"public", false, PlanOptions{Operation: "launch", Image: "cc", Tag: tag, Expected: d}, ""},
		{"private", true, PlanOptions{Operation: "rollback", Image: "cc", Tag: tag, Expected: d}, "rollback"},
		{"private", true, PlanOptions{Operation: "rollback", Image: "all", Tag: tag, Expected: d}, ""},
		{"private", true, PlanOptions{Operation: "rollback", Image: "cc", Tag: tag, Expected: "none"}, ""},
		{"private", true, PlanOptions{Operation: "recover", Image: "cc", Expected: d}, "recover"},
		{"private", true, PlanOptions{Operation: "recover", Image: "cc", Expected: "bad"}, ""},
	} {
		c.Channel, c.Automatic = tc.channel, tc.auto
		mode, err := tc.opts.validate(c, now)
		if (err == nil) != (tc.want != "") || err == nil && mode != tc.want {
			t.Errorf("%+v %+v: mode %q %v", c, tc.opts, mode, err)
		}
	}
	after := time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC)
	if c.validateMode("release", true, after) == nil || c.validateMode("rollback", false, after) != nil {
		t.Fatal("unexpected behavior after end of support")
	}
}

func TestWeeklySelection(t *testing.T) {
	now := time.Date(2026, 12, 31, 20, 0, 0, 0, time.FixedZone("PST", -8*3600))
	prev := &statement{Image: "cc", Tag: "debian13-20270101.9", Index: digest.FromString("index"), Inputs: digest.FromString("old")}
	newID := digest.FromString("new")
	current := prev.Index.String()
	const old = "debian13-20261210.1"
	const first = "debian13-20270101.1"
	const next = "debian13-20270101.10"
	tags := []string{prev.Tag, old}
	held := []string{next, prev.Tag, old}
	for _, tc := range []struct {
		mode, expected, tag string
		prior               *statement
		labels              []string
		inputs              digest.Digest
		want                string
	}{
		{"release", "", "", nil, nil, newID, first},
		{"release", "", "", prev, tags, prev.Inputs, ""},
		{"release", "", "", prev, tags, newID, next},
		{"release", "", "", prev, held, newID, "reject"},
		{"release", "", "", nil, tags, newID, "reject"},
		{"release", "", "", nil, []string{"debian13-20270102.1"}, newID, "reject"},
		{"release", "", "", prev, []string{"debian13-20270101.99999999"}, newID, "reject"},
		{"recover", current, "", prev, held, newID, "debian13-20270101.11"},
		{"recover", "none", "", prev, tags, newID, "reject"},
		{"rollback", current, old, prev, tags, "", old},
		{"rollback", "none", old, prev, tags, "", "reject"},
		{"rollback", current, next, prev, held, "", "reject"},
		{"launch", "none", prev.Tag, nil, tags, newID, prev.Tag},
		{"launch", "none", old, nil, tags, newID, "reject"},
		{"stage", "", "", prev, tags, newID, "reject"},
	} {
		task, err := planTask(tc.mode, "cc", tc.expected, tc.tag, tc.inputs, tc.prior, tc.labels, now)
		if tc.want == "reject" {
			if err == nil {
				t.Errorf("accepted %+v", tc)
			}
			continue
		}
		check(t, err)
		if task.Tag != tc.want || tc.want == "" && task != (Task{}) {
			t.Errorf("got %+v for %+v", task, tc)
		}
		if task.Tag != "" && (task.Expected != current && tc.prior != nil || task.Expected != "none" && tc.prior == nil) {
			t.Errorf("bad prior digest %+v", task)
		}
	}
}

func TestSupportedTags(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	h := history{tags: []string{"debian13-20260301.1", "debian13-20260201.1", "debian13-20260301.2", "debian13-20260101.1"}}
	h.previous = &receipt{statement: statement{Tag: h.tags[3]}}
	got, err := h.supported(90, now)
	check(t, err)
	if !slices.Equal(got, []string{h.tags[2], h.tags[0], h.tags[3]}) {
		t.Fatal(got)
	}
	h.tags = append(h.tags, "debian13-20261003.1", "debian13-20270101.1", "debian13-20261231.2")
	got, err = h.supported(90, now)
	check(t, err)
	if !slices.Equal(got, []string{h.tags[5], h.tags[6], h.tags[4], h.tags[3]}) {
		t.Fatal(got)
	}
}

func TestHistoricalRescan(t *testing.T) {
	now := time.Now().UTC()
	v := checks{image: "base", policy: scan.Policy{MaxAgeHours: 48}}
	s := statement{Image: "base", Tag: "debian13-20261231.1", Index: digest.FromString("index")}
	pkgs := []scan.Package{{Name: "example", Version: "1"}}
	result := scan.Result{Database: scan.Database{UpdatedAt: now}, Packages: pkgs, Findings: []scan.Finding{{VulnerabilityID: "CVE-example", PkgName: "example", InstalledVersion: "1", Severity: "HIGH"}}}
	a := audit{out: io.Discard, high: map[string][]string{}}
	for _, arch := range architectures {
		check(t, a.record(v, s, digest.FromString(arch), arch, pkgs, result, now))
	}
	if a.blocked || strings.Count(a.findings(), "base:") != 1 || !strings.Contains(a.findings(), "no fix reported") {
		t.Fatal(a.findings())
	}
	result.Findings[0].FixedVersion = "2"
	check(t, a.record(v, s, digest.FromString("manifest"), "amd64", pkgs, result, now))
	if !a.blocked {
		t.Fatal("fixable high finding unreported")
	}
	if a.record(v, s, digest.FromString("manifest"), "arm64", nil, result, now) == nil {
		t.Fatal("accepted coverage drift")
	}
	if a.record(v, s, digest.FromString("manifest"), "arm64", pkgs, result, now.Add(49*time.Hour)) == nil {
		t.Fatal("accepted stale database")
	}
}

func TestCatalogLifecycle(t *testing.T) {
	dir := os.Getenv("REHEARSAL_FIXTURE")
	if dir == "" {
		t.Skip("make check supplies a verified candidate")
	}
	ctx := t.Context()
	c, files := fixture(t, dir)
	t.Chdir("../..")
	image := c.Summary.Image
	_, key, err := ed25519.GenerateKey(nil)
	check(t, err)
	now := time.Now().UTC()
	policy := Catalog{Channel: "private", RetentionDays: 90}
	v, err := policy.newChecks(image, localKey(key), now)
	check(t, err)
	v.fingerprint, err = family.Inputs(image)
	check(t, err)
	r, _, err := recipe.Load("images/" + image + ".toml")
	check(t, err)
	v.sources, err = debian.Sources(r, false)
	check(t, err)
	index := c.Layout.IndexDigest
	commit := strings.Repeat("b", 64)
	task, err := planTask("release", image, "", "", v.fingerprint, nil, nil, now)
	check(t, err)
	signed, err := v.seal(ctx, c, files, commit, task.Tag)
	check(t, err)
	dst := store()
	p := promotion{checks: v, dst: dst, mode: "release", tag: task.Tag, commit: commit}
	src := upload(t, c.Layout, signed)
	released, err := p.publish(ctx, src, index)
	check(t, err)
	check(t, p.move(ctx, index))
	h, err := readHistory(ctx, v, dst)
	check(t, err)
	if h.previous == nil {
		t.Fatal("missing rolling receipt")
	}
	s := h.previous.statement
	noop, err := planTask("release", image, "", "", v.fingerprint, &s, h.tags, now)
	check(t, err)
	if noop != (Task{}) {
		t.Fatal("unchanged inputs scheduled another release")
	}
	next, err := planTask("release", image, "", "", digest.FromString("changed"), &s, h.tags, now)
	check(t, err)
	p.tag, p.previous = next.Tag, index
	updated, err := v.seal(ctx, c, files, commit, next.Tag)
	check(t, err)
	for _, failure := range []string{"arm64", "sources", "destination", "fingerprint", "bad-url"} {
		t.Run(failure, func(t *testing.T) {
			f := maps.Clone(updated)
			var record statement
			check(t, json.Unmarshal(f["release.json"], &record))
			switch failure {
			case "arm64":
				var report verify.Report
				check(t, json.Unmarshal(f["arm64.verification.json"], &report))
				report.Platforms[1].Checks["runtime"] = "fail"
				f["arm64.verification.json"] = encode(t, report)
			case "sources":
				record.Sources = record.Sources[1:]
			case "destination":
				record.Destination = registryPrefix + image
			case "fingerprint":
				record.Inputs = digest.FromString("wrong")
			case "bad-url":
				record.Sources[0].Files[0].URL = "https://example.org/other.dsc"
			}
			f["release.json"] = encode(t, record)
			resign(t, v, f)
			if _, err := p.publish(ctx, upload(t, c.Layout, f), index); err == nil {
				t.Fatal("invalid release passed")
			}
			check(t, requireTag(ctx, dst, rolling, index))
			if d, err := resolve(ctx, dst, next.Tag); err != nil || d != "" {
				t.Fatal("new tag created", d, err)
			}
			check(t, requireTag(ctx, dst, task.Tag, index))
		})
	}
	production := v
	production.destination = registryPrefix + image
	if _, err := production.read(ctx, dst, rolling, "", "", false); err == nil {
		t.Fatal("accepted a private release as public")
	}
	public := store()
	first := promotion{checks: production, dst: public, mode: "stage", tag: task.Tag, commit: commit}
	signed, err = production.seal(ctx, c, files, commit, task.Tag)
	check(t, err)
	_, err = first.publish(ctx, upload(t, c.Layout, signed), index)
	check(t, err)
	if first.move(ctx, index) == nil {
		t.Fatal("staging moved rolling tag")
	}
	first.mode = "launch"
	launched, err := first.publish(ctx, nil, "")
	check(t, err)
	check(t, first.move(ctx, index))
	dest := t.TempDir()
	check(t, exportEvidence(launched, dest))
	for _, name := range []string{"release.json", "index.json", "amd64.json", "arm64.json", "amd64.inventory.jsonl.gz", "arm64.cdx.json"} {
		if _, err := os.Stat(filepath.Join(dest, name)); err != nil {
			t.Fatal(err)
		}
	}
	var notes strings.Builder
	check(t, releaseNotes(&notes, launched, &released, "rollback"))
	for _, snippet := range []string{"Rollback", string(index), commit, "linux/amd64", "linux/arm64", "catalog verify"} {
		if !strings.Contains(notes.String(), snippet) {
			t.Fatal("missing release note", snippet)
		}
	}
}
