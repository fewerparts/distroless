package verify

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"time"
)

func (r Report) print(out io.Writer, path string) {
	fmt.Fprintf(out, "%s %s %s — %s\n", r.Image, r.Command, r.Status, path)
	for _, p := range r.Platforms {
		fmt.Fprintf(out, "  %s %s\n", p.Platform, p.Manifest)
		for _, name := range slices.Sorted(maps.Keys(p.Checks)) {
			fmt.Fprintf(out, "    %s %s\n", name, p.Checks[name])
		}
		if p.Stats.Paths > 0 && p.Budget.MaxCompressed != 0 {
			fmt.Fprintf(out, "    %d paths, compressed %d/%d (%+d), uncompressed %d/%d (%+d) bytes\n",
				p.Stats.Paths, p.Stats.Compressed, p.Budget.MaxCompressed, p.Changes.Delta.Compressed, p.Stats.Uncompressed, p.Budget.MaxUncompressed, p.Changes.Delta.Uncompressed)
			base := p.Changes.Baseline
			if base == "" {
				base = "initial inventory, size vs reviewed baseline"
			}
			fmt.Fprintf(out, "    %s — %d added, %d modified, %d removed\n", base, p.Changes.Added, p.Changes.Modified, p.Changes.Removed)
			for _, name := range slices.Sorted(maps.Keys(p.Changes.Packages)) {
				fmt.Fprintf(out, "      %s %s\n", name, p.Changes.Packages[name])
			}
			for _, f := range p.Changes.Largest {
				fmt.Fprintf(out, "      %s %s %d -> %d bytes\n", f.Action, f.Path, f.Before, f.After)
			}
		}
		if p.Scan.Trivy != "" {
			fmt.Fprintf(out, "    Trivy %s (DB %s), Syft %s, %s, %d packages, %d findings, %d exclusions, %d exceptions\n",
				p.Scan.Trivy, p.Scan.Database.UpdatedAt.Format(time.RFC3339), p.Scan.Syft, p.Scan.OS, len(p.Scan.Packages), len(p.Scan.Findings), len(p.Scan.Exclusions), len(p.Scan.Exceptions))
			for _, v := range p.Scan.Findings {
				fmt.Fprintf(out, "      %s %s %s %s fixed in %q\n", v.Severity, v.VulnerabilityID, v.PkgName, v.InstalledVersion, v.FixedVersion)
			}
		}
		if p.Runtime != nil {
			fmt.Fprintf(out, "    fixture %s as %d:%d, %d roots, cwd %s\n", p.Runtime.Fixture, p.Runtime.UID, p.Runtime.GID, p.Runtime.TrustedRoots, p.Runtime.WorkingDir)
			for _, name := range slices.Sorted(maps.Keys(p.Runtime.Dynamic)) {
				fmt.Fprintf(out, "    %s fixture %s pass\n", name, p.Runtime.Dynamic[name])
			}
		}
		if os.Getenv("GITHUB_ACTIONS") == "true" {
			data, _ := json.Marshal(p)
			fmt.Fprintf(out, "    PLATFORM %s\n", data)
		}
	}
}
