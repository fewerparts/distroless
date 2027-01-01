package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/oci"
	"github.com/fewerparts/distroless/internal/scan"
	"github.com/fewerparts/distroless/internal/tool"
	"github.com/fewerparts/distroless/internal/verify"
)

const identity = oci.Source + "/.github/workflows/rehearse.yml@refs/heads/main"
const issuer = "https://token.actions.githubusercontent.com"

type signatures interface {
	sign(context.Context, []byte) ([]byte, error)
	verify(context.Context, []byte, []byte) error
}

type cosign struct{ binary string }

func cosignArtifact(osName, arch string) tool.Artifact {
	pin := map[string]struct {
		size int64
		sha  string
	}{
		"linux/amd64":  {147611357, "51c91de4d1a42872db0067b48518175e8cb08f6c1d53c21bdc8cb1c552f53afe"},
		"linux/arm64":  {138265318, "c84ae4e7cf6e53144927a255cc74f160d737d916332d2e78eec681ec33b90977"},
		"darwin/arm64": {100220306, "b631fe3891235e5359c0564b789b958862b36cb16ef476954caac7e57c150522"},
		"darwin/amd64": {107200211, "95e7b4de8ede9874d7e3550e80ba792341490fa6ad33b8dd704dec9fa86943b6"},
	}[osName+"/"+arch]
	return tool.Artifact{Release: "sigstore/cosign/releases/download/v3.1.7", Filename: "cosign-" + osName + "-" + arch, Size: pin.size, SHA256: pin.sha}
}

func install(ctx context.Context, dir string) (cosign, error) {
	data, err := cosignArtifact(runtime.GOOS, runtime.GOARCH).Read(ctx, false)
	if err != nil {
		return cosign{}, err
	}
	path := filepath.Join(dir, "cosign")
	return cosign{path}, os.WriteFile(path, data, 0o700)
}

func (s cosign) run(ctx context.Context, input, bundle []byte, args ...string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "distroless-sign-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	subject := filepath.Join(dir, "subject")
	receipt := filepath.Join(dir, "bundle.json")
	if err := os.WriteFile(subject, input, 0o600); err != nil {
		return nil, err
	}
	if bundle != nil {
		if err := os.WriteFile(receipt, bundle, 0o600); err != nil {
			return nil, err
		}
	}
	cmd := exec.CommandContext(ctx, s.binary, append(args, "--bundle", receipt, subject)...)
	cmd.Dir = dir
	for _, name := range []string{"PATH", "HOME", "ACTIONS_ID_TOKEN_REQUEST_URL", "ACTIONS_ID_TOKEN_REQUEST_TOKEN", "GITHUB_ACTIONS"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	cmd.Env = append(cmd.Env, "COSIGN_PASSWORD=")
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("cosign %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return os.ReadFile(receipt)
}

func (s cosign) sign(ctx context.Context, input []byte) ([]byte, error) {
	if os.Getenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN") == "" || trusted() != nil {
		return nil, errors.New("signing requires the trusted main workflow and GitHub OIDC")
	}
	return s.run(ctx, input, nil, "sign-blob", "--yes")
}

func (s cosign) verify(ctx context.Context, input, bundle []byte) error {
	if len(bundle) == 0 {
		return errors.New("missing Sigstore bundle")
	}
	_, err := s.run(ctx, input, bundle, "verify-blob", "--certificate-identity", identity, "--certificate-oidc-issuer", issuer)
	return err
}

type statement struct {
	Format      int                      `json:"format"`
	Image       string                   `json:"image"`
	Source      string                   `json:"source"`
	Commit      string                   `json:"commit"`
	Tag         string                   `json:"tag"`
	Index       digest.Digest            `json:"index"`
	Files       map[string]digest.Digest `json:"files"`
	Destination string                   `json:"destination,omitempty"`
	Inputs      digest.Digest            `json:"inputs,omitempty"`
	Sources     []debian.Source          `json:"sources,omitempty"`
}

var commitID = regexp.MustCompile(`^[a-f0-9]{40}([a-f0-9]{24})?$`)

func (s statement) payloads(l *oci.Layout, catalog []byte) (Files, error) {
	if (s.Format != 1 && s.Format != 2) || s.Source != oci.Source || !commitID.MatchString(s.Commit) || s.Index != l.IndexDigest || len(l.Index.Manifests) != 4 {
		return nil, errors.New("invalid signed index or source")
	}
	raw, err := json.Marshal(l.Index)
	if err != nil {
		return nil, err
	}
	if digest.FromBytes(raw) != s.Index {
		return nil, errors.New("index bytes changed")
	}
	inputs := Files{"index": raw, "release": catalog}
	for i, arch := range architectures {
		d := l.Index.Manifests[2*i]
		if d.Platform == nil || d.Platform.OS != "linux" || d.Platform.Architecture != arch || digest.FromBytes(l.Blobs[d.Digest]) != d.Digest {
			return nil, fmt.Errorf("invalid manifest for linux/%s", arch)
		}
		inputs[arch] = l.Blobs[d.Digest]
	}
	return inputs, nil
}

type checks struct {
	image       string
	policy      scan.Policy
	budgets     map[string]verify.Budget
	signer      signatures
	destination string
	fingerprint digest.Digest
	sources     []debian.Source
}

func (v checks) seal(ctx context.Context, c *candidate.Candidate, files Files, commit, tag string) (Files, error) {
	if c.Summary.Image != v.image {
		return nil, errors.New("candidate name mismatch")
	}
	if err := gate(c, files, v.policy, v.budgets, time.Now(), true); err != nil {
		return nil, err
	}
	s := statement{Format: 1, Image: v.image, Source: oci.Source, Commit: commit, Tag: tag, Index: c.Layout.IndexDigest, Files: map[string]digest.Digest{}}
	if v.destination != "" {
		s.Format = 2
		s.Destination, s.Inputs, s.Sources = v.destination, v.fingerprint, v.sources
		if err := v.checkCatalog(s, c, files, true); err != nil {
			return nil, err
		}
	}
	signed := maps.Clone(files)
	for name, data := range files {
		s.Files[name] = digest.FromBytes(data)
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	signed["release.json"] = raw
	payloads, err := s.payloads(c.Layout, raw)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(payloads)) {
		bundle, err := v.signer.sign(ctx, payloads[name])
		if err != nil {
			return nil, fmt.Errorf("sign %s: %w", name, err)
		}
		signed[name+".sigstore.json"] = bundle
	}
	return signed, nil
}

func (v checks) validate(ctx context.Context, l *oci.Layout, signed Files, tag, commit string, fresh bool) (*candidate.Candidate, error) {
	var s statement
	raw := signed["release.json"]
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	if s.Image != v.image || (tag != "" && s.Tag != tag) || (commit != "" && s.Commit != commit) || len(s.Files) != 8 || len(signed) != 13 {
		return nil, fmt.Errorf("expected complete evidence for %s %s at commit %s", v.image, tag, commit)
	}
	payloads, err := s.payloads(l, raw)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(payloads)) {
		if err := v.signer.verify(ctx, payloads[name], signed[name+".sigstore.json"]); err != nil {
			return nil, fmt.Errorf("verify %s: %w", name, err)
		}
	}
	files := Files{}
	for name, want := range s.Files {
		data, ok := signed[name]
		if !ok || digest.FromBytes(data) != want {
			return nil, fmt.Errorf("missing or altered %s", name)
		}
		files[name] = data
	}
	archive, err := l.Tar()
	if err != nil {
		return nil, err
	}
	c, err := replay(archive, files)
	if err != nil {
		return nil, err
	}
	if c.Summary.Image != v.image {
		return nil, errors.New("wrong image in signed evidence")
	}
	if err := gate(c, files, v.policy, v.budgets, time.Now(), fresh); err != nil {
		return nil, err
	}
	if err := v.checkCatalog(s, c, files, fresh); err != nil {
		return nil, err
	}
	return c, nil
}
