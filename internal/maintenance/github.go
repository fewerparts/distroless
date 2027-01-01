package maintenance

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fewerparts/distroless/internal/debian"
)

const repo = "fewerparts/distroless"
const apiRoot = "repos/" + repo + "/"
const link = "https://github.com/" + repo
const bot = "github-actions[bot]"

var notFound = errors.New("GitHub object not found")

type call func(context.Context, string, string, any, any) error

func github(ctx context.Context, method, path string, data, reply any) error {
	if !strings.HasPrefix(path, apiRoot) && path != "graphql" {
		return errors.New("unexpected GitHub endpoint")
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if data == nil {
		raw = nil
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://api.github.com/"+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+os.Getenv("GITHUB_TOKEN"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/vnd.github+json")
	client := http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return notFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s", method, path, resp.Status)
	}
	if reply == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(reply)
}

type update struct {
	api                       call
	base, branch, title, body string
	locks                     map[string][]byte
}

func ProposePR(ctx context.Context, dir string, urgent, create bool, out io.Writer) error {
	u := update{api: github, base: os.Getenv("GITHUB_SHA"), branch: "automation/debian13", title: "Update Debian 13 packages", locks: map[string][]byte{}}
	if urgent {
		u.branch += "-security"
		u.title = "Urgent Debian 13 security update"
	}
	body, err := os.ReadFile(filepath.Join(dir, "review.md"))
	if err != nil {
		return err
	}
	if len(body) > 60000 {
		return errors.New("update summary exceeds PR limit")
	}
	u.body = string(body)
	changed := false
	for _, arch := range arches {
		b, err := os.ReadFile(filepath.Join(dir, arch+".lock.toml"))
		if err != nil {
			return err
		}
		original, err := os.ReadFile(lockPath(arch))
		if err != nil {
			return err
		}
		same, err := debian.SamePackages(arch, original, b)
		if err != nil {
			return err
		}
		changed = changed || !same
		u.locks[arch] = b
	}
	if !changed {
		return errors.New("empty update")
	}
	return u.publish(ctx, create, out)
}

func (u update) publish(ctx context.Context, create bool, out io.Writer) error {
	var pulls []struct {
		Number int
		User   struct{ Login string }
		Head   struct{ SHA string }
	}
	err := u.api(ctx, "GET", apiRoot+"pulls?state=open&base=main&head=fewerparts:"+u.branch, nil, &pulls)
	if err != nil {
		return err
	}
	if len(pulls) > 1 {
		return errors.New("multiple pull requests for update branch, review manually")
	}
	if len(pulls) == 1 && pulls[0].User.Login != bot {
		fmt.Fprintf(out, "Maintainer review pending at %s/pull/%d. Leaving this PR and branch untouched.\n", link, pulls[0].Number)
		return nil
	}
	head, changed, err := u.branchHead(ctx)
	if err != nil {
		return err
	}
	if len(pulls) == 1 && head != pulls[0].Head.SHA {
		return errors.New("PR head changed during update")
	}
	if changed {
		if err := u.commit(ctx, head); err != nil {
			return err
		}
	} else if len(pulls) == 1 {
		fmt.Fprintf(out, "Update already proposed in %s/pull/%d\n", link, pulls[0].Number)
		return nil
	}
	if !create {
		fmt.Fprintf(out, "Review the prepared branch and open a PR at %s/compare/main...%s?expand=1\n", link, u.branch)
		return nil
	}
	if len(pulls) == 1 {
		number := pulls[0].Number
		if err := u.api(ctx, "PATCH", fmt.Sprintf("%spulls/%d", apiRoot, number), map[string]string{"body": u.body}, nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "Updated %s/pull/%d\n", link, number)
		return nil
	}
	var opened struct {
		HTML string `json:"html_url"`
	}
	if err := u.api(ctx, "POST", apiRoot+"pulls", map[string]string{"title": u.title, "head": u.branch, "base": "main", "body": u.body}, &opened); err != nil {
		return fmt.Errorf("open PR manually at %s/compare/main...%s?expand=1: %w", link, u.branch, err)
	}
	fmt.Fprintln(out, "Opened", opened.HTML)
	return nil
}

func (u update) branchHead(ctx context.Context) (string, bool, error) {
	var ref struct{ Object struct{ SHA string } }
	err := u.api(ctx, "GET", apiRoot+"git/ref/heads/"+u.branch, nil, &ref)
	if errors.Is(err, notFound) {
		return u.base, true, u.api(ctx, "POST", apiRoot+"git/refs", map[string]string{"ref": "refs/heads/" + u.branch, "sha": u.base}, nil)
	}
	if err != nil {
		return "", false, err
	}
	head := ref.Object.SHA
	if head == u.base {
		return head, true, nil
	}
	var diff struct {
		Status  string
		Files   []struct{ Filename string }
		Commits []struct{ Author struct{ Login string } }
		Ahead   int `json:"ahead_by"`
	}
	if err := u.api(ctx, "GET", apiRoot+"compare/"+u.base+"..."+head, nil, &diff); err != nil {
		return "", false, err
	}
	if diff.Status == "behind" {
		err := u.api(ctx, "PATCH", apiRoot+"git/refs/heads/"+u.branch, map[string]any{"sha": u.base, "force": false}, nil)
		return u.base, true, err
	}
	if diff.Status != "ahead" || diff.Ahead != len(diff.Commits) || diff.Ahead == 0 || len(diff.Files) > 2 {
		return "", false, errors.New("unexpected update branch history")
	}
	for _, commit := range diff.Commits {
		if commit.Author.Login != bot {
			return "", false, errors.New("update branch includes another author's changes")
		}
	}
	for _, file := range diff.Files {
		if !slices.Contains([]string{lockPath("amd64"), lockPath("arm64")}, file.Filename) {
			return "", false, errors.New("update branch changed files outside the locks")
		}
	}
	changed := false
	for _, arch := range arches {
		var f struct{ Content string }
		if err := u.api(ctx, "GET", apiRoot+"contents/"+lockPath(arch)+"?ref="+head, nil, &f); err != nil {
			return "", false, err
		}
		b, err := base64.StdEncoding.DecodeString(f.Content)
		if err != nil {
			return "", false, err
		}
		same, err := debian.SamePackages(arch, b, u.locks[arch])
		if err != nil {
			return "", false, err
		}
		changed = changed || !same
	}
	return head, changed, nil
}

func (u update) commit(ctx context.Context, head string) error {
	var additions []map[string]string
	for _, arch := range arches {
		additions = append(additions, map[string]string{"path": lockPath(arch), "contents": base64.StdEncoding.EncodeToString(u.locks[arch])})
	}
	input := map[string]any{
		"branch":          map[string]string{"repositoryNameWithOwner": repo, "branchName": u.branch},
		"expectedHeadOid": head,
		"message":         map[string]string{"headline": u.title},
		"fileChanges":     map[string]any{"additions": additions},
	}
	var resp struct {
		Errors []json.RawMessage
		Data   struct {
			CreateCommitOnBranch struct{ Commit struct{ OID string } }
		}
	}
	const query = `mutation($input: CreateCommitOnBranchInput!){ createCommitOnBranch(input: $input) { commit { oid } } }`
	if err := u.api(ctx, "POST", "graphql", map[string]any{"query": query, "variables": map[string]any{"input": input}}, &resp); err != nil {
		return err
	}
	if len(resp.Errors) != 0 || resp.Data.CreateCommitOnBranch.Commit.OID == "" {
		return errors.New("GitHub refused the atomic update, inspect the branch before retrying")
	}
	return nil
}
