package recipe

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

var Images = []string{"static", "base-nossl", "base", "cc"}

var archives = []string{"static", "glibc", "openssl-and-compression", "cc"}

func Layers(image string) []string {
	return slices.Clone(archives[:slices.Index(Images, image)+1])
}

func PackageLayer(name string) int {
	switch name {
	case "base-files", "ca-certificates", "media-types", "netbase", "tzdata", "tzdata-legacy":
		return 0
	case "libc6":
		return 1
	case "libssl3t64", "libzstd1", "zlib1g":
		return 2
	case "gcc-14-base", "libgcc-s1", "libgomp1", "libstdc++6":
		return 3
	default:
		return -1
	}
}

type ABI struct{ Triplet, Loader, Link string }

func Linux(arch string) ABI {
	switch arch {
	case "amd64":
		return ABI{"x86_64-linux-gnu", "ld-linux-x86-64.so.2", "lib64/ld-linux-x86-64.so.2"}
	case "arm64":
		return ABI{"aarch64-linux-gnu", "ld-linux-aarch64.so.1", "lib/ld-linux-aarch64.so.1"}
	default:
		return ABI{}
	}
}

func (p Package) ForArch(arch string) Package {
	abi := Linux(arch)
	expand := strings.NewReplacer("{triplet}", abi.Triplet, "{loader}", abi.Loader, "{loader_link}", abi.Link)
	p.Paths = slices.Clone(p.Paths)
	for i, path := range p.Paths {
		p.Paths[i] = expand.Replace(path)
	}
	if arch == "arm64" && p.DependsARM64 != "" {
		p.Depends = p.DependsARM64
	}
	return p
}

func libraryPaths(names ...string) []string {
	paths := make([]string, len(names))
	for i, name := range names {
		paths[i] = "/usr/lib/{triplet}/" + name
	}
	return paths
}

func runtimePaths() map[string][]string {
	return map[string][]string{
		"libc6":       append(libraryPaths("{loader}", "libc.so.6", "libdl.so.2", "libm.so.6", "libmvec.so.1", "libnss_dns.so.2", "libnss_files.so.2", "libpthread.so.0", "libresolv.so.2", "librt.so.1", "libutil.so.1"), "/usr/{loader_link}"),
		"libssl3t64":  libraryPaths("libssl.so.3", "libcrypto.so.3"),
		"libzstd1":    libraryPaths("libzstd.so.1", "libzstd.so.1.5.7"),
		"zlib1g":      libraryPaths("libz.so.1", "libz.so.1.3.1"),
		"libgcc-s1":   libraryPaths("libgcc_s.so.1"),
		"libgomp1":    libraryPaths("libgomp.so.1", "libgomp.so.1.0.0"),
		"libstdc++6":  libraryPaths("libstdc++.so.6", "libstdc++.so.6.0.33"),
		"gcc-14-base": {},
	}
}

type extension struct {
	Name     string    `toml:"name"`
	Packages []Package `toml:"package"`
}

func Load(path string) (Recipe, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Recipe{}, nil, err
	}
	var header struct{ Name string }
	if _, err := toml.Decode(string(data), &header); err != nil {
		return Recipe{}, nil, err
	}
	last := slices.Index(Images, header.Name)
	if last <= 0 {
		r, err := Decode(bytes.NewReader(data))
		return r, data, err
	}
	dir := filepath.Dir(path)
	base, err := os.ReadFile(filepath.Join(dir, "static.toml"))
	if err != nil {
		return Recipe{}, nil, err
	}
	r, err := Decode(bytes.NewReader(base))
	if err != nil {
		return Recipe{}, nil, err
	}
	if r.Name != "static" {
		return Recipe{}, nil, fmt.Errorf("expected static data recipe")
	}
	for i := 1; i <= last; i++ {
		raw := data
		if i != last {
			raw, err = os.ReadFile(filepath.Join(dir, Images[i]+".toml"))
			if err != nil {
				return Recipe{}, nil, err
			}
		}
		var extra extension
		if err := decode(bytes.NewReader(raw), &extra); err != nil {
			return Recipe{}, nil, err
		}
		if extra.Name != Images[i] {
			return Recipe{}, nil, fmt.Errorf("expected %s recipe", Images[i])
		}
		for _, pkg := range extra.Packages {
			if PackageLayer(pkg.Name) != i {
				return Recipe{}, nil, fmt.Errorf("package %s is outside the %s layer", pkg.Name, archives[i])
			}
		}
		r.Name = extra.Name
		r.Packages = append(r.Packages, extra.Packages...)
		if err := r.validate(); err != nil {
			return Recipe{}, nil, err
		}
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(r); err != nil {
		return Recipe{}, nil, err
	}
	return r, buf.Bytes(), nil
}
