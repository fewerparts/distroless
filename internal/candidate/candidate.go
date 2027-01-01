package candidate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/fewerparts/distroless/internal/builder"
	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/inventory"
	"github.com/fewerparts/distroless/internal/oci"
	"github.com/fewerparts/distroless/internal/recipe"
	"github.com/fewerparts/distroless/internal/rootfs"
)

type Inputs struct {
	Recipe  []byte
	Targets []debian.Target
}

type Layer struct {
	Digest string `json:"digest"`
	DiffID string `json:"diff_id"`
}

func (p Platform) OrderedLayers() []Layer {
	if len(p.Layers) == 0 {
		return []Layer{{p.Layer, p.DiffID}}
	}
	return p.Layers
}

type Platform struct {
	Platform   string          `json:"platform"`
	Manifest   string          `json:"manifest"`
	Config     string          `json:"config"`
	Layer      string          `json:"layer,omitempty"`
	Layers     []Layer         `json:"layers,omitempty"`
	DiffID     string          `json:"diff_id,omitempty"`
	LockSHA256 string          `json:"lock_sha256"`
	Inventory  string          `json:"inventory"`
	Provenance string          `json:"provenance"`
	Stats      inventory.Stats `json:"stats"`
}

type Summary struct {
	Format    int        `json:"format"`
	Image     string     `json:"image"`
	Index     string     `json:"index"`
	Platforms []Platform `json:"platforms"`
}

type Candidate struct {
	Layout  *oci.Layout
	Images  []oci.Image
	Summary Summary
}

func Build(ctx context.Context, in Inputs, offline bool, dir string, log io.Writer) (*Candidate, error) {
	exports, err := builder.Build(ctx, in.Recipe, in.Targets, offline, log)
	if err != nil {
		return nil, err
	}
	var parts [][]byte
	var expected []oci.Expected
	for _, x := range exports {
		parts = append(parts, x.OCI)
		expected = append(expected, expect(in.Recipe, x.Target, x.Expected))
	}
	raw, err := oci.Combine(parts...)
	if err != nil {
		return nil, err
	}
	c, err := VerifyArchive(raw, expected)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	for _, img := range c.Images {
		if err := Write(dir, img.Config.Architecture+".inventory.jsonl.gz", img.Inventory.Data); err != nil {
			return nil, err
		}
	}
	if err := Write(dir, "oci.tar", raw); err != nil {
		return nil, err
	}
	summary, err := json.MarshalIndent(c.Summary, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := Write(dir, "build.json", append(summary, '\n')); err != nil {
		return nil, err
	}
	c.Print(log)
	return c, nil
}

func Write(dir, name string, data []byte) error {
	f, err := os.CreateTemp(dir, ".partial-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

func expect(raw []byte, t debian.Target, entries [][]inventory.Entry) oci.Expected {
	return oci.Expected{Architecture: t.Architecture, LockSHA256: t.LockSHA256, RecipeSHA256: inventory.Hash(raw), Entries: entries}
}

func Inspect(in Inputs, dir string) (*Candidate, error) {
	c, err := InspectArchive(in, dir)
	if err != nil {
		return nil, err
	}
	for i, p := range c.Summary.Platforms {
		if err := c.CheckInventory(dir, i); err != nil {
			return nil, fmt.Errorf("%s %s: %w", p.Platform, p.Manifest, err)
		}
	}
	return c, nil
}

func InspectArchive(in Inputs, dir string) (*Candidate, error) {
	var expected []oci.Expected
	for _, t := range in.Targets {
		a, err := rootfs.Assemble(rootfs.Request{Recipe: in.Recipe, Target: t})
		if err != nil {
			return nil, err
		}
		var entries [][]inventory.Entry
		for _, layer := range a {
			entries = append(entries, layer.Entries)
		}
		expected = append(expected, expect(in.Recipe, t, entries))
	}
	raw, err := os.ReadFile(filepath.Join(dir, "oci.tar"))
	if err != nil {
		return nil, err
	}
	return VerifyArchive(raw, expected)
}

func (c *Candidate) CheckInventory(dir string, i int) error {
	img := c.Images[i]
	path := filepath.Join(dir, img.Config.Architecture+".inventory.jsonl.gz")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := img.Inventory.Compare(data); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func VerifyArchive(raw []byte, expected []oci.Expected) (*Candidate, error) {
	l, err := oci.Read(raw)
	if err != nil {
		return nil, err
	}
	images, err := l.Verify(expected)
	if err != nil {
		return nil, err
	}
	c := &Candidate{Layout: l, Images: images, Summary: Summary{Format: 1, Image: recipe.Images[len(images[0].Manifest.Layers)-1], Index: l.IndexDigest.String()}}
	for _, img := range images {
		if len(img.Manifest.Layers) != len(images[0].Manifest.Layers) {
			return nil, fmt.Errorf("platforms have different layer counts")
		}
		p := Platform{
			Platform: "linux/" + img.Config.Architecture, Manifest: img.Descriptor.Digest.String(),
			Config:     img.Manifest.Config.Digest.String(),
			LockSHA256: img.Config.Config.Labels["io.fewerparts.debian.lock.sha256"], Stats: img.Inventory.Stats,
			Inventory: "sha256:" + inventory.Hash(img.Inventory.Data), Provenance: img.Provenance.Digest.String(),
		}
		if len(img.Manifest.Layers) == 1 {
			p.Layer, p.DiffID = img.Manifest.Layers[0].Digest.String(), img.Config.RootFS.DiffIDs[0].String()
		} else {
			for i, d := range img.Manifest.Layers {
				p.Layers = append(p.Layers, Layer{d.Digest.String(), img.Config.RootFS.DiffIDs[i].String()})
			}
		}
		c.Summary.Platforms = append(c.Summary.Platforms, p)
	}
	return c, nil
}

func (c *Candidate) Print(out io.Writer) {
	fmt.Fprintf(out, "%s OCI index %s\n", c.Summary.Image, c.Summary.Index)
	for _, p := range c.Summary.Platforms {
		fmt.Fprintf(out, "  %s %s: %d paths, %d compressed / %d uncompressed bytes\n", p.Platform, p.Manifest, p.Stats.Paths, p.Stats.Compressed, p.Stats.Uncompressed)
	}
}
