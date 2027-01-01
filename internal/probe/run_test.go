package probe

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/opencontainers/go-digest"

	"github.com/fewerparts/distroless/internal/oci"
)

func TestLoadedImageAndNativePlatform(t *testing.T) {
	var img oci.Image
	img.Config.OS = "linux"
	img.Config.Architecture = "arm64"
	img.Config.Config.User = "65532:65532"
	img.Manifest.Config.Digest = digest.FromString("expected config")
	img.Descriptor.Digest = digest.FromString("expected manifest")
	img.Config.RootFS.DiffIDs = []digest.Digest{digest.FromString("expected layer")}
	data := fmt.Sprintf(`[{"Id":%q,"Os":"linux","Architecture":"arm64","RootFS":{"Layers":[%q]},"Config":{"User":"65532:65532"}}]`,
		img.Manifest.Config.Digest, img.Config.RootFS.DiffIDs[0])
	if err := CheckLoaded([]byte(data), img); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"65532:65532", "arm64", img.Manifest.Config.Digest.String(), img.Config.RootFS.DiffIDs[0].String()} {
		if err := CheckLoaded([]byte(strings.Replace(data, part, "changed", 1)), img); err == nil {
			t.Errorf("accepted changed %s", part)
		}
	}
	if runtime.GOARCH == "arm64" {
		img.Config.Architecture = "amd64"
	}
	if _, err := TestImage(context.Background(), nil, img, "static"); err == nil || !strings.Contains(err.Error(), "native") {
		t.Fatalf("expected native error, got %v", err)
	}
}

func TestRequireEveryCheck(t *testing.T) {
	r := Result{Arch: "amd64", UID: 65532, GID: 65532, Checks: map[string]string{
		"account": "pass", "capabilities": "pass", "read_only_root": "pass", "tmpfs": "pass", "dns": "pass",
		"timezones": "pass", "ca_bundle": "pass", "tls_trusted": "pass", "tls_untrusted": "pass",
	}}
	if err := r.Validate(r.Arch); err != nil {
		t.Fatal(err)
	}
	r.UID = 0
	if err := r.Validate(r.Arch); err == nil {
		t.Fatal("accepted root")
	}
	r.UID = 65532
	delete(r.Checks, "tls_untrusted")
	if err := r.Validate(r.Arch); err == nil || !strings.Contains(err.Error(), "tls_untrusted") {
		t.Fatalf("expected TLS check failure, got %v", err)
	}
}

func TestDynamicRequirements(t *testing.T) {
	r := Run{Dynamic: map[string]digest.Digest{}, Result: Result{Arch: "arm64", UID: 65532, GID: 65532, Checks: map[string]string{}}}
	for _, name := range []string{"account", "capabilities", "read_only_root", "tmpfs", "dns", "timezones", "ca_bundle", "tls_trusted", "tls_untrusted", "loader", "c", "cgo", "openssl", "compression", "c++", "openmp"} {
		r.Checks[name] = "pass"
	}
	for _, name := range programs("cc") {
		r.Dynamic[name] = digest.FromString(name)
	}
	if err := r.ValidateFor("cc", "arm64"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cgo", "loader", "openssl", "compression", "c++", "openmp"} {
		r.Checks[name] = "fail"
		if err := r.ValidateFor("cc", "arm64"); err == nil {
			t.Fatal("accepted missing check", name)
		}
		r.Checks[name] = "pass"
	}
	delete(r.Dynamic, "c++")
	if err := r.ValidateFor("cc", "arm64"); err == nil {
		t.Fatal("accepted missing C++ fixture")
	}
	if err := r.ValidateFor("base", "arm64"); err != nil {
		t.Fatal(err)
	}
	if err := interpreter([]byte("script"), "arm64"); err == nil {
		t.Fatal("accepted non-ELF fixture")
	}
}
