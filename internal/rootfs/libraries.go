package rootfs

import (
	"bytes"
	"debug/elf"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/fewerparts/distroless/internal/inventory"
	"github.com/fewerparts/distroless/internal/recipe"
)

func isLibrary(n node) bool {
	p := n.Origin.Package
	return p != nil && recipe.PackageLayer(p.Name) > 0 && strings.HasPrefix(n.Path, "/usr/lib/"+recipe.Linux(p.Architecture).Triplet+"/")
}

func (t tree) loaderLinks(arch string) error {
	paths := []string{"lib"}
	if arch == "amd64" {
		paths = append(paths, "lib64")
	}
	for _, dir := range paths {
		name := "/" + dir
		n := node{Entry: inventory.Entry{Path: name, Type: "symlink", Target: "usr/" + dir, Mode: 0o777, Origin: generated("merged-usr", name)}}
		if err := t.add(n); err != nil {
			return err
		}
	}
	return nil
}

func (t tree) checkLibraries(arch string) error {
	abi := recipe.Linux(arch)
	dir := "/usr/lib/" + abi.Triplet + "/"
	loader := t[dir+abi.Loader]
	link := t["/usr/"+abi.Link]
	if loader.Type != "file" || loader.Mode != 0o755 || link.Type != "symlink" || path.Join(path.Dir(link.Path), link.Target) != loader.Path {
		return fmt.Errorf("invalid linux/%s dynamic loader or link", arch)
	}
	for _, name := range slices.Sorted(maps.Keys(t)) {
		n := t[name]
		if !isLibrary(n) || n.Type != "file" {
			continue
		}
		if err := t.checkELF(n, arch, dir); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func (t tree) checkELF(n node, arch, dir string) error {
	f, err := elf.NewFile(bytes.NewReader(n.data))
	if err != nil {
		return err
	}
	defer f.Close()
	machine := map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}[arch]
	if f.Class != elf.ELFCLASS64 || f.Data != elf.ELFDATA2LSB || f.Type != elf.ET_DYN || f.Machine != machine {
		return fmt.Errorf("expected a linux/%s shared library", arch)
	}
	soname, err := f.DynString(elf.DT_SONAME)
	if err != nil || len(soname) != 1 || path.Base(soname[0]) != soname[0] {
		return fmt.Errorf("invalid library SONAME %v", soname)
	}
	entry := t[dir+soname[0]]
	if entry.Path != n.Path && (entry.Type != "symlink" || entry.Target != path.Base(n.Path)) {
		return fmt.Errorf("missing or incorrect SONAME link %s", soname[0])
	}
	for _, tag := range []elf.DynTag{elf.DT_RPATH, elf.DT_RUNPATH} {
		if paths, err := f.DynString(tag); err != nil || len(paths) != 0 {
			return fmt.Errorf("unexpected library search path %v", paths)
		}
	}
	deps, err := f.ImportedLibraries()
	if err != nil {
		return err
	}
	for _, dep := range deps {
		if path.Base(dep) != dep || !isLibrary(t[dir+dep]) {
			return fmt.Errorf("missing shared library %s", dep)
		}
	}
	return nil
}
