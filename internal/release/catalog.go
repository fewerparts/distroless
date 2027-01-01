package release

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/family"
	"github.com/fewerparts/distroless/internal/recipe"
	"github.com/fewerparts/distroless/internal/scan"
	"github.com/fewerparts/distroless/internal/verify"
)

const catalogWorkflow = project + "/.github/workflows/weekly.yml@refs/heads/main"

type Catalog struct {
	Format        int    `toml:"format"`
	Channel       string `toml:"channel"`
	Automatic     bool   `toml:"automatic"`
	SupportUntil  string `toml:"support_until"`
	RetentionDays int    `toml:"retention_days"`
}

func LoadCatalog() (Catalog, error) {
	var c Catalog
	meta, err := toml.DecodeFile("policy/catalog.toml", &c)
	if err != nil {
		return c, err
	}
	if len(meta.Undecoded()) != 0 || c.Format != 1 || !slices.Contains([]string{"private", "staging", "public"}, c.Channel) ||
		!meta.IsDefined("automatic") || c.Channel == "staging" && c.Automatic || c.RetentionDays < 1 || c.RetentionDays > 365 {
		return c, errors.New("invalid release policy in policy/catalog.toml")
	}
	_, err = time.Parse(time.DateOnly, c.SupportUntil)
	return c, err
}

func (c Catalog) name(image string) string {
	if c.Channel == "private" {
		return "distroless-weekly-" + image
	}
	return image
}

func (c Catalog) validateMode(mode string, scheduled bool, now time.Time) error {
	if scheduled && mode != "release" {
		return errors.New("only a regular release may be scheduled")
	}
	if scheduled && !c.Automatic {
		return errors.New("automatic promotion disabled")
	}
	if mode != "rollback" && now.UTC().Format(time.DateOnly) > c.SupportUntil {
		return fmt.Errorf("Debian 13 support ended %s", c.SupportUntil)
	}
	switch mode {
	case "release":
		if c.Channel == "staging" {
			return errors.New("staging cannot advance a rolling tag")
		}
	case "stage":
		if c.Channel != "staging" {
			return errors.New("first publication requires a reviewed staging policy")
		}
	case "launch":
		if c.Channel != "public" || c.Automatic {
			return errors.New("first public release requires manual approval")
		}
	case "rollback", "recover":
		if c.Channel == "staging" {
			return errors.New("staging has no rolling tag")
		}
	default:
		return fmt.Errorf("unknown catalog mode %q", mode)
	}
	return nil
}

func (c Catalog) newChecks(image string, signer signatures, now time.Time) (checks, error) {
	if !slices.Contains(recipe.Images, image) {
		return checks{}, fmt.Errorf("invalid image %q", image)
	}
	v := checks{image: image, signer: signer, destination: registryPrefix + c.name(image)}
	var err error
	v.policy, err = scan.LoadPolicy("policy/vulnerabilities.toml", now)
	if err != nil {
		return v, err
	}
	v.budgets, err = verify.Budgets("policy/" + image + ".toml")
	return v, err
}

func (q *request) configureCatalog() error {
	c, err := LoadCatalog()
	if err != nil {
		return err
	}
	if err := c.validateMode(q.mode, os.Getenv("GITHUB_EVENT_NAME") == "schedule", time.Now()); err != nil {
		return err
	}
	if (q.mode == "stage" || q.mode == "launch") && q.previous != "" || q.mode == "rollback" && q.previous == "" {
		return errors.New("unexpected rolling digest for catalog operation")
	}
	if c.Channel == "public" && q.previous == "" && q.mode != "launch" {
		return errors.New("first public promotion must use launch")
	}
	q.name = c.name(q.image)
	q.public = c.Channel == "public"
	q.destination = registryPrefix + q.name
	if q.mode != "rollback" {
		q.fingerprint, err = family.Inputs(q.image)
		if err != nil {
			return err
		}
	}
	return nil
}

func (q request) candidates() string {
	if q.destination != "" {
		return "distroless-" + q.image + "-candidates"
	}
	return q.name + "-candidates"
}

func catalogRun() bool { return os.Getenv("GITHUB_WORKFLOW_REF") == catalogWorkflow }

func TrustedCatalog(ctx context.Context) error {
	if !catalogRun() {
		return errors.New("requires the reviewed weekly workflow")
	}
	if err := trusted(); err != nil {
		return err
	}
	var repo struct{ Visibility string }
	if err := api(ctx, "repos/"+project, &repo); err != nil {
		return err
	}
	if repo.Visibility != "public" {
		return errors.New("weekly maintenance requires the public source repository")
	}
	return head(ctx, os.Getenv("GITHUB_SHA"))
}

func nextTag(tags []string, now time.Time) (string, string, error) {
	date := now.UTC().Format("20060102")
	var latest string
	var order int64
	for _, tag := range tags {
		if !strings.HasPrefix(tag, rolling+"-") {
			continue
		}
		n, err := dateOrder(tag)
		if err != nil {
			return "", "", err
		}
		if n > order {
			latest, order = tag, n
		}
	}
	first := rolling + "-" + date + ".1"
	n, err := dateOrder(first)
	if err != nil {
		return "", "", err
	}
	if order < n {
		return first, latest, nil
	}
	if order/100000000 != n/100000000 || order%100000000 == 99999999 {
		return "", "", errors.New("future or exhausted dated release sequence")
	}
	return fmt.Sprintf("%s-%s.%d", rolling, date, order%100000000+1), latest, nil
}

type Task struct {
	Image    string `json:"image"`
	Mode     string `json:"mode"`
	Tag      string `json:"tag"`
	Expected string `json:"expected"`
}

func planTask(mode, image string, expected, tag string, inputs digest.Digest, prev *statement, tags []string, now time.Time) (Task, error) {
	next, latest, err := nextTag(tags, now)
	if err != nil {
		return Task{}, err
	}
	current := "none"
	if prev != nil {
		current = prev.Index.String()
	}
	t := Task{image, mode, next, current}
	switch mode {
	case "rollback", "launch", "recover":
		if expected != current {
			return Task{}, fmt.Errorf("stale rolling digest, expected %s, got %s", expected, current)
		}
		if mode == "recover" {
			return t, nil
		}
		if !slices.Contains(tags, tag) {
			return Task{}, fmt.Errorf("missing dated release %s", tag)
		}
		to, err := dateOrder(tag)
		if err != nil {
			return Task{}, err
		}
		if mode == "rollback" {
			if prev == nil {
				return Task{}, errors.New("nothing to roll back")
			}
			from, err := dateOrder(prev.Tag)
			if err != nil || to >= from {
				return Task{}, errors.New("choose an earlier dated release")
			}
		} else if latest != tag || prev != nil {
			return Task{}, errors.New("launch requires the latest reviewed dated release and no rolling tag")
		}
		t.Tag = tag
	case "release", "stage":
		if mode == "stage" && prev != nil {
			return Task{}, errors.New("existing rolling tag in staging")
		}
		if mode == "release" && latest != "" && (prev == nil || prev.Tag != latest) {
			return Task{}, fmt.Errorf("%s has a newer dated tag than the rolling release, inspect the rollback or interrupted run before manual recovery", image)
		}
		if prev != nil && inputs == prev.Inputs {
			return Task{}, nil
		}
	default:
		return Task{}, errors.New("unknown operation")
	}
	return t, nil
}
