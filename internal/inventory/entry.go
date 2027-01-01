package inventory

import (
	"archive/tar"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"path"
	"strings"
)

func Hash(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

type Package struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	Architecture  string `json:"architecture"`
	ArchiveSHA256 string `json:"archive_sha256"`
}

type Input struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type Origin struct {
	Package   *Package `json:"package,omitempty"`
	Path      string   `json:"path,omitempty"`
	SHA256    string   `json:"sha256,omitempty"`
	Generator string   `json:"generator,omitempty"`
	Revision  string   `json:"source_revision,omitempty"`
	Rule      string   `json:"recipe_rule"`
	Inputs    []Input  `json:"inputs,omitempty"`
}

type Entry struct {
	Path   string `json:"path"`
	Type   string `json:"type"`
	Mode   int64  `json:"mode"`
	UID    int    `json:"uid"`
	GID    int    `json:"gid"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"`
	Target string `json:"target,omitempty"`
	Origin Origin `json:"origin"`
}

func Name(raw string) (string, error) {
	name := strings.TrimPrefix(raw, "./")
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00\r\n") || strings.HasPrefix(path.Base(name), ".wh.") {
		return "", fmt.Errorf("unsafe archive path %q", raw)
	}
	return "/" + name, nil
}

func Describe(h *tar.Header) (Entry, error) {
	var e Entry
	raw := h.Name
	if h.Typeflag == tar.TypeDir {
		raw = strings.TrimSuffix(raw, "/")
	}
	name, err := Name(raw)
	if err != nil {
		return e, err
	}
	if h.Mode & ^int64(0o1777) != 0 || h.Uid < 0 || h.Gid < 0 || len(h.Xattrs) > 0 {
		return e, fmt.Errorf("%s: unsafe mode, ownership or extended attributes", name)
	}
	for key := range h.PAXRecords {
		switch key {
		case "path", "linkpath", "mtime", "atime", "ctime":
		default:
			return e, fmt.Errorf("%s: unexpected PAX attribute %q", name, key)
		}
	}
	e = Entry{Path: name, Mode: h.Mode, UID: h.Uid, GID: h.Gid, Size: h.Size}
	switch h.Typeflag {
	case tar.TypeReg:
		e.Type = "file"
	case tar.TypeDir:
		e.Type = "directory"
	case tar.TypeSymlink:
		e.Type = "symlink"
		e.Target = h.Linkname
		if e.Target == "" || strings.ContainsAny(e.Target, "\\\x00\r\n") {
			return e, fmt.Errorf("%s: invalid symlink target", name)
		}
	case tar.TypeLink:
		e.Type = "hardlink"
		e.Target, err = Name(h.Linkname)
		if err != nil {
			return e, err
		}
	default:
		return e, fmt.Errorf("%s: unsupported archive type %d", name, h.Typeflag)
	}
	if e.Type != "file" && e.Size != 0 {
		return e, fmt.Errorf("%s: data on non-regular entry", name)
	}
	return e, nil
}

func CheckLinks(entries map[string]Entry) error {
	for name, e := range entries {
		if parent := path.Dir(name); parent != "/" && entries[parent].Type != "directory" {
			return fmt.Errorf("%s: missing or non-directory parent %s", name, parent)
		}
		switch e.Type {
		case "hardlink":
			target := entries[e.Target]
			if target.Type != "file" || target.UID != e.UID || target.GID != e.GID || target.Mode != e.Mode {
				return fmt.Errorf("%s: invalid hard link to %s", name, e.Target)
			}
		case "symlink":
			if err := resolve(entries, name); err != nil {
				return err
			}
		}
	}
	return nil
}

func resolve(entries map[string]Entry, name string) error {
	pending := strings.Split(name[1:], "/")
	dir := "/"
	links := 0
	for len(pending) > 0 {
		part := pending[0]
		pending = pending[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			if dir == "/" {
				return fmt.Errorf("%s: link escapes root", name)
			}
			dir = path.Dir(dir)
			continue
		}
		next := path.Join(dir, part)
		e, ok := entries[next]
		if !ok {
			return fmt.Errorf("%s: dangling link at %s", name, next)
		}
		if e.Type == "symlink" {
			links++
			if links > 40 {
				return fmt.Errorf("%s: excessive symlink depth", name)
			}
			if path.IsAbs(e.Target) {
				dir = "/"
			}
			pending = append(strings.Split(e.Target, "/"), pending...)
		} else {
			if len(pending) > 0 && e.Type != "directory" {
				return fmt.Errorf("%s: link traverses non-directory %s", name, next)
			}
			dir = next
		}
	}
	return nil
}
