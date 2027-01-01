package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/opencontainers/go-digest"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/errcode"
	"oras.land/oras-go/v2/registry/remote/retry"

	"github.com/fewerparts/distroless/internal/engine"
	"github.com/fewerparts/distroless/internal/oci"
	"github.com/fewerparts/distroless/internal/probe"
)

const project = "fewerparts/distroless"
const registryPrefix = "ghcr.io/fewerparts/"

func trusted() error {
	event := os.Getenv("GITHUB_EVENT_NAME")
	workflow := "https://github.com/" + os.Getenv("GITHUB_WORKFLOW_REF")
	manual := event == "workflow_dispatch" && workflow == identity
	catalog := catalogRun() && (event == "workflow_dispatch" || event == "schedule")
	if os.Getenv("GITHUB_ACTIONS") != "true" || !(manual || catalog) ||
		os.Getenv("GITHUB_REPOSITORY") != project || os.Getenv("GITHUB_REF") != "refs/heads/main" ||
		!commitID.MatchString(os.Getenv("GITHUB_SHA")) || os.Getenv("GITHUB_TOKEN") == "" || os.Getenv("GITHUB_ACTOR") == "" {
		return errors.New("requires a trusted release workflow on main")
	}
	return nil
}

func api(ctx context.Context, path string, result any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/"+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+os.Getenv("GITHUB_TOKEN"))
	req.Header.Set("Accept", "application/vnd.github+json")
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errdef.ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub %s: %s", path, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(result)
}

func head(ctx context.Context, commit string) error {
	var ref struct{ Object struct{ SHA string } }
	if err := api(ctx, "repos/"+project+"/git/ref/heads/main", &ref); err != nil {
		return err
	}
	if ref.Object.SHA != commit {
		return fmt.Errorf("main has moved from %s to %s", commit, ref.Object.SHA)
	}
	return nil
}

func private(ctx context.Context, name string, create bool) error {
	_, err := packageExists(ctx, name, false, create)
	return err
}

func packageExists(ctx context.Context, name string, public, allowMissing bool) (bool, error) {
	var pkg struct {
		Visibility string
		Name       string
		Repository struct {
			FullName string `json:"full_name"`
		}
	}
	err := api(ctx, "orgs/fewerparts/packages/container/"+name, &pkg)
	if allowMissing && !public && errors.Is(err, errdef.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check package %s: %w", name, err)
	}
	want := "private"
	if public {
		want = "public"
	}
	if pkg.Visibility != want || pkg.Name != name || pkg.Repository.FullName != project {
		return false, fmt.Errorf("refusing package %s: expected a %s package linked to %s", name, want, project)
	}
	return true, nil
}

func connect(name string, authenticated bool) (*remote.Repository, error) {
	repo, err := remote.NewRepository(registryPrefix + name)
	if err != nil {
		return nil, err
	}
	c := &auth.Client{Client: retry.DefaultClient, Cache: auth.NewCache()}
	if authenticated {
		c.Credential = auth.StaticCredential("ghcr.io", auth.Credential{Username: os.Getenv("GITHUB_ACTOR"), Password: os.Getenv("GITHUB_TOKEN")})
	}
	// GHCR rejects manifest DELETE, and rehearsals retain earlier evidence.
	repo.SkipReferrersGC = true
	repo.Client = c
	return repo, nil
}

func denied(err error) bool {
	var remoteErr *errcode.ErrorResponse
	return errors.Is(err, errdef.ErrNotFound) || (errors.As(err, &remoteErr) && (remoteErr.StatusCode == 401 || remoteErr.StatusCode == 403))
}

func anonymous(ctx context.Context, name string, refs ...string) error {
	repo, err := connect(name, false)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if _, body, err := repo.FetchReference(ctx, ref); err == nil {
			body.Close()
			return fmt.Errorf("anonymous access succeeded for %s %s", name, ref)
		} else if !denied(err) {
			return fmt.Errorf("inconclusive anonymous check: %w", err)
		}
	}
	return nil
}

func pull(ctx context.Context, name string, r receipt, arch string, checkRolling, public bool) error {
	d := r.Layout.IndexDigest
	refs := []string{r.statement.Tag, d.String()}
	if checkRolling {
		refs = append(refs, rolling)
	}
	repo, err := connect(name, !public)
	if err != nil {
		return err
	}
	docker, err := engine.Open(ctx)
	if err != nil {
		return err
	}
	defer docker.Close()
	if !public {
		if _, err := docker.Run(ctx, strings.NewReader(os.Getenv("GITHUB_TOKEN")), "login", "ghcr.io", "--username", os.Getenv("GITHUB_ACTOR"), "--password-stdin"); err != nil {
			return err
		}
	}
	img, err := selectImage(r, arch)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if err := requireTag(ctx, repo, ref, d); err != nil {
			return err
		}
		sep := ":"
		if ref == d.String() {
			sep = "@"
		}
		target := registryPrefix + name + sep + ref
		if _, err := docker.Run(ctx, nil, "pull", "--platform", "linux/"+arch, target); err != nil {
			return err
		}
		raw, err := docker.Run(ctx, nil, "image", "inspect", target)
		if err != nil {
			return err
		}
		if err := probe.CheckLoaded(raw, img); err != nil {
			return err
		}
		if err := requireTag(ctx, repo, ref, d); err != nil {
			return err
		}
		fmt.Printf("pulled %s: linux/%s manifest %s config %s\n", target, arch, img.Descriptor.Digest, img.Manifest.Config.Digest)
	}
	if err := requireTag(ctx, repo, img.Descriptor.Digest.String(), img.Descriptor.Digest); err != nil {
		return err
	}
	if !public {
		if err := anonymous(ctx, name, append(refs, proofTag(d), img.Descriptor.Digest.String())...); err != nil {
			return err
		}
	}
	_, err = probe.TestImage(ctx, r.Layout, img, r.statement.Image)
	return err
}

func selectImage(r receipt, arch string) (oci.Image, error) {
	for _, img := range r.Images {
		if img.Config.Architecture == arch {
			return img, nil
		}
	}
	return oci.Image{}, fmt.Errorf("no linux/%s manifest", arch)
}

func reportSize(ctx context.Context, repo repository, r receipt) error {
	index := descriptor(r.Layout)
	proof, err := repo.Resolve(ctx, proofTag(index.Digest))
	if err != nil {
		return err
	}
	seen := map[digest.Digest]bool{}
	var total int64
	for d, b := range r.Layout.Blobs {
		total += int64(len(b))
		seen[d] = true
	}
	for _, b := range r.files {
		d := digest.FromBytes(b)
		if !seen[d] {
			total += int64(len(b))
			seen[d] = true
		}
	}
	total += proof.Size + index.Size
	return summary("**%s %s**  \nIndex `%s`  \namd64 `%s`  \narm64 `%s`  \nEvidence `%s`  \nUnique OCI bytes in this release %d\n",
		r.statement.Image, r.statement.Tag, index.Digest, r.Summary.Platforms[0].Manifest, r.Summary.Platforms[1].Manifest, proof.Digest, total)
}

func summary(format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	fmt.Print(msg)
	return appendFile("GITHUB_STEP_SUMMARY", msg)
}

func appendFile(variable, data string) error {
	f, err := os.OpenFile(os.Getenv(variable), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString(data)
	return errors.Join(err, f.Close())
}
