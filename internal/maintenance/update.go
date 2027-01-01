package maintenance

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/fewerparts/distroless/internal/builder"
	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/recipe"
	"github.com/fewerparts/distroless/internal/verify"
)

var arches = []string{"amd64", "arm64"}

func lockPath(arch string) string { return "packages/trixie/" + arch + ".lock.toml" }

func Refresh(ctx context.Context, dir string, log io.Writer) (bool, error) {
	all, _, err := recipe.Load("images/cc.toml")
	if err != nil {
		return false, err
	}
	p, err := debian.Propose(all)
	if err != nil {
		return false, err
	}
	if len(p.Images) == 0 {
		fmt.Fprintln(log, "Debian package entries unchanged on amd64 and arm64. No update PR needed.")
		return false, nil
	}
	var body strings.Builder
	fmt.Fprintf(&body, "## Debian 13 package refresh\n\nAffected images — %s. Both native CI checks must pass before a maintainer merges this update.\n\n", strings.Join(p.Images, ", "))
	for _, line := range p.Changes {
		fmt.Fprintln(&body, "* "+line)
	}
	fmt.Fprintln(&body, "\n## Verified file and size changes\n\n| Image | Architecture | Added | Changed | Removed | Compressed bytes Δ | Uncompressed bytes Δ |\n| --- | --- | ---: | ---: | ---: | ---: | ---: |")
	if err := builder.Prepare(ctx, false, log); err != nil {
		return false, err
	}
	work, err := os.MkdirTemp("", "distroless-review-*")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(work)
	for _, image := range p.Images {
		if err := compareUpdate(ctx, p, image, work, &body, log); err != nil {
			return false, err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	for _, arch := range arches {
		if err := candidate.Write(dir, arch+".lock.toml", p.Locks[arch]); err != nil {
			return false, err
		}
	}
	fmt.Fprintln(&body, "\nThese measurements compare the two authenticated package selections. Review the lock diff and both native CI reports. Approve the CI run in GitHub if prompted.\n\nTo reproduce, run `make check-family` on this branch.")
	fmt.Fprint(log, body.String())
	return true, candidate.Write(dir, "review.md", []byte(body.String()))
}

func compareUpdate(ctx context.Context, p debian.Proposal, image, work string, body, log io.Writer) error {
	r, raw, err := recipe.Load("images/" + image + ".toml")
	if err != nil {
		return err
	}
	before, err := debian.Inputs(r, "", false, log)
	if err != nil {
		return err
	}
	after, err := p.Targets(r)
	if err != nil {
		return err
	}
	build := func(targets []debian.Target, side string) (*candidate.Candidate, error) {
		return candidate.Build(ctx, candidate.Inputs{Recipe: raw, Targets: targets}, true, filepath.Join(work, image, side), log)
	}
	a, err := build(before, "before")
	if err != nil {
		return err
	}
	b, err := build(after, "after")
	if err != nil {
		return err
	}
	if len(a.Images) != 2 || len(b.Images) != 2 {
		return errors.New("update needs both native targets")
	}
	for i, x := range b.Images {
		d := verify.CompareFiles(a.Images[i].Inventory, x.Inventory)
		fmt.Fprintf(body, "| %s | %s | %d | %d | %d | %+d | %+d |\n", image, x.Config.Architecture, d.Added, d.Modified, d.Removed, d.Delta.Compressed, d.Delta.Uncompressed)
	}
	return nil
}
