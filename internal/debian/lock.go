package debian

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/fewerparts/distroless/internal/recipe"
)

var architectures = []string{"amd64", "arm64"}

type release struct {
	Suite           string `toml:"suite"`
	URL             string `toml:"url"`
	Date            string `toml:"date"`
	ValidUntil      string `toml:"valid_until,omitempty"`
	InReleaseSize   int64  `toml:"inrelease_size"`
	InReleaseSHA256 string `toml:"inrelease_sha256"`
	Index           string `toml:"index"`
	IndexSize       int64  `toml:"index_size"`
	IndexSHA256     string `toml:"index_sha256"`
}

type lock struct {
	Format       int       `toml:"format"`
	Suite        string    `toml:"suite"`
	Snapshot     string    `toml:"snapshot"`
	Architecture string    `toml:"architecture"`
	Releases     []release `toml:"repository"`
	Packages     []Package `toml:"package"`
}

func lockPath(arch string) string {
	return filepath.Join("packages", "trixie", arch+".lock.toml")
}

func (l lock) encode() ([]byte, error) {
	var buf bytes.Buffer
	encoder := toml.NewEncoder(&buf)
	encoder.Indent = ""
	err := encoder.Encode(l)
	return buf.Bytes(), err
}

func readLock(arch string) (lock, error) {
	raw, err := os.ReadFile(lockPath(arch))
	if err != nil {
		return lock{}, err
	}
	return decodeLock(arch, raw)
}
func decodeLock(arch string, raw []byte) (lock, error) {
	var l lock
	if _, err := toml.Decode(string(raw), &l); err != nil {
		return lock{}, err
	}
	if l.Format != 1 || l.Suite != "trixie" || l.Architecture != arch {
		return lock{}, fmt.Errorf("expected format 1 trixie/%s lock, got format %d %s/%s", arch, l.Format, l.Suite, l.Architecture)
	}
	if _, err := parseSnapshot(l.Snapshot); err != nil {
		return lock{}, err
	}
	if len(l.Releases) != len(repositories) {
		return lock{}, errors.New("expected all three Debian repositories")
	}
	for i, repo := range repositories {
		rel := l.Releases[i]
		if rel.Suite != repo.codename || rel.URL != repo.distURL(l.Snapshot) ||
			rel.Index != indexPath(arch) || !validDigest.MatchString(rel.InReleaseSHA256) ||
			rel.InReleaseSize <= 0 || rel.InReleaseSize > maxRelease ||
			!validDigest.MatchString(rel.IndexSHA256) || rel.IndexSize <= 0 || rel.IndexSize > maxIndex {
			return lock{}, fmt.Errorf("invalid %s repository pin", repo.codename)
		}
	}
	for i, p := range l.Packages {
		if err := p.validate(arch); err != nil {
			return lock{}, fmt.Errorf("%s: %w", p.Name, err)
		}
		if i > 0 && l.Packages[i-1].Name >= p.Name {
			return lock{}, errors.New("duplicate or unsorted package entries")
		}
	}
	canonical, err := l.encode()
	if err != nil || !bytes.Equal(canonical, raw) {
		return lock{}, errors.New("noncanonical lock or unknown field, restore the generated file before running make lock")
	}
	return l, nil
}

func parseSnapshot(value string) (time.Time, error) {
	stamp, err := time.Parse(snapshotLayout, value)
	if err != nil || stamp.Format(snapshotLayout) != value || stamp.After(time.Now()) {
		return time.Time{}, fmt.Errorf("invalid snapshot %q, expected a past UTC timestamp like 20261231T000000Z", value)
	}
	return stamp, nil
}

func readPair(r recipe.Recipe) ([]lock, error) {
	var pair []lock
	for _, arch := range architectures {
		l, err := readLock(arch)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", lockPath(arch), err)
		}
		if len(l.Packages) != len(r.Packages) {
			return nil, fmt.Errorf("%s: package count differs from recipe, run make lock", lockPath(arch))
		}
		for _, pkg := range l.Packages {
			i := slices.IndexFunc(r.Packages, func(p recipe.Package) bool { return p.Name == pkg.Name })
			if i < 0 {
				return nil, fmt.Errorf("%s: undeclared package %s", lockPath(arch), pkg.Name)
			}
			if err := pkg.checkDependencies(r.Packages[i]); err != nil {
				return nil, fmt.Errorf("%s: %w", lockPath(arch), err)
			}
		}
		pair = append(pair, l)
	}
	if err := reconcile(pair[0], pair[1]); err != nil {
		return nil, err
	}
	return pair, nil
}

func reconcile(a, b lock) error {
	if a.Snapshot != b.Snapshot {
		return errors.New("platform locks use different snapshots")
	}
	if len(a.Releases) != len(b.Releases) || len(a.Packages) != len(b.Packages) {
		return errors.New("platform locks have different repositories or packages")
	}
	for i, repo := range a.Releases {
		other := b.Releases[i]
		if repo.Suite != other.Suite || repo.InReleaseSHA256 != other.InReleaseSHA256 || repo.InReleaseSize != other.InReleaseSize ||
			repo.Date != other.Date || repo.ValidUntil != other.ValidUntil {
			return fmt.Errorf("platform locks disagree on %s InRelease", repo.Suite)
		}
	}
	for i, p := range a.Packages {
		other := b.Packages[i]
		if p.Name != other.Name {
			return fmt.Errorf("platform locks disagree on package %s", p.Name)
		}
		if (p.Architecture == "all" || other.Architecture == "all") && p != other {
			return fmt.Errorf("platform locks disagree on architecture-independent package %s", p.Name)
		}
	}
	return nil
}

func checkReleaseDates(before, after lock) error {
	for i, prior := range before.Releases {
		oldDate, err := time.Parse(dateLayout, prior.Date)
		if err != nil {
			return err
		}
		current, err := time.Parse(dateLayout, after.Releases[i].Date)
		if err != nil {
			return err
		}
		if current.Before(oldDate) {
			return fmt.Errorf("%s: refusing older signed metadata (%s precedes %s)", prior.Suite, after.Releases[i].Date, prior.Date)
		}
	}
	return nil
}

func catalog(r recipe.Recipe) (recipe.Recipe, error) {
	if r.Name == "cc" {
		return r, nil
	}
	all, _, err := recipe.Load("images/cc.toml")
	if err != nil {
		return recipe.Recipe{}, err
	}
	for _, pkg := range r.Packages {
		i := slices.IndexFunc(all.Packages, func(other recipe.Package) bool { return pkg.Name == other.Name })
		if i < 0 {
			return recipe.Recipe{}, fmt.Errorf("unknown catalog package %q", pkg.Name)
		}
		all.Packages[i] = pkg
	}
	return all, nil
}

func (l lock) forImage(r recipe.Recipe) lock {
	selected := make(map[string]bool, len(r.Packages))
	for _, p := range r.Packages {
		selected[p.Name] = true
	}
	l.Packages = slices.DeleteFunc(slices.Clone(l.Packages), func(p Package) bool { return !selected[p.Name] })
	return l
}

func resolveUpdate(r recipe.Recipe, snapshot string) ([]lock, []lock, error) {
	now := time.Now().UTC()
	if snapshot == "" {
		snapshot = now.AddDate(0, 0, -1).Format("20060102T000000Z")
	}
	stamp, err := parseSnapshot(snapshot)
	if err != nil {
		return nil, nil, err
	}
	r, err = catalog(r)
	if err != nil {
		return nil, nil, err
	}
	previous := make([]lock, len(architectures))
	for i, arch := range architectures {
		previous[i], err = readLock(arch)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, nil, fmt.Errorf("%s: %w", lockPath(arch), err)
		}
	}
	locks, err := newCache(false).resolve(r, architectures, stamp, now, nil)
	if err != nil {
		return nil, nil, err
	}
	if err := reconcile(locks[0], locks[1]); err != nil {
		return nil, nil, err
	}
	for i, l := range locks {
		if err := checkReleaseDates(previous[i], l); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", lockPath(l.Architecture), err)
		}
	}
	return previous, locks, nil
}

func Update(r recipe.Recipe, snapshot string, out io.Writer) error {
	previous, locks, err := resolveUpdate(r, snapshot)
	if err != nil {
		return err
	}
	for i, l := range locks {
		data, err := l.encode()
		if err != nil {
			return err
		}
		if err := writeFile(lockPath(l.Architecture), data); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: locked %d packages at %s\n", lockPath(l.Architecture), len(l.Packages), l.Snapshot)
		reportChanges(out, previous[i], l)
	}
	return nil
}

func (c cache) verifyLocks(r recipe.Recipe, platform string, out io.Writer) ([]lock, error) {
	r, err := catalog(r)
	if err != nil {
		return nil, err
	}
	pair, err := readPair(r)
	if err != nil {
		return nil, err
	}
	archs := architectures
	if platform != "" {
		if !slices.Contains(r.Platforms, platform) {
			return nil, fmt.Errorf("unsupported platform %q", platform)
		}
		archs = []string{strings.TrimPrefix(platform, "linux/")}
	}
	stamp, err := parseSnapshot(pair[0].Snapshot)
	if err != nil {
		return nil, err
	}
	locks, err := c.resolve(r, archs, stamp, stamp, pair[0].Releases)
	if err != nil {
		return nil, err
	}
	for _, l := range locks {
		data, err := l.encode()
		if err != nil {
			return nil, err
		}
		name := lockPath(l.Architecture)
		raw, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(data, raw) {
			return nil, fmt.Errorf("%s does not match authenticated snapshot %s, review and run make lock", name, l.Snapshot)
		}
		fmt.Fprintf(out, "%s: reproduced from authenticated snapshot %s\n", name, l.Snapshot)
	}
	return locks, nil
}

func Verify(r recipe.Recipe, platform string, offline, fetch bool, out io.Writer) error {
	if fetch {
		_, err := Inputs(r, platform, offline, out)
		return err
	}
	_, err := newCache(offline).verifyLocks(r, platform, out)
	return err
}

func Inputs(r recipe.Recipe, platform string, offline bool, out io.Writer) ([]Target, error) {
	c := newCache(offline)
	locks, err := c.verifyLocks(r, platform, out)
	if err != nil {
		return nil, err
	}
	var targets []Target
	for _, l := range locks {
		l = l.forImage(r)
		target, err := c.fetch(r, l)
		if err != nil {
			return nil, fmt.Errorf("%s linux/%s: %w", r.Name, l.Architecture, err)
		}
		fmt.Fprintf(out, "%s linux/%s: verified %d archives in %s\n", r.Name, l.Architecture, len(l.Packages), cacheDir)
		targets = append(targets, target)
	}
	return targets, nil
}
