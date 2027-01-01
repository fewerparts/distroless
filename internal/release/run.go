package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"time"

	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/recipe"
	"github.com/fewerparts/distroless/internal/scan"
	"github.com/fewerparts/distroless/internal/verify"
)

var positive = regexp.MustCompile(`^[1-9][0-9]*$`)

type request struct {
	promotion
	run, name string
	public    bool
}

func parseRequest() (request, error) {
	var q request
	q.mode, q.tag, q.image = os.Getenv("MODE"), os.Getenv("TAG"), os.Getenv("IMAGE")
	q.commit = os.Getenv("GITHUB_SHA")
	id, attempt := os.Getenv("GITHUB_RUN_ID"), os.Getenv("GITHUB_RUN_ATTEMPT")
	if !positive.MatchString(id) || !positive.MatchString(attempt) {
		return q, errors.New("invalid workflow run")
	}
	q.run = "run-" + id + "-" + attempt
	if !slices.Contains(recipe.Images, q.image) || !catalogRun() && !slices.Contains([]string{"seed", "release", "rollback"}, q.mode) {
		return q, errors.New("unsupported private rehearsal")
	}
	if _, err := dateOrder(q.tag); err != nil {
		return q, err
	}
	q.name = "distroless-rehearsal-" + q.image
	if expected := os.Getenv("EXPECTED"); expected != "none" {
		var err error
		q.previous, err = parseDigest(expected)
		if err != nil {
			return q, fmt.Errorf("expected current rolling digest or none: %w", err)
		}
	}
	if catalogRun() {
		err := q.configureCatalog()
		return q, err
	}
	if q.mode == "seed" && (q.image != "static" || q.previous != "") ||
		q.previous == "" && (q.mode == "rollback" || (q.image == "static" && q.mode != "seed")) {
		return q, errors.New("seed static once with expected=none, then supply the current digest for release or rollback")
	}
	return q, nil
}

func parseDigest(raw string) (digest.Digest, error) {
	d, err := digest.Parse(raw)
	if err != nil || d.Algorithm() != digest.SHA256 {
		return "", fmt.Errorf("expected a SHA-256 digest, got %q", raw)
	}
	return d, nil
}

func (q request) inputs() (candidate.Inputs, error) {
	var in candidate.Inputs
	r, raw, err := recipe.Load(filepath.Join("images", q.image+".toml"))
	if err != nil {
		return in, err
	}
	if r.Name != q.image {
		return in, errors.New("wrong release recipe")
	}
	in.Recipe = raw
	in.Targets, err = debian.Inputs(r, "", true, os.Stdout)
	return in, err
}

func (q request) stage(ctx context.Context, src repository) error {
	in, err := q.inputs()
	if err != nil {
		return err
	}
	c, err := candidate.Inspect(in, filepath.Join("out", q.image))
	if err != nil {
		return err
	}
	if len(c.Images) != 2 {
		return errors.New("incomplete candidate")
	}
	d, err := uploadImage(ctx, src, c.Layout)
	if err != nil {
		return err
	}
	if err := setTag(ctx, src, q.run, d, ""); err != nil {
		return err
	}
	name := q.candidates()
	if err := private(ctx, name, false); err != nil {
		return err
	}
	if err := anonymous(ctx, name, q.run, d.Digest.String()); err != nil {
		return err
	}
	return appendFile("GITHUB_OUTPUT", "index="+d.Digest.String()+"\n")
}

func (q request) materialize(ctx context.Context, src repository, index digest.Digest) (*candidate.Candidate, candidate.Inputs, error) {
	in, err := q.inputs()
	if err != nil {
		return nil, in, err
	}
	if err := requireTag(ctx, src, q.run, index); err != nil {
		return nil, in, err
	}
	l, err := downloadImage(ctx, src, index.String())
	if err != nil {
		return nil, in, err
	}
	raw, err := l.Tar()
	if err != nil {
		return nil, in, err
	}
	dir := filepath.Join("out", q.image)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, in, err
	}
	if err := candidate.Write(dir, "oci.tar", raw); err != nil {
		return nil, in, err
	}
	c, err := candidate.InspectArchive(in, dir)
	if err != nil {
		return nil, in, err
	}
	for _, img := range c.Images {
		if err := candidate.Write(dir, img.Config.Architecture+".inventory.jsonl.gz", img.Inventory.Data); err != nil {
			return nil, in, err
		}
	}
	return c, in, nil
}

func nativeFiles(dir, arch string) (Files, error) {
	f := Files{}
	for _, suffix := range []string{"inventory.jsonl.gz", "trivy.json", "cdx.json", "verification.json"} {
		name := arch + "." + suffix
		source := name
		if suffix == "verification.json" {
			source = suffix
		}
		raw, err := os.ReadFile(filepath.Join(dir, source))
		if err != nil {
			return nil, err
		}
		f[name] = raw
	}
	return f, nil
}

func (q request) report(ctx context.Context, src repository, index digest.Digest) error {
	if err := nativeHost(); err != nil {
		return err
	}
	l, err := downloadImage(ctx, src, index.String())
	if err != nil {
		return err
	}
	files, err := nativeFiles(filepath.Join("out", q.image), runtime.GOARCH)
	if err != nil {
		return err
	}
	_, err = uploadFiles(ctx, src, descriptor(l), q.run+"-"+runtime.GOARCH, files)
	return err
}

func (q request) sign(ctx context.Context, src repository, index digest.Digest) error {
	c, in, err := q.materialize(ctx, src, index)
	if err != nil {
		return err
	}
	files := Files{}
	for i, arch := range architectures {
		f, err := downloadFiles(ctx, src, descriptor(c.Layout), q.run+"-"+arch)
		if err != nil {
			return err
		}
		var report verify.Report
		if err := json.Unmarshal(f[arch+".verification.json"], &report); err != nil {
			return err
		}
		if len(f) != 4 || len(report.Platforms) != 2 || len(in.Targets) != 2 {
			return errors.New("incomplete native report")
		}
		if err := report.Platforms[i].Scan.Check(in.Targets[i]); err != nil {
			return err
		}
		maps.Copy(files, f)
	}
	if q.destination != "" {
		r, _, err := recipe.Load("images/" + q.image + ".toml")
		if err != nil {
			return err
		}
		q.sources, err = debian.Sources(r, false)
		if err != nil {
			return err
		}
	}
	signed, err := q.seal(ctx, c, files, q.commit, q.tag)
	if err != nil {
		return err
	}
	if _, err := q.validate(ctx, c.Layout, signed, q.tag, q.commit, true); err != nil {
		return err
	}
	_, err = uploadFiles(ctx, src, descriptor(c.Layout), proofTag(index), signed)
	return err
}

func nativeHost() error {
	if runtime.GOOS != "linux" || runtime.GOARCH != os.Getenv("NATIVE_ARCH") || !slices.Contains(architectures, runtime.GOARCH) {
		return errors.New("expected native Linux runner for the selected architecture")
	}
	return nil
}

func Run(ctx context.Context, step string) error {
	if err := trusted(); err != nil {
		return err
	}
	if (os.Getenv("CATALOG_CALL") == "true") != catalogRun() {
		return errors.New("unexpected catalog workflow caller")
	}
	q, err := parseRequest()
	if err != nil {
		return err
	}
	if step != "restore" && step != "restored" {
		if err := head(ctx, q.commit); err != nil {
			return err
		}
	}
	var index digest.Digest
	reuse := q.mode == "rollback" || q.mode == "launch"
	if step != "stage" && !(reuse && step == "publish") {
		index, err = parseDigest(os.Getenv("INDEX"))
		if err != nil {
			return err
		}
	}
	var src repository
	if !reuse && slices.Contains([]string{"stage", "fetch", "report", "sign", "publish"}, step) {
		name := q.candidates()
		if err := private(ctx, name, step == "stage"); err != nil {
			return err
		}
		src, err = connect(name, true)
		if err != nil {
			return err
		}
		switch step {
		case "stage":
			return q.stage(ctx, src)
		case "fetch":
			if err := nativeHost(); err != nil {
				return err
			}
			_, _, err := q.materialize(ctx, src, index)
			return err
		case "report":
			return q.report(ctx, src, index)
		}
	}
	dir, err := os.MkdirTemp("", "distroless-cosign-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	q.signer, err = install(ctx, dir)
	if err != nil {
		return err
	}
	q.policy, err = scan.LoadPolicy("policy/vulnerabilities.toml", time.Now())
	if err != nil {
		return err
	}
	q.budgets, err = verify.Budgets(filepath.Join("policy", q.image+".toml"))
	if err != nil {
		return err
	}
	if step == "sign" && src != nil {
		return q.sign(ctx, src, index)
	}
	if _, err := packageExists(ctx, q.name, q.public, step == "publish" && q.previous == ""); err != nil {
		return err
	}
	readOnly := step == "dated" || step == "rolling" || step == "restored" || step == "notes"
	q.dst, err = connect(q.name, !q.public || !readOnly)
	if err != nil {
		return err
	}
	switch step {
	case "notes":
		return q.notes(ctx, index)
	case "publish":
		r, err := q.publish(ctx, src, index)
		if err != nil {
			return err
		}
		if _, err := packageExists(ctx, q.name, q.public, false); err != nil {
			return err
		}
		if err := reportSize(ctx, q.dst, r); err != nil {
			return err
		}
		return appendFile("GITHUB_OUTPUT", fmt.Sprintf("index=%s\npublic=%t\n", r.Layout.IndexDigest, q.public))
	case "move":
		return q.move(ctx, index)
	case "restore":
		r, err := q.restore(ctx, index)
		if err != nil {
			return err
		}
		return reportSize(ctx, q.dst, r)
	case "dated", "rolling", "restored":
		if err := nativeHost(); err != nil {
			return err
		}
		var r receipt
		if step == "restored" {
			r, err = q.read(ctx, q.dst, q.previous.String(), "", "", false)
		} else {
			r, err = q.target(ctx, index)
		}
		if err != nil {
			return err
		}
		return pull(ctx, q.name, r, runtime.GOARCH, step != "dated", q.public)
	default:
		return fmt.Errorf("unsupported rehearsal step %q for %s", step, q.mode)
	}
}
