package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/opencontainers/go-digest"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/registry"
	"pault.ag/go/debian/version"

	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/scan"
	"github.com/fewerparts/distroless/internal/verify"
)

type repository interface {
	oras.Target
	registry.TagLister
}

var dated = regexp.MustCompile(`^debian13-([0-9]{8})\.([1-9][0-9]{0,7})$`)

func dateOrder(tag string) (int64, error) {
	m := dated.FindStringSubmatch(tag)
	if m == nil {
		return 0, fmt.Errorf("expected debian13-YYYYMMDD.N, got %q", tag)
	}
	if _, err := time.Parse("20060102", m[1]); err != nil {
		return 0, err
	}
	date, _ := strconv.ParseInt(m[1], 10, 64)
	seq, _ := strconv.ParseInt(m[2], 10, 64)
	return date*100000000 + seq, nil
}

func checkOrder(ctx context.Context, dst repository, tag string, existing bool) error {
	want, err := dateOrder(tag)
	if err != nil {
		return err
	}
	var last int64
	err = dst.Tags(ctx, "", func(tags []string) error {
		for _, t := range tags {
			if !strings.HasPrefix(t, rolling+"-") {
				continue
			}
			n, err := dateOrder(t)
			if err != nil {
				return err
			}
			last = max(last, n)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if existing && last == want {
		return nil
	}
	next := want/100000000*100000000 + 1
	if last/100000000 == want/100000000 {
		next = last + 1
	}
	if existing || last >= want || next != want {
		return fmt.Errorf("stale or out-of-sequence dated tag %s", tag)
	}
	return nil
}

type receipt struct {
	*candidate.Candidate
	files     Files
	statement statement
}

func (v checks) read(ctx context.Context, store oras.ReadOnlyTarget, ref, tag, commit string, fresh bool) (receipt, error) {
	var r receipt
	l, err := downloadImage(ctx, store, ref)
	if err != nil {
		return r, err
	}
	r.files, err = downloadFiles(ctx, store, descriptor(l), proofTag(l.IndexDigest))
	if err != nil {
		return r, err
	}
	r.Candidate, err = v.validate(ctx, l, r.files, tag, commit, fresh)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(r.files["release.json"], &r.statement); err != nil {
		return r, err
	}
	if _, err := dateOrder(r.statement.Tag); err != nil {
		return r, err
	}
	return r, nil
}

func (r receipt) packages(i int) ([]scan.Package, error) {
	var report verify.Report
	if err := json.Unmarshal(r.files[architectures[i]+".verification.json"], &report); err != nil {
		return nil, err
	}
	if len(report.Platforms) != 2 {
		return nil, errors.New("missing package evidence")
	}
	return report.Platforms[i].Scan.Packages, nil
}

func upgrade(before, after receipt) error {
	for i, arch := range architectures {
		old, err := before.packages(i)
		if err != nil {
			return err
		}
		current, err := after.packages(i)
		if err != nil {
			return err
		}
		versions := map[string]string{}
		for _, p := range old {
			versions[p.Name] = p.Version
		}
		changed := false
		for _, p := range current {
			prev, ok := versions[p.Name]
			if !ok {
				continue
			}
			a, err := version.Parse(prev)
			if err != nil {
				return err
			}
			b, err := version.Parse(p.Version)
			if err != nil {
				return err
			}
			diff := version.Compare(b, a)
			if diff < 0 {
				return fmt.Errorf("%s %s package downgrade %s to %s", arch, p.Name, prev, p.Version)
			}
			changed = changed || diff > 0
		}
		if !changed {
			return fmt.Errorf("%s: second static rehearsal needs a package upgrade", arch)
		}
	}
	return nil
}

type promotion struct {
	checks
	dst               repository
	mode, tag, commit string
	previous          digest.Digest
}

func (p promotion) prior(ctx context.Context) (receipt, error) {
	d, err := resolve(ctx, p.dst, rolling)
	if err != nil {
		return receipt{}, err
	}
	if d != p.previous {
		return receipt{}, fmt.Errorf("stale rolling digest: expected %q, got %q", p.previous, d)
	}
	if d == "" {
		return receipt{}, nil
	}
	r, err := p.read(ctx, p.dst, d.String(), "", "", false)
	if err != nil {
		return receipt{}, err
	}
	if err := requireTag(ctx, p.dst, r.statement.Tag, d); err != nil {
		return receipt{}, err
	}
	return r, nil
}

func requireTag(ctx context.Context, store oras.ReadOnlyTarget, tag string, want digest.Digest) error {
	got, err := resolve(ctx, store, tag)
	if err != nil {
		return err
	}
	if got != want || want == "" {
		return fmt.Errorf("%s: expected %s, got %s", tag, want, got)
	}
	return nil
}

func (p promotion) publish(ctx context.Context, src oras.ReadOnlyTarget, index digest.Digest) (receipt, error) {
	if p.mode == "rollback" || p.mode == "launch" {
		return p.target(ctx, index)
	}
	r, err := p.read(ctx, src, index.String(), p.tag, p.commit, true)
	if err != nil {
		return receipt{}, err
	}
	prev, err := p.prior(ctx)
	if err != nil {
		return receipt{}, err
	}
	if p.destination == "" && p.image == "static" && p.previous != "" {
		if err := upgrade(prev, r); err != nil {
			return receipt{}, err
		}
	}
	current, err := resolve(ctx, p.dst, p.tag)
	if err != nil {
		return receipt{}, err
	}
	if current != "" && current != index {
		return receipt{}, fmt.Errorf("immutable tag %s already refers to %s", p.tag, current)
	}
	root, err := uploadImage(ctx, p.dst, r.Layout)
	if err != nil {
		return receipt{}, err
	}
	if _, err := uploadFiles(ctx, p.dst, root, proofTag(index), r.files); err != nil {
		return receipt{}, err
	}
	if _, err := p.read(ctx, p.dst, index.String(), p.tag, p.commit, true); err != nil {
		return receipt{}, err
	}
	if err := checkOrder(ctx, p.dst, p.tag, current != ""); err != nil {
		return receipt{}, err
	}
	if err := setTag(ctx, p.dst, p.tag, root, ""); err != nil {
		return receipt{}, err
	}
	return p.target(ctx, index)
}

func (p promotion) target(ctx context.Context, index digest.Digest) (receipt, error) {
	commit := p.commit
	if p.mode == "rollback" || p.mode == "launch" {
		commit = ""
	}
	r, err := p.read(ctx, p.dst, p.tag, p.tag, commit, p.mode != "rollback")
	if err != nil {
		return receipt{}, err
	}
	if index != "" && r.Layout.IndexDigest != index {
		return receipt{}, errors.New("destination digest differs from selected index")
	}
	return r, nil
}

func (p promotion) move(ctx context.Context, index digest.Digest) error {
	if p.mode == "stage" {
		return errors.New("staging cannot move the rolling tag")
	}
	r, err := p.target(ctx, index)
	if err != nil {
		return err
	}
	prev, err := p.prior(ctx)
	if err != nil {
		return err
	}
	if p.mode == "rollback" {
		from, err := dateOrder(prev.statement.Tag)
		if err != nil {
			return err
		}
		to, err := dateOrder(p.tag)
		if err != nil || to >= from {
			return errors.New("rollback requires an older dated release")
		}
	} else {
		if err := checkOrder(ctx, p.dst, p.tag, true); err != nil {
			return err
		}
		if p.destination == "" && p.image == "static" && p.previous != "" {
			if err := upgrade(prev, r); err != nil {
				return err
			}
		}
	}
	if err := setTag(ctx, p.dst, rolling, descriptor(r.Layout), p.previous); err != nil {
		return err
	}
	if err := requireTag(ctx, p.dst, p.tag, index); err != nil {
		return err
	}
	if p.previous != "" {
		return requireTag(ctx, p.dst, prev.statement.Tag, p.previous)
	}
	return nil
}

func (p promotion) restore(ctx context.Context, failed digest.Digest) (receipt, error) {
	if p.previous == "" {
		return receipt{}, errors.New("no previous verified index: isolate the package and withdraw the failed rolling tag manually")
	}
	prev, err := p.read(ctx, p.dst, p.previous.String(), "", "", false)
	if err != nil {
		return receipt{}, err
	}
	if err := requireTag(ctx, p.dst, prev.statement.Tag, p.previous); err != nil {
		return receipt{}, err
	}
	if err := requireTag(ctx, p.dst, p.tag, failed); err != nil {
		return receipt{}, err
	}
	if err := setTag(ctx, p.dst, rolling, descriptor(prev.Layout), failed); err != nil {
		return receipt{}, err
	}
	return prev, nil
}
