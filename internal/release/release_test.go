package release

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content/memory"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote/errcode"

	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/oci"
	"github.com/fewerparts/distroless/internal/scan"
	"github.com/fewerparts/distroless/internal/verify"
)

type testStore struct {
	*memory.Store
	names []string
}

func store() *testStore { return &testStore{Store: memory.New()} }

func (s *testStore) Push(ctx context.Context, d v1.Descriptor, r io.Reader) error {
	if err := s.Store.Push(ctx, d, r); err != nil {
		return err
	}
	return s.Store.Tag(ctx, d, d.Digest.String())
}

func (s *testStore) Tag(ctx context.Context, d v1.Descriptor, tag string) error {
	if err := s.Store.Tag(ctx, d, tag); err != nil {
		return err
	}
	s.names = append(s.names, tag)
	return nil
}

func (s *testStore) Tags(ctx context.Context, last string, f func([]string) error) error {
	return f(s.names)
}

func TestOrder(t *testing.T) {
	dst := store()
	dst.names = []string{"sha256-a.evidence", "debian13-20261231.1", "debian13-20261231.9"}
	for _, tc := range []struct {
		tag            string
		existing, good bool
	}{
		{"debian13-20261231.10", false, true}, {"debian13-20270101.1", false, true}, {"debian13-20261231.9", true, true},
		{"debian13-20261231.11", false, false}, {"debian13-20261231.1", true, false}, {"debian13-20261231.01", false, false},
		{"debian13-20260229.1", false, false}, {"debian13", false, false}, {"latest", false, false}, {"debian13-20270101.2", false, false},
	} {
		if err := checkOrder(t.Context(), dst, tc.tag, tc.existing); (err == nil) != tc.good {
			t.Errorf("%s: %v", tc.tag, err)
		}
	}
}

func TestRehearsalBoundary(t *testing.T) {
	for k, v := range map[string]string{"GITHUB_ACTIONS": "true", "GITHUB_EVENT_NAME": "workflow_dispatch", "GITHUB_REPOSITORY": project, "GITHUB_REF": "refs/heads/main", "GITHUB_WORKFLOW_REF": strings.TrimPrefix(identity, "https://github.com/"), "GITHUB_TOKEN": "test", "GITHUB_ACTOR": "test", "GITHUB_SHA": strings.Repeat("a", 64), "GITHUB_RUN_ID": "123", "GITHUB_RUN_ATTEMPT": "1", "IMAGE": "static", "MODE": "seed", "TAG": "debian13-20261231.1", "EXPECTED": "none"} {
		t.Setenv(k, v)
	}
	if err := trusted(); err != nil {
		t.Fatal(err)
	}
	if _, err := parseRequest(); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"GITHUB_EVENT_NAME": "pull_request", "GITHUB_REPOSITORY": "fork/distroless", "GITHUB_REF": "refs/heads/branch", "GITHUB_WORKFLOW_REF": "fork/.github/workflows/rehearse.yml@refs/heads/main", "GITHUB_TOKEN": "", "GITHUB_SHA": "bad"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if trusted() == nil {
				t.Error("untrusted runner accepted")
			}
		})
	}
	for k, v := range map[string]string{"MODE": "rollback", "IMAGE": "../../static", "EXPECTED": "sha256:invalid", "TAG": "latest", "GITHUB_RUN_ID": "abc"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if _, err := parseRequest(); err == nil {
				t.Error("invalid request accepted")
			}
		})
	}
	if denied(nil) || denied(errors.New("timeout")) || denied(&errcode.ErrorResponse{StatusCode: 503}) || !denied(errdef.ErrNotFound) || !denied(&errcode.ErrorResponse{StatusCode: 403}) {
		t.Error("anonymous check did not distinguish access denial from a network or server failure")
	}
}

type localKey ed25519.PrivateKey

func (k localKey) sign(_ context.Context, raw []byte) ([]byte, error) {
	return ed25519.Sign(ed25519.PrivateKey(k), raw), nil
}

func (k localKey) verify(_ context.Context, raw, sig []byte) error {
	if !ed25519.Verify(ed25519.PrivateKey(k).Public().(ed25519.PublicKey), raw, sig) {
		return errors.New("invalid test signature")
	}
	return nil
}

type offlineCosign struct {
	cosign
	dir string
}

func (s offlineCosign) sign(ctx context.Context, raw []byte) ([]byte, error) {
	return s.run(ctx, raw, nil, "sign-blob", "--yes", "--key", filepath.Join(s.dir, "demo.key"), "--signing-config", filepath.Join(s.dir, "config.json"))
}

func (s offlineCosign) verify(ctx context.Context, raw, sig []byte) error {
	if len(sig) == 0 {
		return errors.New("missing test bundle")
	}
	_, err := s.run(ctx, raw, sig, "verify-blob", "--key", filepath.Join(s.dir, "demo.pub"), "--rekor-threshold=0", "--timestamp-threshold=0")
	return err
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func encode(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	check(t, err)
	return data
}

func fixture(t *testing.T, dir string) (*candidate.Candidate, Files) {
	t.Helper()
	files := Files{}
	for i, arch := range architectures {
		f, err := nativeFiles(dir, arch)
		check(t, err)
		var r verify.Report
		check(t, json.Unmarshal(f[arch+".verification.json"], &r))
		if len(r.Platforms) != 2 {
			t.Fatal("need dual-platform verification")
		}
		// Only the in-memory registry tests simulate the other runner.
		if r.Platforms[i].Runtime == nil {
			run := *r.Platforms[1-i].Runtime
			run.Arch = arch
			r.Platforms[i].Runtime = &run
			r.Platforms[i].Checks["runtime"] = "pass"
			f[arch+".verification.json"] = encode(t, r)
		}
		maps.Copy(files, f)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "oci.tar"))
	check(t, err)
	c, err := replay(raw, files)
	check(t, err)
	return c, files
}

func upload(t *testing.T, l *oci.Layout, f Files) *testStore {
	src := store()
	d, err := uploadImage(t.Context(), src, l)
	check(t, err)
	_, err = uploadFiles(t.Context(), src, d, proofTag(d.Digest), f)
	check(t, err)
	return src
}

func resign(t *testing.T, v checks, f Files) {
	var s statement
	check(t, json.Unmarshal(f["release.json"], &s))
	for k := range s.Files {
		s.Files[k] = digest.FromBytes(f[k])
	}
	f["release.json"] = encode(t, s)
	sig, err := v.signer.sign(t.Context(), f["release.json"])
	check(t, err)
	f["release.sigstore.json"] = sig
}

func TestPrivateRehearsal(t *testing.T) {
	dir := os.Getenv("REHEARSAL_FIXTURE")
	if dir == "" {
		t.Skip("make check supplies a verified candidate")
	}
	ctx := t.Context()
	c, files := fixture(t, dir)
	_, key, err := ed25519.GenerateKey(nil)
	check(t, err)
	policy, err := scan.LoadPolicy("../../policy/vulnerabilities.toml", time.Now())
	check(t, err)
	limits, err := verify.Budgets("../../policy/" + c.Summary.Image + ".toml")
	check(t, err)
	v := checks{image: c.Summary.Image, policy: policy, budgets: limits, signer: localKey(key)}
	if path := os.Getenv("REHEARSAL_COSIGN_TEST"); path != "" {
		v.signer = offlineCosign{cosign{filepath.Join(path, "cosign")}, filepath.Join(path, "local-sign")}
	}
	dst := store()
	p := promotion{checks: v, dst: dst, commit: strings.Repeat("a", 64), mode: "seed", tag: "debian13-20270101.1"}
	first := p.tag
	var prior digest.Digest
	if previous := os.Getenv("REHEARSAL_PREVIOUS"); previous != "" {
		prev, f := fixture(t, previous)
		prior = prev.Layout.IndexDigest
		signed, err := v.seal(ctx, prev, f, p.commit, p.tag)
		check(t, err)
		src := upload(t, prev.Layout, signed)
		_, err = p.publish(ctx, src, prior)
		check(t, err)
		check(t, p.move(ctx, prior))
		p.mode, p.tag, p.previous = "release", "debian13-20270101.2", prior
	}
	index := c.Layout.IndexDigest
	signed, err := v.seal(ctx, c, files, p.commit, p.tag)
	check(t, err)
	for _, name := range []string{"failed-arm64", "missing-amd64", "extra-layer", "wrong-subject", "missing-inventory", "tampered-inventory", "swapped-inventories", "bad-sbom", "bad-signature", "bad-provenance", "wrong-commit", "missing-rebuild"} {
		t.Run(name, func(t *testing.T) {
			f := maps.Clone(signed)
			l := *c.Layout
			l.Index.Manifests = slices.Clone(l.Index.Manifests)
			l.Blobs = maps.Clone(l.Blobs)
			switch name {
			case "missing-amd64":
				l.Index.Manifests = l.Index.Manifests[2:]
				l.IndexDigest = digest.FromBytes(encode(t, l.Index))
				if _, err := v.validate(ctx, &l, f, p.tag, p.commit, true); err == nil {
					t.Fatal("missing architecture accepted")
				}
				return
			case "extra-layer":
				d := &l.Index.Manifests[0]
				m := c.Images[0].Manifest
				m.Layers = append(slices.Clone(m.Layers), m.Layers[0])
				b := encode(t, m)
				delete(l.Blobs, d.Digest)
				d.Digest, d.Size = digest.FromBytes(b), int64(len(b))
				l.Blobs[d.Digest] = b
				l.IndexDigest = digest.FromBytes(encode(t, l.Index))
				raw, err := l.Tar()
				check(t, err)
				if _, err := replay(raw, f); err == nil {
					t.Fatal("unexpected layer accepted")
				}
				return
			case "failed-arm64", "wrong-subject", "missing-rebuild":
				var report verify.Report
				check(t, json.Unmarshal(f["arm64.verification.json"], &report))
				switch name {
				case "failed-arm64":
					report.Platforms[1].Checks["runtime"] = "fail"
				case "wrong-subject":
					report.Platforms[1].Manifest = digest.FromString("different").String()
				case "missing-rebuild":
					report.Rebuilds = report.Rebuilds[:1]
				}
				f["arm64.verification.json"] = encode(t, report)
				resign(t, v, f)
			case "missing-inventory":
				delete(f, "amd64.inventory.jsonl.gz")
			case "tampered-inventory":
				f["arm64.inventory.jsonl.gz"] = []byte("invalid")
			case "swapped-inventories":
				a, b := "amd64.inventory.jsonl.gz", "arm64.inventory.jsonl.gz"
				f[a], f[b] = f[b], f[a]
				resign(t, v, f)
			case "bad-sbom":
				f["amd64.cdx.json"] = []byte("{}")
				resign(t, v, f)
			case "bad-signature":
				f["amd64.sigstore.json"] = []byte("bad signature")
			case "bad-provenance":
				delete(l.Blobs, l.Index.Manifests[1].Digest)
				if _, err := uploadImage(ctx, store(), &l); err == nil {
					t.Fatal("missing provenance accepted")
				}
				return
			case "wrong-commit":
				var s statement
				check(t, json.Unmarshal(f["release.json"], &s))
				s.Commit = strings.Repeat("b", 64)
				f["release.json"] = encode(t, s)
				resign(t, v, f)
			}
			if _, err := p.publish(ctx, upload(t, &l, f), index); err == nil {
				t.Fatal("invalid evidence advanced")
			}
		})
		d, err := resolve(ctx, dst, rolling)
		check(t, err)
		if d != prior {
			t.Fatalf("%s moved rolling to %s", name, d)
		}
	}
	src := upload(t, c.Layout, signed)
	_, err = p.publish(ctx, src, index)
	check(t, err)
	_, err = p.publish(ctx, src, index)
	check(t, err)
	d, err := resolve(ctx, dst, rolling)
	check(t, err)
	if d != prior {
		t.Fatal("dated publication moved rolling")
	}
	check(t, p.move(ctx, index))
	check(t, requireTag(ctx, dst, rolling, index))
	if err := p.move(ctx, index); err == nil {
		t.Fatal("stale operation accepted")
	}
	if prior != "" {
		second := p.tag
		if err := setTag(ctx, dst, first, descriptor(c.Layout), prior); err == nil {
			t.Fatal("dated tag reassigned")
		}
		_, err = p.restore(ctx, index)
		check(t, err)
		check(t, requireTag(ctx, dst, rolling, prior))
		check(t, p.move(ctx, index))
		p.mode, p.previous, p.tag = "rollback", index, first
		r, err := p.publish(ctx, nil, "")
		check(t, err)
		check(t, p.move(ctx, r.Layout.IndexDigest))
		check(t, requireTag(ctx, dst, rolling, prior))
		check(t, requireTag(ctx, dst, first, prior))
		check(t, requireTag(ctx, dst, second, index))
		t.Logf("restored %s, retained %s, %s and %s", prior, index, r.Summary.Platforms[0].Manifest, r.Summary.Platforms[1].Manifest)
	}
}
