package release

import (
	"os"
	"os/exec"
	"testing"
)

func TestRetainRegistryHistory(t *testing.T) {
	for _, auth := range []bool{false, true} {
		repo, err := connect("distroless-rehearsal-static-candidates", auth)
		if err != nil {
			t.Fatal(err)
		}
		if !repo.SkipReferrersGC {
			t.Fatal("rehearsals must not delete registry objects")
		}
	}
}

func TestCosignInstallation(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Skip("download the native Cosign binary in CI")
	}
	t.Chdir("../..")
	s, err := install(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), s.binary, "version").CombinedOutput(); err != nil {
		t.Fatalf("cosign version: %v: %s", err, out)
	}
}
