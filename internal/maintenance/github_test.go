package maintenance

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

type exchange struct {
	method, path string
	response     string
}

func mockAPI(t *testing.T, script ...exchange) call {
	t.Helper()
	t.Cleanup(func() {
		if len(script) != 0 {
			t.Error("unconsumed requests", script)
		}
	})
	return func(_ context.Context, method, path string, body, result any) error {
		t.Helper()
		if len(script) == 0 || script[0].method != method || !strings.Contains(path, script[0].path) {
			t.Fatalf("unexpected %s %s", method, path)
		}
		reply := script[0].response
		script = script[1:]
		if reply == "missing" {
			return notFound
		}
		if result != nil {
			return json.Unmarshal([]byte(reply), result)
		}
		return nil
	}
}

func TestReviewBranch(t *testing.T) {
	var out strings.Builder
	u := update{base: "base", branch: "automation/debian13", locks: map[string][]byte{}}
	var contents []exchange
	for _, a := range arches {
		data, err := os.ReadFile("../../" + lockPath(a))
		if err != nil {
			t.Fatal(err)
		}
		u.locks[a] = data
		contents = append(contents, exchange{"GET", "contents/" + lockPath(a), fmt.Sprintf(`{"content":%q}`, base64.StdEncoding.EncodeToString(data))})
	}
	noPR := exchange{"GET", "pulls?", "[]"}
	existing := exchange{"GET", "pulls?", `[{"number":10,"head":{"sha":"current"},"user":{"login":"maintainer"}}]`}
	current := exchange{"GET", "git/ref/heads", `{"object":{"sha":"current"}}`}
	missing := exchange{"GET", "git/ref/heads", "missing"}
	create := exchange{"POST", "git/refs", ""}
	commit := exchange{"POST", "graphql", `{"data":{"createCommitOnBranch":{"commit":{"oid":"new"}}}}`}
	prior := exchange{"GET", "compare/", `{"status":"ahead","ahead_by":1,"commits":[{"author":{"login":"github-actions[bot]"}}],"files":[{"filename":"packages/trixie/amd64.lock.toml"}]}`}
	cases := []struct {
		name    string
		calls   []exchange
		fail    bool
		message string
	}{
		{"prepare", []exchange{noPR, missing, create, commit}, false, "compare/main...automation/debian13"},
		{"same pending selection", append([]exchange{existing, current, prior}, contents...), false, "pull/10"},
		{"merged branch", []exchange{noPR, current, {"GET", "compare/", `{"status":"behind"}`}, {"PATCH", "git/refs/heads", ""}, commit}, false, "compare/main...automation/debian13"},
		{"atomic head conflict", []exchange{noPR, missing, create, {"POST", "graphql", `{"errors":[{}]}`}}, true, ""},
		{"stale PR", []exchange{{"GET", "pulls?", `[{"number":12,"head":{"sha":"old"}}]`}, current}, true, ""},
		{"diverged", []exchange{existing, current, {"GET", "compare/", `{"status":"diverged","ahead_by":1,"commits":[{"author":{"login":"github-actions[bot]"}}]}`}}, true, ""},
		{"human branch", []exchange{existing, current, {"GET", "compare/", `{"status":"ahead","ahead_by":1,"commits":[{"author":{"login":"human"}}]}`}}, true, ""},
		{"foreign paths", []exchange{existing, current, {"GET", "compare/", `{"status":"ahead","ahead_by":1,"commits":[{"author":{"login":"github-actions[bot]"}}],"files":[{"filename":"policy/catalog.toml"}]}`}}, true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out.Reset()
			u.api = mockAPI(t, tc.calls...)
			err := u.publish(t.Context(), &out)
			if (err != nil) != tc.fail || !strings.Contains(out.String(), tc.message) {
				t.Fatal(err, out.String())
			}
		})
	}
	t.Run("update same PR", func(t *testing.T) {
		data, err := os.ReadFile("../../tests/release/previous/amd64.lock.toml")
		if err != nil {
			t.Fatal(err)
		}
		old := contents[0]
		old.response = fmt.Sprintf(`{"content":%q}`, base64.StdEncoding.EncodeToString(data))
		u.api = mockAPI(t, existing, current, prior, old, contents[1], commit)
		if err := u.publish(t.Context(), &out); err != nil {
			t.Fatal(err)
		}
	})
}

func TestAtomicLockCommit(t *testing.T) {
	locks := map[string][]byte{"amd64": []byte("first lock"), "arm64": []byte("second lock")}
	for _, name := range []string{"automation/debian13", "automation/debian13-security"} {
		u := update{branch: name, locks: locks}
		calls := 0
		u.api = func(_ context.Context, method, path string, body, result any) error {
			calls++
			if method != "POST" || path != "graphql" {
				t.Fatal(method, path)
			}
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			var request struct {
				Variables struct {
					Input struct {
						Branch          struct{ RepositoryNameWithOwner, BranchName string }
						ExpectedHeadOid string
						FileChanges     struct {
							Additions []struct{ Path, Contents string }
						}
					}
				}
			}
			if err := json.Unmarshal(b, &request); err != nil {
				t.Fatal(err)
			}
			input := request.Variables.Input
			if input.Branch.RepositoryNameWithOwner != repo || input.Branch.BranchName != name || input.ExpectedHeadOid != "reviewed" || len(input.FileChanges.Additions) != 2 {
				t.Fatal(string(b))
			}
			for i, file := range input.FileChanges.Additions {
				if file.Path != lockPath(arches[i]) || file.Contents != base64.StdEncoding.EncodeToString(locks[arches[i]]) {
					t.Fatal(file)
				}
			}
			return json.Unmarshal([]byte(`{"data":{"createCommitOnBranch":{"commit":{"oid":"new"}}}}`), result)
		}
		if err := u.commit(t.Context(), "reviewed"); err != nil || calls != 1 {
			t.Fatal(err, calls)
		}
	}
}
