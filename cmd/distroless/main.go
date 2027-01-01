package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/fewerparts/distroless/internal/recipe"
)

const usage = `Usage: distroless validate [-platform linux/amd64|linux/arm64] [recipe.toml]

Validate a scratch-only Debian 13 recipe without fetching packages.
Defaults to images/static.toml and both platforms. Selecting one platform
still checks the complete recipe.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, errOut io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(out, usage)
		return 0
	}
	if args[0] != "validate" {
		fmt.Fprintf(errOut, "unknown command %q\n%s", args[0], usage)
		return 2
	}

	flags := flag.NewFlagSet("validate", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { fmt.Fprint(errOut, usage) }
	platform := flags.String("platform", "", "target Linux platform")
	if err := flags.Parse(args[1:]); err == flag.ErrHelp {
		return 0
	} else if err != nil {
		return 2
	}
	if flags.NArg() > 1 {
		flags.Usage()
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
	fmt.Fprintf(out, "%s: valid %s recipe (%s, %s, %s, user %d:%d, %d packages)\n",
		path, r.Name, recipe.Base, r.Suite, targets, r.User.UID, r.User.GID, len(r.Packages))
	return 0
}
