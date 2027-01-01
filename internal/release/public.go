package release

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/oci"
	"github.com/fewerparts/distroless/internal/scan"
	"github.com/fewerparts/distroless/internal/verify"
)

func exportEvidence(r receipt, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, data := range r.files {
		if filepath.Base(name) != name || !filepath.IsLocal(name) {
			return errors.New("unsafe evidence filename")
		}
		if err := candidate.Write(dir, name, data); err != nil {
			return err
		}
	}
	payloads, err := r.statement.payloads(r.Layout, r.files["release.json"])
	if err != nil {
		return err
	}
	for name, b := range payloads {
		if err := candidate.Write(dir, name+".json", b); err != nil {
			return err
		}
	}
	return nil
}

func Public(ctx context.Context, image, ref, dir string, out io.Writer) error {
	tag := ""
	var pin digest.Digest
	if ref != rolling {
		if strings.HasPrefix(ref, "sha256:") {
			var err error
			pin, err = parseDigest(ref)
			if err != nil {
				return err
			}
		} else {
			if _, err := dateOrder(ref); err != nil {
				return err
			}
			tag = ref
		}
	}
	work, err := os.MkdirTemp("", "public-verify-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	c := Catalog{Channel: "public"}
	v, err := c.newChecks(image, nil, time.Now())
	if err != nil {
		return err
	}
	v.signer, err = install(ctx, work)
	if err != nil {
		return err
	}
	store, err := connect(image, false)
	if err != nil {
		return err
	}
	r, err := v.read(ctx, store, ref, tag, "", false)
	if err != nil {
		return err
	}
	if pin != "" && pin != r.statement.Index {
		return errors.New("index pin changed")
	}
	if err := requireTag(ctx, store, r.statement.Tag, r.statement.Index); err != nil {
		return err
	}
	if err := requireTag(ctx, store, ref, r.statement.Index); err != nil {
		return err
	}
	dir = filepath.Join(dir, image, r.statement.Index.Encoded())
	if err := exportEvidence(r, dir); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s:%s verified at %s\nSigned evidence for commit %s in %s\n", r.statement.Destination, r.statement.Tag, r.statement.Index, r.statement.Commit, dir)
	r.Candidate.Print(out)
	return nil
}

func packageDelta(before, after []scan.Package) []string {
	names := map[string]string{}
	for _, p := range before {
		names[p.Name] = p.Version
	}
	var lines []string
	for _, p := range after {
		prior, ok := names[p.Name]
		if !ok {
			lines = append(lines, p.Name+" added "+p.Version)
		} else if prior != p.Version {
			lines = append(lines, p.Name+" "+prior+" → "+p.Version)
		}
		delete(names, p.Name)
	}
	for name, version := range names {
		lines = append(lines, name+" removed "+version)
	}
	slices.Sort(lines)
	return lines
}

func releaseNotes(out io.Writer, r receipt, prior *receipt, mode string) error {
	s := r.statement
	fmt.Fprintf(out, "## %s %s\n\n[Source commit](%s/commit/%s) · [Workflow run](%s/actions/runs/%s)\n\n", s.Image, s.Tag, oci.Source, s.Commit, oci.Source, os.Getenv("GITHUB_RUN_ID"))
	if prior != nil {
		fmt.Fprintf(out, "Previous index `%s`.\n\n", prior.statement.Index)
		if mode == "rollback" {
			fmt.Fprintln(out, "Rollback restored an earlier signed index. Consumers pinned to the previous digest must update their deployment explicitly.")
			fmt.Fprintln(out)
		}
	}
	fmt.Fprintf(out, "Pull the verified index with `docker pull %s@%s`. The rolling tag is `%s:debian13`.\n\n", s.Destination, s.Index, s.Destination)
	for i, p := range r.Summary.Platforms {
		packages, err := r.packages(i)
		if err != nil {
			return err
		}
		var before []scan.Package
		if prior != nil {
			before, err = prior.packages(i)
			if err != nil {
				return err
			}
		}
		fmt.Fprintf(out, "### %s\n\nManifest `%s`, %d compressed bytes, %d paths.\n\n", p.Platform, p.Manifest, p.Stats.Compressed, p.Stats.Paths)
		if prior != nil {
			delta := verify.CompareFiles(prior.Images[i].Inventory, r.Images[i].Inventory)
			fmt.Fprintf(out, "Files added %d, changed %d, removed %d. Size change %+d compressed and %+d uncompressed bytes.\n\n", delta.Added, delta.Modified, delta.Removed, delta.Delta.Compressed, delta.Delta.Uncompressed)
		}
		changes := packageDelta(before, packages)
		if len(changes) == 0 {
			fmt.Fprintln(out, "Package versions unchanged.")
		}
		for _, line := range changes {
			fmt.Fprintln(out, "* "+line)
		}
		fmt.Fprintln(out)
	}
	fmt.Fprintf(out, "## Verify and inspect\n\nFrom a reviewed checkout of [the repository](%s), run\n\n```sh\ngo run ./cmd/catalog verify -image %s -ref %s\n```\n\nThe [verification guide](%s/blob/%s/docs/operations.md) covers the signed catalog, inventories, Debian sources, build provenance, vulnerability reports and CycloneDX SBOMs.\n", oci.Source, s.Image, s.Index, oci.Source, s.Commit)
	return nil
}

func (q request) notes(ctx context.Context, index digest.Digest) error {
	if !q.public || q.mode == "stage" {
		return errors.New("release notes require a public destination")
	}
	if err := requireTag(ctx, q.dst, rolling, index); err != nil {
		return err
	}
	r, err := q.target(ctx, index)
	if err != nil {
		return err
	}
	var prior *receipt
	if q.previous != "" {
		p, err := q.read(ctx, q.dst, q.previous.String(), "", "", false)
		if err != nil {
			return err
		}
		prior = &p
	}
	var notes strings.Builder
	if err := releaseNotes(&notes, r, prior, q.mode); err != nil {
		return err
	}
	if err := os.WriteFile("release-notes.md", []byte(notes.String()), 0o600); err != nil {
		return err
	}
	return appendFile("GITHUB_OUTPUT", "commit="+r.statement.Commit+"\n")
}
