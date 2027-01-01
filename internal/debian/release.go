package debian

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	archiveKey     = "04B54C3CDCA79751B16BC6B5225629DF75B188BD"
	securityKey    = "5E04A1E3223A19A20706E20F9904613D4CCE68C6"
	keyringPath    = "packages/keys/debian.gpg"
	keyringSHA256  = "199ca61dd9a4f96558a6a2cf9488eab77870460a1777b3026ac7576fc3eda9ed"
	snapshotLayout = "20060102T150405Z"
	dateLayout     = "Mon, 2 Jan 2006 15:04:05 UTC"
)

type repository struct {
	codename, archive, label, signer string
}

var repositories = []repository{
	{"trixie", "debian", "Debian", archiveKey},
	{"trixie-updates", "debian", "Debian", archiveKey},
	{"trixie-security", "debian-security", "Debian-Security", securityKey},
}

func (repo repository) baseURL(snapshot string) string {
	return "https://snapshot.debian.org/archive/" + repo.archive + "/" + snapshot + "/"
}

func (repo repository) distURL(snapshot string) string {
	return repo.baseURL(snapshot) + "dists/" + repo.codename + "/"
}

func verifySignature(signed []byte, signer string) ([]byte, error) {
	if !bytes.HasPrefix(signed, []byte("-----BEGIN PGP SIGNED MESSAGE-----\n")) {
		return nil, errors.New("expected a clearsigned InRelease")
	}
	keys, err := os.ReadFile(keyringPath)
	if err != nil {
		return nil, err
	}
	if digest(keys) != keyringSHA256 {
		return nil, errors.New("unexpected Debian archive keyring SHA-256")
	}
	dir, err := os.MkdirTemp("", "distroless-gpgv-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "debian.gpg"), keys, 0o600); err != nil {
		return nil, err
	}
	status, err := os.Create(filepath.Join(dir, "status"))
	if err != nil {
		return nil, err
	}
	defer status.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gpgv", "--homedir", dir, "--keyring", "debian.gpg", "--status-fd", "3", "--output", "-", "-")
	cmd.Stdin = bytes.NewReader(signed)
	cmd.ExtraFiles = []*os.File{status}
	plain, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gpgv could not authenticate InRelease: %w", err)
	}
	if _, err := status.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	found := false
	lines := bufio.NewScanner(status)
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) == 12 && fields[0] == "[GNUPG:]" && fields[1] == "VALIDSIG" && fields[11] == signer {
			found = true
		}
	}
	if err := lines.Err(); err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("missing required Debian signature by %s", signer)
	}
	return plain, nil
}

func releaseHeader(plain []byte, repo repository, snapshot, asOf time.Time) (textproto.MIMEHeader, error) {
	reader := textproto.NewReader(bufio.NewReader(bytes.NewReader(append(plain, '\n', '\n'))))
	header, err := reader.ReadMIMEHeader()
	if err != nil {
		return nil, err
	}
	for field, values := range header {
		if len(values) != 1 {
			return nil, fmt.Errorf("duplicate InRelease field %s", field)
		}
	}
	suffix := strings.TrimPrefix(repo.codename, "trixie")
	suite := header.Get("Suite")
	if header.Get("Origin") != "Debian" || header.Get("Label") != repo.label || header.Get("Codename") != repo.codename ||
		(suite != "stable"+suffix && suite != "oldstable"+suffix) {
		return nil, fmt.Errorf("unexpected origin, label, suite or codename for %s", repo.codename)
	}
	date, err := time.Parse(dateLayout, header.Get("Date"))
	if err != nil || date.After(snapshot) || snapshot.After(asOf) {
		return nil, fmt.Errorf("invalid InRelease date %q for snapshot %s", header.Get("Date"), snapshot.Format(snapshotLayout))
	}
	if until := header.Get("Valid-Until"); until != "" || repo.codename != "trixie" {
		expires, err := time.Parse(dateLayout, until)
		if err != nil || !asOf.Before(expires) {
			return nil, fmt.Errorf("invalid or expired InRelease Valid-Until %q", until)
		}
	}
	return header, nil
}

func indexFor(header textproto.MIMEHeader, arch string) (string, int64, error) {
	if !slices.Contains(strings.Fields(header.Get("Architectures")), arch) {
		return "", 0, fmt.Errorf("no architecture %s in InRelease", arch)
	}
	return indexHash(header, indexPath(arch))
}

func indexHash(header textproto.MIMEHeader, path string) (string, int64, error) {
	hashes := strings.Fields(header.Get("SHA256"))
	if len(hashes)%3 != 0 {
		return "", 0, errors.New("malformed InRelease SHA256 section")
	}
	var sha string
	var size int64
	for entry := range slices.Chunk(hashes, 3) {
		if entry[2] != path {
			continue
		}
		n, err := strconv.ParseInt(entry[1], 10, 64)
		if sha != "" || err != nil || n <= 0 || n > maxIndex || !validDigest.MatchString(entry[0]) {
			return "", 0, fmt.Errorf("invalid or duplicate InRelease entry for %s", path)
		}
		sha, size = entry[0], n
	}
	if sha == "" {
		return "", 0, fmt.Errorf("no InRelease SHA-256 for %s", path)
	}
	return sha, size, nil
}

func indexPath(arch string) string {
	return "main/binary-" + arch + "/Packages.xz"
}
