package debian

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/xi2/xz"

	"github.com/fewerparts/distroless/internal/recipe"
)

type Source struct {
	Name    string       `json:"name"`
	Version string       `json:"version"`
	Files   []SourceFile `json:"files"`
}

type SourceFile struct {
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

const sourcesIndex = "main/source/Sources.xz"

var sourceDir = regexp.MustCompile(`^pool/(updates/)?main/[a-z0-9+.-]+/[a-z0-9+.-]+$`)
var sourceName = regexp.MustCompile(`^[a-z0-9][a-zA-Z0-9.+_~-]+$`)

func sourceFiles(h textproto.MIMEHeader, base string) ([]SourceFile, error) {
	dir := h.Get("Directory")
	fields := strings.Fields(h.Get("Checksums-Sha256"))
	if !sourceDir.MatchString(dir) || path.Clean(dir) != dir || path.Base(dir) != h.Get("Package") || len(fields) < 6 || len(fields)%3 != 0 {
		return nil, errors.New("invalid Debian source directory or checksums")
	}
	var files []SourceFile
	seen := map[string]bool{}
	descriptors := 0
	for item := range slices.Chunk(fields, 3) {
		name := item[2]
		size, err := strconv.ParseInt(item[1], 10, 64)
		if err != nil || size < 1 || !validDigest.MatchString(item[0]) || !sourceName.MatchString(name) || seen[name] {
			return nil, fmt.Errorf("invalid Debian source file %q", name)
		}
		if strings.HasSuffix(name, ".dsc") {
			descriptors++
		}
		seen[name] = true
		files = append(files, SourceFile{base + dir + "/" + name, size, item[0]})
	}
	if descriptors != 1 {
		return nil, errors.New("expected one Debian source descriptor")
	}
	return files, nil
}

func findSources(data []byte, base string, want map[string]map[string]bool) ([]Source, error) {
	z, err := xz.NewReader(bytes.NewReader(data), 64<<20)
	if err != nil {
		return nil, err
	}
	stream := &io.LimitedReader{R: z, N: 192 << 20}
	reader := textproto.NewReader(bufio.NewReader(io.MultiReader(stream, strings.NewReader("\n\n"))))
	var sources []Source
	for {
		h, err := reader.ReadMIMEHeader()
		if stream.N <= 0 {
			return nil, errors.New("uncompressed Sources index exceeds limit")
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		name, version := h.Get("Package"), h.Get("Version")
		if !want[name][version] {
			continue
		}
		files, err := sourceFiles(h, base)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", name, version, err)
		}
		sources = append(sources, Source{name, version, files})
		delete(want[name], version)
	}
	for name, versions := range want {
		for version := range versions {
			return nil, fmt.Errorf("missing source %s %s in %s", name, version, base)
		}
	}
	return sources, nil
}

func Sources(r recipe.Recipe, offline bool) ([]Source, error) {
	all, err := catalog(r)
	if err != nil {
		return nil, err
	}
	pair, err := readPair(all)
	if err != nil {
		return nil, err
	}
	c := newCache(offline)
	stamp, err := parseSnapshot(pair[0].Snapshot)
	if err != nil {
		return nil, err
	}
	var sources []Source
	for i, repo := range repositories {
		want := map[string]map[string]bool{}
		for _, l := range pair {
			for _, p := range l.forImage(r).Packages {
				if p.Suite == repo.codename {
					if want[p.Source] == nil {
						want[p.Source] = map[string]bool{}
					}
					want[p.Source][p.SourceVersion] = true
				}
			}
		}
		if len(want) == 0 {
			continue
		}
		pin := pair[0].Releases[i]
		signed, err := c.get(pin.URL+"InRelease", pin.InReleaseSHA256, pin.InReleaseSize)
		if err != nil {
			return nil, err
		}
		plain, err := verifySignature(signed, repo.signer)
		if err != nil {
			return nil, err
		}
		h, err := releaseHeader(plain, repo, stamp, stamp)
		if err != nil {
			return nil, err
		}
		hash, size, err := indexHash(h, sourcesIndex)
		if err != nil {
			return nil, err
		}
		data, err := c.get(pin.URL+sourcesIndex, hash, size)
		if err != nil {
			return nil, err
		}
		files, err := findSources(data, repo.baseURL(pair[0].Snapshot), want)
		if err != nil {
			return nil, err
		}
		sources = append(sources, files...)
	}
	return sources, nil
}

func VerifySources(r recipe.Recipe, log io.Writer) error {
	sources, err := Sources(r, false)
	if err != nil {
		return err
	}
	c := newCache(false)
	var total int64
	for _, source := range sources {
		for _, f := range source.Files {
			if f.Size > 256<<20 || total+f.Size > 512<<20 {
				return errors.New("source size exceeds the reviewed download limits")
			}
			if _, err := c.get(f.URL, f.SHA256, f.Size); err != nil {
				return err
			}
			total += f.Size
		}
		fmt.Fprintf(log, "Verified source %s %s (%d files)\n", source.Name, source.Version, len(source.Files))
	}
	fmt.Fprintf(log, "Verified %d source packages, %d bytes\n", len(sources), total)
	return nil
}
