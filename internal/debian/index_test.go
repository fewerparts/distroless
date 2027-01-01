package debian

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/fewerparts/distroless/internal/recipe"
)

func packageRecord(name, version, arch, fields string) string {
	return fmt.Sprintf("Package: %s\nVersion: %s\nArchitecture: %s\nFilename: pool/main/t/test/test.deb\nSize: 123\nSHA256: %s\n%s\n",
		name, version, arch, digest([]byte(version)), fields)
}

func TestResolveCandidates(t *testing.T) {
	selected := selection{"test": {}, "common": {}}
	main := packageRecord("test", "9.0", "amd64", "") + packageRecord("common", "2.0", "all", "") + packageRecord("ignored", "2.0", "amd64", "")
	updates := packageRecord("test", "1:1.0~rc1", "amd64", "")
	security := packageRecord("test", "1:1.0-2+b1", "amd64", "Source: source-pkg (1:1.0-2)\nDepends: common\n")
	for i, data := range []string{main, updates, security} {
		if err := selected.readPackages(strings.NewReader(data), repositories[i].codename, "amd64"); err != nil {
			t.Fatal(err)
		}
	}
	specs := []recipe.Package{{Name: "test", Depends: "common"}, {Name: "common"}}
	packages, err := selected.packages(specs)
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 2 || packages[0].Name != "common" || packages[0].Architecture != "all" || packages[0].Source != "common" {
		t.Fatalf("unexpected packages: %+v", packages)
	}
	winner := packages[1]
	if winner.Source != "source-pkg" || winner.SourceVersion != "1:1.0-2" || winner.Version != "1:1.0-2+b1" || winner.Suite != "trixie-security" {
		t.Fatalf("incorrect winning package: %+v", winner)
	}
	slices.Reverse(specs)
	reversed, err := selected.packages(specs)
	if err != nil || !slices.Equal(packages, reversed) {
		t.Fatalf("recipe order changed the selection: %+v, %v", reversed, err)
	}
	specs[1].Depends = ""
	_, err = selected.packages(specs)
	requireError(t, err, "undeclared or changed dependencies")
	delete(selected, "common")
	_, err = selected.packages(specs)
	requireError(t, err, "missing package")
}

func TestRejectBadPackageIndex(t *testing.T) {
	good := packageRecord("test", "1.2", "amd64", "")
	for _, tc := range []struct{ from, to, want string }{
		{"amd64", "arm64", "incompatible package architecture"},
		{"amd64", "all\nArchitecture: amd64", "duplicate package field"},
		{"Version: 1.2", "Version: typo", "invalid version"},
		{"Version: 1.2", "Version: 1.2\nSource: src (bad)", "invalid version"},
		{"Version: 1.2", "Version: 1.2\nSource: src 1.0", "invalid Source"},
		{"pool/main/t/test/test.deb", "https://example.com/test.deb", "archive path"},
		{"pool/main", "pool/contrib", "archive path"},
		{"Size: 123", "Size: -1", "size"},
		{"SHA256: ", "SHA256: z", "SHA-256"},
	} {
		bad := strings.Replace(good, tc.from, tc.to, 1)
		s := selection{"test": {}}
		requireError(t, s.readPackages(strings.NewReader(bad), "trixie", "amd64"), tc.want)
	}
	s := selection{"test": {}}
	other := strings.Replace(good, digest([]byte("1.2")), digest([]byte("other")), 1)
	requireError(t, s.readPackages(strings.NewReader(good+other), "trixie", "amd64"), "conflicting archives")
	if err := s.addIndex([]byte("invalid xz"), "trixie", "arm64"); err == nil {
		t.Fatal("accepted invalid compressed data")
	}
}
