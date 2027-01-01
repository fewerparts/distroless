package debian

import (
	"bytes"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/fewerparts/distroless/internal/recipe"
)

func testLocks(t *testing.T) (recipe.Recipe, []lock) {
	t.Helper()
	t.Chdir("../..")
	r, err := recipe.Decode(bytes.NewReader(readTestFile(t, "images/static.toml")))
	if err != nil {
		t.Fatal(err)
	}
	pair, err := readPair(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	for _, l := range pair {
		saveTestLock(t, l, l.Architecture)
	}
	return r, pair
}

func saveTestLock(t *testing.T, l lock, arch string) {
	t.Helper()
	data, err := l.encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFile(lockPath(arch), data); err != nil {
		t.Fatal(err)
	}
}

func TestReviewedLocks(t *testing.T) {
	r, pair := testLocks(t)
	if len(pair) != 2 || pair[0].Architecture != "amd64" || pair[1].Architecture != "arm64" {
		t.Fatal("incomplete pair")
	}
	if _, err := readPair(r); err != nil {
		t.Fatal(err)
	}
	err := Verify(r, "linux/arm64", true, true, io.Discard)
	requireError(t, err, "offline cache miss")
	if _, err := os.Stat(cacheDir); !os.IsNotExist(err) {
		t.Fatalf("unexpected cache after offline miss: %v", err)
	}
}

func TestFetchRejectsInconsistentLocksBeforeDownload(t *testing.T) {
	r, pair := testLocks(t)
	for _, tc := range []struct {
		name   string
		mutate func(*lock)
		want   string
	}{
		{"swapped", func(l *lock) { *l = pair[1] }, "expected format 1 trixie/amd64"},
		{"wrong package architecture", func(l *lock) { l.Packages[0].Architecture = "arm64" }, "incompatible package architecture"},
		{"wrong suite", func(l *lock) { l.Packages[0].Suite = "sid" }, "unexpected package suite"},
		{"duplicate", func(l *lock) { l.Packages[1] = l.Packages[0] }, "duplicate"},
		{"undeclared", func(l *lock) { l.Packages[0].Name = "bash" }, "undeclared package"},
		{"missing", func(l *lock) { l.Packages = l.Packages[1:] }, "package count"},
		{"dependency", func(l *lock) { l.Packages[0].PreDepends = "awk, extra" }, "undeclared or changed dependencies"},
		{"traversal", func(l *lock) { l.Packages[0].Filename = "pool/main/../base-files/file.deb" }, "invalid Debian archive path"},
		{"wrong origin", func(l *lock) { l.Releases[0].URL = "https://example.org/" }, "invalid trixie repository pin"},
		{"different releases", func(l *lock) { l.Releases[1].InReleaseSHA256 = digest(nil) }, "disagree on trixie-updates"},
		{"different all package", func(l *lock) { l.Packages[1].SHA256 = digest(nil) }, "architecture-independent package"},
		{"different snapshot", func(l *lock) {
			l.Snapshot = "20260101T000000Z"
			for i, repo := range repositories {
				l.Releases[i].URL = repo.distURL(l.Snapshot)
			}
		}, "different snapshots"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := pair[0]
			l.Packages = slices.Clone(l.Packages)
			l.Releases = slices.Clone(l.Releases)
			tc.mutate(&l)
			saveTestLock(t, l, "amd64")
			requireError(t, Verify(r, "linux/amd64", true, true, io.Discard), tc.want)
		})
	}
}

func TestUnknownLockData(t *testing.T) {
	r, _ := testLocks(t)
	name := lockPath("amd64")
	if err := writeFile(name, append(readTestFile(t, name), []byte("extra = 42\n")...)); err != nil {
		t.Fatal(err)
	}
	requireError(t, Verify(r, "", true, false, io.Discard), "unknown field")
}

func TestRejectOlderStableMetadata(t *testing.T) {
	before := lock{Releases: []release{{Suite: "trixie", Date: "Sat, 21 Nov 2026 09:15:44 UTC"}}}
	after := lock{Releases: []release{{Suite: "trixie", Date: "Sat, 19 Sep 2026 08:00:00 UTC"}}}
	requireError(t, checkReleaseDates(before, after), "refusing older signed metadata")
	if err := checkReleaseDates(after, before); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateReport(t *testing.T) {
	before := lock{Packages: []Package{
		{Name: "tzdata", Version: "2026f", SHA256: "old"},
		{Name: "base-files", Version: "13.9", Source: "base-files", SourceVersion: "13.9"},
		{Name: "netbase", Version: "1:1.0"},
		{Name: "obsolete", Version: "1"},
		{Name: "unchanged", Version: "1"},
	}}
	after := lock{Architecture: "arm64", Packages: []Package{
		{Name: "tzdata", Version: "2026f", SHA256: "new"},
		{Name: "base-files", Version: "13.10", Source: "base-files", SourceVersion: "13.10"},
		{Name: "netbase", Version: "9.0"},
		{Name: "media-types", Version: "13.0"},
		{Name: "unchanged", Version: "1"},
	}}
	var out strings.Builder
	reportChanges(&out, "static", before, after)
	const expected = "  base-files: upgraded 13.9 -> 13.10, source base-files 13.9 -> base-files 13.10\n" +
		"  media-types: added 13.0\n" +
		"  netbase: downgraded 1:1.0 -> 9.0\n" +
		"  obsolete: removed 1\n" +
		"  tzdata: SHA-256 old -> new\n" +
		"  affected image: static (linux/arm64)\n"
	if out.String() != expected {
		t.Fatalf("unexpected update report:\n%s", out.String())
	}
	out.Reset()
	reportChanges(&out, "static", after, after)
	if out.String() != "  no package changes\n" {
		t.Errorf("unexpected change: %s", out.String())
	}
}
