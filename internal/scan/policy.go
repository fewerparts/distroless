package scan

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

type Exception struct {
	Image   string `toml:"image"`
	Package string `toml:"package"`
	Version string `toml:"version"`
	ID      string `toml:"id"`
	Reason  string `toml:"reason"`
	Review  string `toml:"review"`
	Expires string `toml:"expires"`
}

type Policy struct {
	Format      int         `toml:"format"`
	MaxAgeHours int         `toml:"max_database_age_hours"`
	Block       []string    `toml:"block"`
	Exceptions  []Exception `toml:"exception"`
}

var reviewURL = regexp.MustCompile(`^https://github\.com/fewerparts/distroless/pull/[1-9][0-9]*$`)

var ErrBlocked = errors.New("blocked by vulnerability policy")

func LoadPolicy(path string, now time.Time) (Policy, error) {
	var p Policy
	meta, err := toml.DecodeFile(path, &p)
	if err != nil {
		return p, err
	}
	if len(meta.Undecoded()) != 0 || p.Format != 1 || p.MaxAgeHours <= 0 || p.MaxAgeHours > 48 || !slices.Equal(p.Block, []string{"CRITICAL", "HIGH_WITH_FIX"}) {
		return p, fmt.Errorf("%s: invalid vulnerability policy, unknown keys %v", path, meta.Undecoded())
	}
	seen := map[[4]string]bool{}
	for _, e := range p.Exceptions {
		expires, err := time.Parse(time.RFC3339, e.Expires)
		key := [4]string{e.Image, e.Package, e.Version, e.ID}
		if err != nil || !expires.After(now) || seen[key] || strings.TrimSpace(e.Reason) == "" || !reviewURL.MatchString(e.Review) || slices.Contains(key[:], "") {
			return p, fmt.Errorf("expired, duplicate or incomplete exception for %s %s %s %s", e.Image, e.Package, e.Version, e.ID)
		}
		seen[key] = true
	}
	return p, nil
}

func (p Policy) Evaluate(image string, r Result, now time.Time, fresh bool) ([]string, error) {
	var blocked []string
	allowed := []string{}
	if len(r.Packages) == 0 || len(r.Exclusions) > 0 || r.Database.UpdatedAt.IsZero() || r.Database.UpdatedAt.After(now.Add(5*time.Minute)) {
		return nil, fmt.Errorf("missing scanner coverage or invalid database time for %s", image)
	}
	if fresh && now.Sub(r.Database.UpdatedAt) > time.Duration(p.MaxAgeHours)*time.Hour {
		return nil, fmt.Errorf("Trivy DB updated %s exceeds %dh release limit", r.Database.UpdatedAt, p.MaxAgeHours)
	}
	for _, v := range r.Findings {
		if v.VulnerabilityID == "" || v.PkgName == "" || v.InstalledVersion == "" || !slices.Contains([]string{"CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN", "NEGLIGIBLE"}, v.Severity) {
			return nil, fmt.Errorf("incomplete vulnerability finding for %q", v.PkgName)
		}
		if v.Severity != "CRITICAL" && !(v.Severity == "HIGH" && strings.TrimSpace(v.FixedVersion) != "") {
			continue
		}
		key := fmt.Sprintf("%s %s %s %s", v.Severity, v.VulnerabilityID, v.PkgName, v.InstalledVersion)
		i := slices.IndexFunc(p.Exceptions, func(e Exception) bool {
			return e.Image == image && e.Package == v.PkgName && e.Version == v.InstalledVersion && e.ID == v.VulnerabilityID
		})
		if i < 0 {
			blocked = append(blocked, key)
			continue
		}
		e := p.Exceptions[i]
		expiry, err := time.Parse(time.RFC3339, e.Expires)
		if err != nil || !expiry.After(now) {
			return nil, fmt.Errorf("expired exception for %s", key)
		}
		allowed = append(allowed, fmt.Sprintf("%s until %s (%s) %s", key, e.Expires, e.Review, e.Reason))
	}
	if len(blocked) > 0 {
		return allowed, fmt.Errorf("%w: %s", ErrBlocked, strings.Join(blocked, ", "))
	}
	return allowed, nil
}
