package debian

import (
	"bytes"
	"net/textproto"
	"os"
	"strings"
	"testing"
	"time"
)

func readTestFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func requireError(t *testing.T, err error, fragment string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), fragment) {
		t.Fatalf("expected error containing %q, got %v", fragment, err)
	}
}

func TestSignedDebianSnapshot(t *testing.T) {
	signed := readTestFile(t, "testdata/trixie-updates.InRelease")
	index := readTestFile(t, "testdata/trixie-updates.Packages.xz")
	t.Chdir("../..")
	repo := repositories[1]
	plain, err := verifySignature(signed, repo.signer)
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	header, err := releaseHeader(plain, repo, stamp, stamp)
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		sha, size, err := indexFor(header, arch)
		if err != nil || size != int64(len(index)) || sha != digest(index) {
			t.Fatalf("%s index %q, %d: %v", arch, sha, size, err)
		}
		selected := selection{"tzdata-legacy": {}}
		if err := selected.addIndex(index, repo.codename, arch); err != nil {
			t.Fatal(err)
		}
		p := selected["tzdata-legacy"]
		if p.Architecture != "all" || p.Source != "tzdata" || p.SourceVersion != "2026f-0+deb13u1" || p.Depends != "tzdata" {
			t.Fatalf("unexpected package: %+v", p)
		}
	}
	_, err = releaseHeader(plain, repo, stamp, stamp.AddDate(0, 0, 8))
	requireError(t, err, "expired")
	_, err = verifySignature(signed, securityKey)
	requireError(t, err, "missing required Debian signature")
	tampered := bytes.Replace(signed, []byte("Origin: Debian"), []byte("Origin: Forged"), 1)
	_, err = verifySignature(tampered, repo.signer)
	requireError(t, err, "could not authenticate")
	_, err = verifySignature(plain, repo.signer)
	requireError(t, err, "clearsigned")
	t.Chdir(t.TempDir())
	if err := writeFile(keyringPath, []byte("other keyring")); err != nil {
		t.Fatal(err)
	}
	_, err = verifySignature(signed, repo.signer)
	requireError(t, err, "keyring SHA-256")
}

func TestReleasePolicy(t *testing.T) {
	const metadata = "Origin: Debian\nLabel: Debian-Security\nSuite: stable-security\nCodename: trixie-security\nDate: Wed, 30 Dec 2026 23:53:42 UTC\nValid-Until: Wed, 06 Jan 2027 23:53:42 UTC\n"
	stamp := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ name, from, to, want string }{
		{"wrong origin", "Origin: Debian", "Origin: Other", "origin"},
		{"wrong label", "Debian-Security", "Debian", "label"},
		{"wrong suite", "stable-security", "unstable", "suite"},
		{"wrong codename", "trixie-security", "bookworm-security", "codename"},
		{"duplicate date", "Date:", "date: invalid\nDate:", "duplicate"},
		{"future", "30 Dec 2026", "1 Jan 2027", "date"},
		{"missing expiry", "Valid-Until:", "Other:", "Valid-Until"},
		{"expired", "06 Jan 2027", "30 Dec 2026", "expired"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := releaseHeader([]byte(strings.Replace(metadata, tc.from, tc.to, 1)), repositories[2], stamp, stamp)
			requireError(t, err, tc.want)
		})
	}
}

func TestIndexPinPolicy(t *testing.T) {
	entry := digest([]byte("index")) + " 5 " + indexPath("amd64")
	for _, bad := range []string{"", "incomplete", entry + " " + entry,
		strings.Replace(entry, " 5 ", " 0 ", 1),
		strings.Replace(entry, " 5 ", " 33554433 ", 1),
		strings.Replace(entry, "amd64", "arm64", 1), "bad 5 " + indexPath("amd64")} {
		header := make(textproto.MIMEHeader)
		header.Set("Architectures", "amd64")
		header.Set("SHA256", bad)
		if _, _, err := indexFor(header, "amd64"); err == nil {
			t.Errorf("accepted invalid SHA256 section %q", bad)
		}
	}
}
