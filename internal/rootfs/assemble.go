package rootfs

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"pault.ag/go/debian/deb"

	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/inventory"
	"github.com/fewerparts/distroless/internal/recipe"
)

type Request struct {
	Recipe []byte
	Target debian.Target
}

type Archive struct {
	Tar     []byte
	Entries []inventory.Entry
}

type node struct {
	inventory.Entry
	data []byte
}

type tree map[string]node

func (t tree) add(n node) error {
	if _, ok := t[n.Path]; ok {
		return fmt.Errorf("unexpected path collision at %s", n.Path)
	}
	if n.Type == "file" {
		if isLibrary(n) {
			if n.Mode != 0o644 && !(n.Mode == 0o755 && n.Origin.Package.Name == "libc6" && (path.Base(n.Path) == "libc.so.6" || path.Base(n.Path) == recipe.Linux(n.Origin.Package.Architecture).Loader)) {
				return fmt.Errorf("%s: unsafe library mode", n.Path)
			}
		} else if n.Mode != 0o644 || bytes.HasPrefix(n.data, []byte("\x7fELF")) || bytes.HasPrefix(n.data, []byte("#!")) {
			return fmt.Errorf("%s: unexpected executable or unsafe mode", n.Path)
		}
		n.Size = int64(len(n.data))
	}
	t[n.Path] = n
	return nil
}

func (t tree) parents() error {
	for _, name := range slices.Sorted(maps.Keys(t)) {
		for parent := path.Dir(name); parent != "/"; parent = path.Dir(parent) {
			if existing, ok := t[parent]; ok {
				if existing.Type != "directory" {
					return fmt.Errorf("%s: non-directory parent %s", name, parent)
				}
				break
			}
			t[parent] = node{Entry: inventory.Entry{Path: parent, Type: "directory", Mode: 0o755,
				Origin: generated("parents", "parent of "+name)}}
		}
	}
	entries := make(map[string]inventory.Entry, len(t))
	for name, n := range t {
		entries[name] = n.Entry
	}
	return inventory.CheckLinks(entries)
}

func Assemble(req Request) ([]Archive, error) {
	layers, err := plan(req)
	if err != nil {
		return nil, err
	}
	var result []Archive
	for _, layer := range layers {
		archive, err := layer.write(true)
		if err != nil {
			return nil, err
		}
		result = append(result, archive)
	}
	return result, nil
}

func plan(req Request) ([]tree, error) {
	r, err := recipe.Decode(bytes.NewReader(req.Recipe))
	if err != nil {
		return nil, err
	}
	target := req.Target
	if !slices.Contains(r.Platforms, "linux/"+target.Architecture) || len(r.Packages) != len(target.Archives) {
		return nil, errors.New("target or package count disagrees with recipe")
	}
	var layers []tree
	current := make(tree)
	for i := range recipe.Layers(r.Name) {
		next := maps.Clone(current)
		var roots []node
		for _, spec := range r.Packages {
			if recipe.PackageLayer(spec.Name) != i {
				continue
			}
			if err := next.unpack(target, spec.ForArch(target.Architecture), r.Files, &roots); err != nil {
				return nil, fmt.Errorf("%s: %w", spec.Name, err)
			}
		}
		if i == 0 {
			if err := next.generate(r, roots); err != nil {
				return nil, err
			}
		}
		if i == 1 {
			if err := next.loaderLinks(target.Architecture); err != nil {
				return nil, err
			}
		}
		if i == 2 {
			const bundle = "/etc/ssl/certs/ca-certificates.crt"
			name := "/usr/lib/ssl/cert.pem"
			origin := generated("openssl-trust", name, inventory.Input{Path: bundle, SHA256: inventory.Hash(next[bundle].data)})
			if err := next.add(node{Entry: inventory.Entry{Path: name, Type: "symlink", Mode: 0o777, Target: "../../.." + bundle, Origin: origin}}); err != nil {
				return nil, err
			}
		}
		if err := next.parents(); err != nil {
			return nil, err
		}
		if i > 0 {
			if err := next.checkLibraries(target.Architecture); err != nil {
				return nil, err
			}
		}
		layer := make(tree)
		for name, n := range next {
			if _, ok := current[name]; !ok {
				layer[name] = n
				for parent := path.Dir(name); parent != "/"; parent = path.Dir(parent) {
					layer[parent] = next[parent]
				}
			}
		}
		layers = append(layers, layer)
		current = next
	}
	return layers, nil
}

func (t tree) unpack(target debian.Target, spec recipe.Package, files []recipe.Entry, roots *[]node) error {
	i := slices.IndexFunc(target.Archives, func(a debian.Archive) bool { return a.Name == spec.Name })
	if i < 0 {
		return errors.New("missing archive")
	}
	a := target.Archives[i]
	if a.Architecture != "all" && a.Architecture != target.Architecture {
		return fmt.Errorf("wrong package architecture %s", a.Architecture)
	}
	if int64(len(a.Data)) != a.Size || inventory.Hash(a.Data) != a.SHA256 {
		return errors.New("archive differs from verified input")
	}
	pkg, err := deb.Load(bytes.NewReader(a.Data), a.Filename)
	if err != nil {
		return err
	}
	defer pkg.Close()
	return t.selectPackage(pkg.Data, a.Package, spec, files, roots)
}

func (t tree) selectPackage(reader *tar.Reader, p debian.Package, spec recipe.Package, files []recipe.Entry, roots *[]node) error {
	origin := &inventory.Package{Name: p.Name, Version: p.Version, Architecture: p.Architecture, ArchiveSHA256: p.SHA256}
	matched := make(map[string]bool)
	seen := make(map[string]bool)
	var selected []node
	var total int64
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeDir && (h.Name == "./" || h.Name == ".") {
			continue
		}
		e, err := inventory.Describe(h)
		if err != nil {
			return err
		}
		if seen[e.Path] {
			return fmt.Errorf("duplicate payload path %s", e.Path)
		}
		seen[e.Path] = true
		if e.Type == "directory" {
			continue
		}
		var rule string
		for _, selector := range spec.Paths {
			if selector == e.Path || (strings.HasSuffix(selector, "/") && strings.HasPrefix(e.Path, selector)) {
				matched[selector] = true
				rule = selector
				break
			}
		}
		var input bool
		for _, file := range files {
			if file.Generator != "ca-bundle" {
				continue
			}
			for _, source := range file.Inputs {
				if pattern, ok := strings.CutPrefix(source, p.Name+":"); ok {
					if match, _ := path.Match(pattern, e.Path); match {
						input = true
						rule = source
					}
				}
			}
		}
		if rule == "" {
			continue
		}
		total += e.Size
		if e.Size > 16<<20 || total > 64<<20 || e.UID != 0 || e.GID != 0 {
			return fmt.Errorf("%s: unsafe ownership or size", e.Path)
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			return err
		}
		e.Origin = inventory.Origin{Package: origin, Path: e.Path, Rule: rule}
		n := node{e, data}
		if input {
			if e.Type != "file" || e.Mode != 0o644 {
				return fmt.Errorf("unsafe generator input %s", e.Path)
			}
			*roots = append(*roots, n)
			continue
		}
		if err := t.add(n); err != nil {
			return err
		}
		selected = append(selected, n)
	}
	for _, selector := range spec.Paths {
		if !matched[selector] {
			return fmt.Errorf("no files matched %s", selector)
		}
	}
	return t.metadata(p, origin, selected)
}

func (t tree) write(record bool) (Archive, error) {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	var entries []inventory.Entry
	names := slices.Sorted(maps.Keys(t))
	// A tar hard link must follow the regular file it names.
	var links []string
	for _, name := range names {
		if t[name].Type == "hardlink" {
			links = append(links, name)
		}
	}
	names = append(slices.DeleteFunc(names, func(name string) bool { return t[name].Type == "hardlink" }), links...)
	for _, name := range names {
		n := t[name]
		h := &tar.Header{Name: name[1:], Mode: n.Mode, Uid: n.UID, Gid: n.GID, Size: n.Size, ModTime: time.Unix(0, 0), Format: tar.FormatPAX}
		switch n.Type {
		case "directory":
			h.Typeflag = tar.TypeDir
			h.Name += "/"
		case "file":
			h.Typeflag = tar.TypeReg
		case "symlink":
			h.Typeflag = tar.TypeSymlink
			h.Linkname = n.Target
		case "hardlink":
			h.Typeflag = tar.TypeLink
			h.Linkname = n.Target[1:]
		default:
			return Archive{}, fmt.Errorf("unsupported entry %s", name)
		}
		if err := w.WriteHeader(h); err != nil {
			return Archive{}, err
		}
		if n.Type == "file" {
			var dst io.Writer = w
			sum := sha256.New()
			if record {
				dst = io.MultiWriter(w, sum)
			}
			count, err := dst.Write(n.data)
			if err != nil {
				return Archive{}, err
			}
			if record {
				n.Size = int64(count)
				n.SHA256 = fmt.Sprintf("%x", sum.Sum(nil))
				if n.Origin.Package != nil && n.Origin.Generator == "" {
					n.Origin.SHA256 = n.SHA256
				}
			}
		}
		if record {
			entries = append(entries, n.Entry)
		}
	}
	if err := w.Close(); err != nil {
		return Archive{}, err
	}
	return Archive{buf.Bytes(), entries}, nil
}
