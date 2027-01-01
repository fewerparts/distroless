package probe

import (
	"fmt"
	"strings"
)

type Result struct {
	Arch         string            `json:"architecture"`
	UID          int               `json:"uid"`
	GID          int               `json:"gid"`
	Home         string            `json:"home"`
	WorkingDir   string            `json:"working_dir"`
	TrustedRoots int               `json:"trusted_roots"`
	Checks       map[string]string `json:"checks"`
}

func (r Result) Validate(arch string) error {
	var failures []string
	if r.Arch != arch || r.UID != 65532 || r.GID != 65532 {
		failures = append(failures, fmt.Sprintf("expected linux/%s 65532:65532, got linux/%s %d:%d", arch, r.Arch, r.UID, r.GID))
	}
	for _, name := range []string{"account", "capabilities", "read_only_root", "tmpfs", "dns", "timezones", "ca_bundle", "tls_trusted", "tls_untrusted"} {
		if r.Checks[name] != "pass" {
			failures = append(failures, fmt.Sprintf("%s: expected pass, got %q", name, r.Checks[name]))
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("runtime: %s", strings.Join(failures, ", "))
	}
	return nil
}
