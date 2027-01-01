package maintenance

import (
	"testing"
	"time"
)

func TestMissedRun(t *testing.T) {
	now := time.Date(2027, 1, 4, 18, 40, 0, 0, time.UTC)
	ok := run{Created: now.Add(-9 * time.Hour), Status: "completed", Conclusion: "success", Event: "schedule"}
	for _, tc := range []struct {
		name    string
		modify  func(*run)
		healthy bool
	}{
		{"successful no-op", func(r *run) {}, true},
		{"cancelled", func(r *run) { r.Conclusion = "cancelled" }, false},
		{"previous week", func(r *run) { r.Created = now.AddDate(0, 0, -7) }, false},
		{"incomplete", func(r *run) { r.Status = "in_progress" }, false},
		{"manual dry run", func(r *run) { r.Event = "workflow_dispatch"; r.Title = "Catalog check all" }, false},
		{"manual recovery", func(r *run) { r.Event = "workflow_dispatch"; r.Title = "Catalog publish all" }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ok
			tc.modify(&r)
			if (missed([]run{r}, now) == nil) != tc.healthy {
				t.Fatal(r)
			}
		})
	}
	if missed(nil, now) == nil {
		t.Fatal("missed run undetected")
	}
	failed := ok
	failed.Created = ok.Created.Add(time.Hour)
	failed.Conclusion = "failure"
	if missed([]run{ok, failed}, now) == nil {
		t.Fatal("prior success hid a more recent failure")
	}
	recovered := ok
	recovered.Created = failed.Created.Add(time.Hour)
	recovered.Event = "workflow_dispatch"
	recovered.Title = "Catalog publish all"
	if err := missed([]run{recovered, failed, ok}, now); err != nil {
		t.Fatal(err)
	}
}

func TestDeduplicateIssues(t *testing.T) {
	for _, tc := range []struct{ name, reply, body, method, path string }{
		{"create", "[]", "new", "POST", "issues"},
		{"update", `[{"number":15,"user":{"login":"github-actions[bot]"},"body":"<!-- fewerparts/security -->\nold"}]`, "new", "PATCH", "issues/15"},
		{"close", `[{"number":15,"user":{"login":"github-actions[bot]"},"body":"<!-- fewerparts/security -->\nold"}]`, "", "PATCH", "issues/15"},
		{"do not edit another issue", `[{"number":15,"user":{"login":"maintainer"},"body":"<!-- fewerparts/security -->\nold"}]`, "new", "POST", "issues"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := mockAPI(t, exchange{"GET", "issues?", tc.reply}, exchange{tc.method, tc.path, ""})
			if err := issue(t.Context(), api, "security", "test", tc.body); err != nil {
				t.Fatal(err)
			}
		})
	}
}
