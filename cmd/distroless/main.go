package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/recipe"
)

const usage = `Usage: distroless validate [-platform TARGET] [recipe.toml]
       distroless lock [-snapshot YYYYMMDDThhmmssZ] [recipe.toml]
       distroless lock -check [-offline] [-platform TARGET] [recipe.toml]
       distroless fetch [-offline] [-platform TARGET] [recipe.toml]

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
	if command != "validate" && command != "lock" && command != "fetch" {
		fmt.Fprintf(errOut, "unknown command %q\n%s", args[0], usage)
		return 2
	}

	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { fmt.Fprint(errOut, usage) }
	platform := flags.String("platform", "", "target Linux platform")
	var check, offline bool
	var snapshot string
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
	if flags.NArg() > 1 {
		flags.Usage()
		return 2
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
	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	defer f.Close()
	r, err := recipe.Decode(f)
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
	if command != "validate" {
		if command == "lock" && !check {
			err = debian.Update(r, snapshot, out)
		} else {
			err = debian.Verify(r, *platform, offline, command == "fetch", out)
		}
		if err != nil {
			fmt.Fprintf(errOut, "%s: %v\n", path, err)
			return 1
		}
		return 0
	}
	fmt.Fprintf(out, "%s: valid %s recipe (%s, %s, %s, user %d:%d, %d packages)\n",
		path, r.Name, recipe.Base, r.Suite, targets, r.User.UID, r.User.GID, len(r.Packages))
	return 0
}
