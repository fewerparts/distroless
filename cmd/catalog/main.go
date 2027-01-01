package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/fewerparts/distroless/internal/debian"
	"github.com/fewerparts/distroless/internal/family"
	"github.com/fewerparts/distroless/internal/maintenance"
	"github.com/fewerparts/distroless/internal/recipe"
	"github.com/fewerparts/distroless/internal/release"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func output(key, value string) error {
	if strings.ContainsAny(value, "\r\n") {
		return errors.New("invalid workflow output")
	}
	f, err := os.OpenFile(os.Getenv("GITHUB_OUTPUT"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "%s=%s\n", key, value)
	return errors.Join(err, f.Close())
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: catalog <inputs|sources|refresh|verify|plan|propose|notify|health>")
	}
	switch args[0] {
	case "verify":
		flags := flag.NewFlagSet("verify", flag.ContinueOnError)
		image := flags.String("image", "static", "catalog image")
		ref := flags.String("ref", "debian13", "dated tag, rolling tag or SHA-256 index digest")
		dir := flags.String("out", "out/verified", "where to save signed evidence")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("unexpected verify argument")
		}
		return release.Public(ctx, *image, *ref, *dir, os.Stdout)
	}
	if len(args) != 1 {
		return errors.New("unexpected catalog argument")
	}
	var log io.Writer = os.Stdout
	if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" {
		summary, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		defer summary.Close()
		log = io.MultiWriter(os.Stdout, summary)
	}
	const review = "out/weekly"
	operation := os.Getenv("OPERATION")
	switch args[0] {
	case "inputs":
		for _, image := range recipe.Images {
			id, err := family.Inputs(image)
			if err != nil {
				return err
			}
			fmt.Fprintln(log, image, id)
		}
		return nil
	case "sources":
		r, _, err := recipe.Load("images/cc.toml")
		if err != nil {
			return err
		}
		return debian.VerifySources(r, log)
	case "refresh":
		changed, err := maintenance.Refresh(ctx, review, log)
		if err != nil {
			return err
		}
		if os.Getenv("GITHUB_OUTPUT") != "" {
			return output("changed", fmt.Sprint(changed))
		}
		return nil
	case "propose":
		if err := release.TrustedCatalog(ctx); err != nil {
			return err
		}
		if operation != "weekly" && operation != "publish" && operation != "urgent" {
			return errors.New("unexpected update operation")
		}
		return maintenance.ProposePR(ctx, review, operation == "urgent", os.Getenv("CREATE_PR") == "true", log)
	case "plan":
		options := release.PlanOptions{Operation: operation, Image: os.Getenv("SELECT_IMAGE"), Tag: os.Getenv("SELECT_TAG"), Expected: os.Getenv("SELECT_EXPECTED"), Scheduled: os.Getenv("GITHUB_EVENT_NAME") == "schedule"}
		tasks, findings, blocked, err := release.Plan(ctx, options, log)
		if err != nil {
			return err
		}
		if findings != "" {
			fmt.Fprintln(log, "\n## High and critical findings\n\n"+findings)
		}
		if err := output("findings", base64.StdEncoding.EncodeToString([]byte(findings))); err != nil {
			return err
		}
		if err := output("blocked", fmt.Sprint(blocked)); err != nil {
			return err
		}
		data, err := json.Marshal(tasks)
		if err != nil {
			return err
		}
		return output("tasks", string(data))
	case "notify":
		if err := release.TrustedCatalog(ctx); err != nil {
			return err
		}
		findings, err := base64.StdEncoding.DecodeString(os.Getenv("FINDINGS"))
		if err != nil {
			return err
		}
		return maintenance.Notify(ctx, os.Getenv("FAILED") == "true", string(findings), os.Getenv("COMPLETE") == "true")
	case "health":
		return maintenance.Health(ctx, os.Getenv("DRILL") == "true")
	default:
		return fmt.Errorf("unknown catalog command %q", args[0])
	}
}
