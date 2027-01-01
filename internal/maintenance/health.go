package maintenance

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

type run struct {
	Created    time.Time `json:"created_at"`
	Status     string
	Conclusion string
	Event      string
	Title      string `json:"display_title"`
}

func missed(runs []run, now time.Time) error {
	var latest run
	for _, r := range runs {
		if r.Event != "schedule" && !(r.Event == "workflow_dispatch" && r.Title == "Catalog publish all") {
			continue
		}
		if r.Created.After(now) || now.Sub(r.Created) > 24*time.Hour {
			continue
		}
		if r.Created.After(latest.Created) {
			latest = r
		}
	}
	if latest.Created.IsZero() {
		return errors.New("no full weekly catalog run in the last 24 hours")
	}
	if latest.Status != "completed" || latest.Conclusion != "success" {
		return errors.New("the latest full weekly catalog run did not complete successfully")
	}
	return nil
}

func Health(ctx context.Context, drill bool) error {
	if os.Getenv("GITHUB_WORKFLOW_REF") != repo+"/.github/workflows/weekly-health.yml@refs/heads/main" ||
		os.Getenv("GITHUB_REPOSITORY") != repo || os.Getenv("GITHUB_REF") != "refs/heads/main" || os.Getenv("GITHUB_TOKEN") == "" {
		return errors.New("requires the trusted weekly health workflow")
	}
	if drill {
		if os.Getenv("GITHUB_EVENT_NAME") != "workflow_dispatch" {
			return errors.New("manual health drill only")
		}
		if err := missed(nil, time.Now()); err == nil {
			return errors.New("missed run went undetected")
		} else {
			fmt.Println("::warning title=Simulated missed catalog run::" + err.Error())
		}
		return nil
	}
	var result struct {
		Runs []run `json:"workflow_runs"`
	}
	if err := github(ctx, "GET", apiRoot+"actions/workflows/weekly.yml/runs?branch=main&per_page=50", nil, &result); err != nil {
		return err
	}
	problem := missed(result.Runs, time.Now())
	if problem != nil {
		fmt.Println("::error title=Weekly catalog did not complete::" + problem.Error() + ". Inspect the schedule and run Weekly catalog manually with publish and all to recover.")
	}
	return problem
}
