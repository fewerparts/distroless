package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/fewerparts/distroless/internal/builder"
	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/recipe"
)

const usage = `Usage: distroless validate [-platform TARGET] [recipe.toml]
       distroless lock [-snapshot YYYYMMDDThhmmssZ] [recipe.toml]
       distroless lock -check [-offline] [-platform TARGET] [recipe.toml]
       distroless fetch [-offline] [-platform TARGET] [recipe.toml]
       distroless tools [-offline]
       distroless build [-offline] [-platform TARGET] [-out DIR] [recipe.toml]
       distroless inspect [-offline] [-platform TARGET] [-out DIR] [recipe.toml]

Defaults to images/static.toml and both linux/amd64 and linux/arm64.
Validate checks the recipe locally. Lock updates both locks together,
using yesterday at midnight UTC by default. Lock -check reproduces the
reviewed locks without writing them. Fetch also verifies the .deb files.
Use -offline to require previously cached Debian inputs.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, errOut io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(out, usage)
		return 0
	}
	command := args[0]
	imageCommand := command == "build" || command == "inspect"
	if !imageCommand && command != "tools" && command != "validate" && command != "lock" && command != "fetch" {
		fmt.Fprintf(errOut, "unknown command %q\n%s", args[0], usage)
		return 2
	}

	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { fmt.Fprint(errOut, usage) }
	platform := flags.String("platform", "", "target Linux platform")
	var check, offline bool
	var snapshot, dir string
	if imageCommand {
		flags.StringVar(&dir, "out", "", "directory for OCI archive and evidence")
	}
	if command == "lock" {
		flags.BoolVar(&check, "check", false, "reproduce reviewed locks")
		flags.StringVar(&snapshot, "snapshot", "", "UTC Debian snapshot timestamp")
	}
	if command != "validate" {
		flags.BoolVar(&offline, "offline", false, "require cached Debian inputs")
	}
	if err := flags.Parse(args[1:]); err == flag.ErrHelp {
		return 0
	} else if err != nil {
		return 2
	}
	if flags.NArg() > 1 || (command == "tools" && (flags.NArg() != 0 || *platform != "")) {
		flags.Usage()
		return 2
	}
	ctx := context.Background()
	if command == "tools" {
		if err := builder.Prepare(ctx, offline, out); err != nil {
			fmt.Fprintln(errOut, err)
			return 1
		}
		return 0
	}
	if command == "lock" && !check && (offline || *platform != "") {
		fmt.Fprintln(errOut, "lock updates both platforms online, use lock -check for -platform or -offline")
		return 2
	}
	if check && snapshot != "" {
		fmt.Fprintln(errOut, "lock -check uses the reviewed snapshot, omit -snapshot")
		return 2
	}
	path := "images/static.toml"
	if flags.NArg() == 1 {
		path = flags.Arg(0)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	r, err := recipe.Decode(bytes.NewReader(raw))
	if err != nil {
		fmt.Fprintf(errOut, "%s: %v\n", path, err)
		return 1
	}
	targets := strings.Join(r.Platforms, ", ")
	if *platform != "" {
		if !slices.Contains(r.Platforms, *platform) {
			fmt.Fprintf(errOut, "%s: unsupported platform %q (choose %s)\n", path, *platform, targets)
			return 1
		}
		targets = *platform
	}

	switch command {
	case "validate":
		fmt.Fprintf(out, "%s: valid %s recipe (%s, %s, %s, user %d:%d, %d packages)\n",
			path, r.Name, recipe.Base, r.Suite, targets, r.User.UID, r.User.GID, len(r.Packages))
	case "lock":
		if check {
			err = debian.Verify(r, *platform, offline, false, out)
		} else {
			err = debian.Update(r, snapshot, out)
		}
	case "fetch":
		err = debian.Verify(r, *platform, offline, true, out)
	default:
		err = runImage(ctx, command, r, raw, *platform, dir, offline, out)
	}
	if err != nil {
		fmt.Fprintf(errOut, "%s: %v\n", path, err)
		return 1
	}
	return 0
}

func runImage(ctx context.Context, command string, r recipe.Recipe, raw []byte, platform, dir string, offline bool, out io.Writer) error {
	if dir == "" {
		dir = "out/" + r.Name
		if platform != "" {
			dir += "-" + strings.TrimPrefix(platform, "linux/")
		}
	}
	targets, err := debian.Inputs(r, platform, offline, out)
	if err != nil {
		return err
	}
	in := candidate.Inputs{Recipe: raw, Targets: targets}
	if command == "build" {
		_, err = candidate.Build(ctx, in, offline, dir, out)
		return err
	}
	image, err := candidate.Inspect(in, dir)
	if err != nil {
		return err
	}
	image.Print(out)
	return nil
}
