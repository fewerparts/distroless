package scan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReleasePolicy(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	p, err := LoadPolicy("../../policy/vulnerabilities.toml", now)
	if err != nil {
		t.Fatal(err)
	}
	result := Result{Database: Database{UpdatedAt: now}, Packages: []Package{{Name: "libc6", Version: "1"}}}
	for _, tc := range []struct {
		severity, fix string
		block         bool
	}{
		{"CRITICAL", "", true}, {"CRITICAL", "2", true}, {"HIGH", "2", true}, {"HIGH", "", false}, {"MEDIUM", "2", false}, {"UNKNOWN", "", false}, {"", "", true},
	} {
		result.Findings = []Finding{{"CVE-test", "libc6", "1", tc.fix, tc.severity}}
		if _, err := p.Evaluate("static", result, now, true); (err != nil) != tc.block {
			t.Errorf("%+v: %v", tc, err)
		}
	}
	result.Findings = nil
	result.Database.UpdatedAt = now.Add(-49 * time.Hour)
	if _, err := p.Evaluate("static", result, now, true); err == nil {
		t.Error("stale database approved for new release")
	}
	if _, err := p.Evaluate("static", result, now, false); err != nil {
		t.Error("cannot replay historical report", err)
	}
	result.Database.UpdatedAt = now.Add(time.Hour)
	if _, err := p.Evaluate("static", result, now, false); err == nil {
		t.Error("accepted future database")
	}
	result.Database.UpdatedAt = now
	result.Packages = nil
	if _, err := p.Evaluate("static", result, now, true); err == nil {
		t.Error("accepted empty scan")
	}
}

func TestPolicyExceptions(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	base := `format = 1
max_database_age_hours = 48
block = ["CRITICAL", "HIGH_WITH_FIX"]
`
	exception := `
[[exception]]
image = "base"
package = "libc6"
version = "1"
id = "CVE-test"
reason = "The affected component is excluded."
review = "https://github.com/fewerparts/distroless/pull/7"
expires = "2027-01-04T00:00:00Z"
`
	path := filepath.Join(t.TempDir(), "policy.toml")
	load := func(data string) (Policy, error) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		return LoadPolicy(path, now)
	}
	p, err := load(base + exception)
	if err != nil {
		t.Fatal(err)
	}
	result := Result{Database: Database{UpdatedAt: now}, Packages: []Package{{Name: "libc6", Version: "1"}}, Findings: []Finding{{"CVE-test", "libc6", "1", "", "CRITICAL"}}}
	if got, err := p.Evaluate("base", result, now, true); err != nil || len(got) != 1 {
		t.Fatalf("missing exception: %v %v", got, err)
	}
	if _, err := p.Evaluate("cc", result, now, true); err == nil {
		t.Error("wrong image accepted")
	}
	if _, err := p.Evaluate("base", result, now.Add(4*24*time.Hour), false); err == nil {
		t.Error("accepted expired exception")
	}
	result.Findings[0].InstalledVersion = "2"
	if _, err := p.Evaluate("base", result, now, true); err == nil {
		t.Error("wrong version accepted")
	}
	for _, bad := range []string{base + exception + exception, base + "skip = true", strings.Replace(base, "48", "0", 1), strings.Replace(base, "CRITICAL", "LOW", 1),
		base + strings.Replace(exception, "2027", "2026", 1), base + strings.Replace(exception, "/pull/7", "/issues/7", 1), base + strings.Replace(exception, "reason", "note", 1)} {
		if _, err := load(bad); err == nil {
			t.Errorf("accepted invalid policy %q", bad)
		}
	}
}
