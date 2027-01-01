package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/fewerparts/distroless/internal/builder"
	"github.com/fewerparts/distroless/internal/candidate"
	"github.com/fewerparts/distroless/internal/comparison"
	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/family"
	"github.com/fewerparts/distroless/internal/recipe"
	"github.com/fewerparts/distroless/internal/scan"
	"github.com/fewerparts/distroless/internal/verify"
)

const usage = `Usage: distroless validate [-platform TARGET] [recipe.toml]
       distroless lock [-snapshot YYYYMMDDThhmmssZ] [recipe.toml]
       distroless lock -check [-offline] [-platform TARGET] [recipe.toml]
       distroless fetch [-offline] [-platform TARGET] [recipe.toml]
       distroless tools [-offline]
       distroless build [-offline] [-platform TARGET] [-out DIR] [recipe.toml]
       distroless inspect [-offline] [-platform TARGET] [-out DIR] [recipe.toml]
       distroless scan-tools [-offline]
       distroless scan [-offline] [-platform TARGET] [-out DIR] [recipe.toml]
       distroless verify [-offline] [-platform TARGET] [-out DIR] [-baseline DIR] [recipe.toml]
       distroless compare
       distroless shared
       distroless affected [-base REF]

Defaults to images/static.toml and both linux/amd64 and linux/arm64.
Validate checks the recipe locally. Lock updates both locks together,
using yesterday at midnight UTC by default. Lock -check reproduces the
reviewed locks without writing them. Fetch also verifies the .deb files.
Scan and verify an existing build. Verify runs its native target and two clean rebuilds.
Use -offline to require staged tools, scanner data and Debian inputs.
Compare independently tests the pinned reference on the host architecture.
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
	imageCommand := command == "build" || command == "inspect" || command == "scan" || command == "verify"
	standalone := command == "tools" || command == "scan-tools" || command == "compare" || command == "affected" || command == "shared"
	if !imageCommand && !standalone && command != "validate" && command != "lock" && command != "fetch" {
		fmt.Fprintf(errOut, "unknown command %q\n%s", args[0], usage)
		return 2
	}

	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { fmt.Fprint(errOut, usage) }
	platform := flags.String("platform", "", "target Linux platform")
	var check, offline bool
	var snapshot, dir, baseline, against string
	if command == "affected" {
		flags.StringVar(&baseline, "base", "HEAD", "Git commit to compare with the working tree")
	}
	if command == "compare" {
		flags.StringVar(&against, "against", "out/static/verification.json", "candidate verification report")
	}
	if command == "verify" {
		flags.StringVar(&baseline, "baseline", "", "previous verified output directory for changes")
	}
	if imageCommand {
		flags.StringVar(&dir, "out", "", "directory for OCI archive and evidence")
	}
	if command == "lock" {
		flags.BoolVar(&check, "check", false, "reproduce reviewed locks")
		flags.StringVar(&snapshot, "snapshot", "", "UTC Debian snapshot timestamp")
	}
	if command != "validate" {
		flags.BoolVar(&offline, "offline", false, "require staged inputs")
	}
	if err := flags.Parse(args[1:]); err == flag.ErrHelp {
		return 0
	} else if err != nil {
		return 2
	}
	if flags.NArg() > 1 || (standalone && (flags.NArg() != 0 || *platform != "")) {
		flags.Usage()
		return 2
	}
	ctx := context.Background()
	if standalone {
		var err error
		switch command {
		case "affected":
			var images []string
			images, err = family.Affected(ctx, baseline)
			if err == nil {
				fmt.Fprintln(out, strings.Join(images, " "))
			}
		case "shared":
			err = family.Shared(out)
		case "tools":
			err = builder.Prepare(ctx, offline, out)
		case "scan-tools":
			var tools *scan.Tools
			tools, err = scan.Open(ctx, offline, out)
			if err == nil {
				tools.Close()
			}
		case "compare":
			if offline {
				fmt.Fprintln(errOut, "compare requires network access to the pinned reference")
				return 1
			}
			err = comparison.Run(ctx, against, out)
		}
		if err != nil {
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
	r, raw, err := recipe.Load(path)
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
		err = runImage(ctx, r, raw, verify.Options{Command: command, Platform: *platform, Dir: dir, Baseline: baseline, Offline: offline}, out)
	}
	if err != nil {
		fmt.Fprintf(errOut, "%s: %v\n", path, err)
		return 1
	}
	return 0
}

func runImage(ctx context.Context, r recipe.Recipe, raw []byte, opts verify.Options, out io.Writer) error {
	platform, dir, offline := opts.Platform, opts.Dir, opts.Offline
	if dir == "" {
		dir = "out/" + r.Name
		if platform != "" {
			dir += "-" + strings.TrimPrefix(platform, "linux/")
		}
	}
	if opts.Command == "scan" || opts.Command == "verify" {
		opts.Dir = dir
		return verify.Run(ctx, opts, r, raw, out)
	}
	targets, err := debian.Inputs(r, platform, offline, out)
	if err != nil {
		return err
	}
	in := candidate.Inputs{Recipe: raw, Targets: targets}
	if opts.Command == "build" {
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
