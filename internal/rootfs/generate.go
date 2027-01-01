package rootfs

import (
	"bytes"
	"crypto/md5"
	"crypto/x509"
	_ "embed"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/inventory"
	"github.com/fewerparts/distroless/internal/recipe"
)

//go:embed generate.go
var generators []byte

//go:embed assemble.go
var assembler []byte

//go:embed libraries.go
var libraries []byte

var revision = "sha256:" + inventory.Hash(bytes.Join([][]byte{generators, assembler, libraries}, nil))

func generated(name, rule string, inputs ...inventory.Input) inventory.Origin {
	return inventory.Origin{Generator: name, Revision: revision, Rule: rule, Inputs: inputs}
}

func field(name string, value int) inventory.Input {
	return inventory.Input{Path: name, SHA256: inventory.Hash([]byte(strconv.Itoa(value)))}
}

func (t tree) generate(r recipe.Recipe, roots []node) error {
	uid := field("user.uid", r.User.UID)
	gid := field("user.gid", r.User.GID)
	for _, dir := range r.Directories {
		e := inventory.Entry{Path: dir.Path, Type: "directory", Mode: int64(dir.Mode), Origin: generated("directory", dir.Path)}
		if dir.Path == "/home/nonroot" {
			e.UID, e.GID = r.User.UID, r.User.GID
			e.Origin.Inputs = []inventory.Input{uid, gid}
		}
		if err := t.add(node{Entry: e}); err != nil {
			return err
		}
	}
	for _, file := range r.Files {
		e := inventory.Entry{Path: file.Path, Type: "file", Mode: int64(file.Mode), Origin: generated(file.Generator, file.Path)}
		var data []byte
		switch file.Generator {
		case "passwd":
			e.Origin.Inputs = []inventory.Input{uid, gid}
			data = fmt.Appendf(nil, "nonroot:x:%d:%d:nonroot:/home/nonroot:/sbin/nologin\n", r.User.UID, r.User.GID)
		case "group":
			e.Origin.Inputs = []inventory.Input{gid}
			data = fmt.Appendf(nil, "nonroot:x:%d:\n", r.User.GID)
		case "localtime":
			zone := strings.TrimPrefix(file.Inputs[0], "tzdata:")
			input := t[zone]
			if input.Type != "file" || input.Origin.Package == nil || input.Origin.Package.Name != "tzdata" {
				return fmt.Errorf("missing UTC generator input %s", zone)
			}
			e.Type = "symlink"
			e.Target = ".." + zone
			e.Origin.Package = input.Origin.Package
			e.Origin.Inputs = []inventory.Input{{Path: zone, SHA256: inventory.Hash(input.data)}}
		case "nsswitch":
			data = []byte("passwd: files\ngroup: files\nhosts: files dns\nnetworks: files\nprotocols: files\nservices: files\n")
		case "ca-bundle":
			if len(roots) == 0 {
				return errors.New("missing CA generator inputs")
			}
			slices.SortFunc(roots, comparePath)
			e.Origin.Package = roots[0].Origin.Package
			e.Origin.Rule = roots[0].Origin.Rule
			for _, root := range roots {
				block, rest := pem.Decode(root.data)
				if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
					return fmt.Errorf("%s: expected one PEM certificate", root.Path)
				}
				if _, err := x509.ParseCertificate(block.Bytes); err != nil {
					return fmt.Errorf("%s: %w", root.Path, err)
				}
				e.Origin.Inputs = append(e.Origin.Inputs, inventory.Input{Path: root.Path, SHA256: inventory.Hash(root.data)})
				data = append(data, pem.EncodeToMemory(block)...)
			}
		default:
			return fmt.Errorf("unknown generator %s", file.Generator)
		}
		if err := t.add(node{e, data}); err != nil {
			return err
		}
	}
	return nil
}

func comparePath(a, b node) int { return strings.Compare(a.Path, b.Path) }

func (t tree) metadata(p debian.Package, pkg *inventory.Package, files []node) error {
	name := "/var/lib/dpkg/status.d/" + p.Name
	archive := inventory.Input{Path: p.Filename, SHA256: p.SHA256}
	status := generated("dpkg-status", name, archive)
	status.Package = pkg
	source := p.Source
	if p.SourceVersion != p.Version {
		source += " (" + p.SourceVersion + ")"
	}
	content := fmt.Appendf(nil, "Package: %s\nStatus: install ok installed\nArchitecture: %s\nSource: %s\nVersion: %s\n", p.Name, p.Architecture, source, p.Version)
	if err := t.add(node{inventory.Entry{Path: name, Type: "file", Mode: 0o644, Origin: status}, content}); err != nil {
		return err
	}
	sums := generated("dpkg-md5sums", name+".md5sums", archive)
	sums.Package = pkg
	var checksums bytes.Buffer
	slices.SortFunc(files, comparePath)
	for _, n := range files {
		if n.Type == "file" {
			// dpkg requires MD5 for scanner compatibility. The inventory uses SHA-256.
			fmt.Fprintf(&checksums, "%x  %s\n", md5.Sum(n.data), n.Path[1:])
			sums.Inputs = append(sums.Inputs, inventory.Input{Path: n.Path, SHA256: inventory.Hash(n.data)})
		}
	}
	return t.add(node{inventory.Entry{Path: name + ".md5sums", Type: "file", Mode: 0o644, Origin: sums}, checksums.Bytes()})
}
