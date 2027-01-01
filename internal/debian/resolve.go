package debian

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/fewerparts/distroless/internal/recipe"
)

func (c cache) resolve(r recipe.Recipe, archs []string, stamp, asOf time.Time, pins []release) ([]lock, error) {
	snapshot := stamp.Format(snapshotLayout)
	locks := make([]lock, len(archs))
	selected := make([]selection, len(archs))
	for i, arch := range archs {
		locks[i] = lock{Format: 1, Suite: r.Suite, Snapshot: snapshot, Architecture: arch}
		selected[i] = make(selection)
		for _, pkg := range r.Packages {
			selected[i][pkg.Name] = Package{}
		}
	}
	for i, repo := range repositories {
		url := repo.distURL(snapshot)
		var signed []byte
		var err error
		if pins == nil {
			signed, err = c.download(url+"InRelease", maxRelease)
		} else {
			signed, err = c.get(url+"InRelease", pins[i].InReleaseSHA256, pins[i].InReleaseSize)
		}
		if err != nil {
			return nil, fmt.Errorf("%s InRelease: %w", repo.codename, err)
		}
		plain, err := verifySignature(signed, repo.signer)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", repo.codename, err)
		}
		header, err := releaseHeader(plain, repo, stamp, asOf)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", repo.codename, err)
		}
		sha := digest(signed)
		if pins == nil {
			if err := writeFile(filepath.Join(cacheDir, sha), signed); err != nil {
				return nil, err
			}
		}
		for j, arch := range archs {
			indexHash, size, err := indexFor(header, arch)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", repo.codename, err)
			}
			index, err := c.get(url+indexPath(arch), indexHash, size)
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", repo.codename, arch, err)
			}
			if err := selected[j].addIndex(index, repo.codename, arch); err != nil {
				return nil, fmt.Errorf("%s %s: %w", repo.codename, arch, err)
			}
			locks[j].Releases = append(locks[j].Releases, release{
				Suite: repo.codename, URL: url, Date: header.Get("Date"), ValidUntil: header.Get("Valid-Until"),
				InReleaseSize: int64(len(signed)), InReleaseSHA256: sha,
				Index: indexPath(arch), IndexSize: size, IndexSHA256: indexHash,
			})
		}
	}
	for i, arch := range archs {
		packages, err := selected[i].packages(r.Packages)
		if err != nil {
			return nil, fmt.Errorf("%s linux/%s: %w", r.Name, arch, err)
		}
		locks[i].Packages = packages
	}
	return locks, nil
}
