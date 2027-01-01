package maintenance

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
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

func issue(ctx context.Context, api call, topic, title, body string) error {
	marker := "<!-- fewerparts/" + topic + " -->"
	var issues []struct {
		Number int
		Body   string
		User   struct{ Login string }
	}
	if err := api(ctx, "GET", apiRoot+"issues?state=open&per_page=100&creator="+url.QueryEscape(bot), nil, &issues); err != nil {
		return err
	}
	number := 0
	for _, i := range issues {
		if i.User.Login == bot && strings.HasPrefix(i.Body, marker+"\n") {
			number = i.Number
			break
		}
	}
	if body == "" {
		if number == 0 {
			return nil
		}
		return api(ctx, "PATCH", fmt.Sprintf("%sissues/%d", apiRoot, number), map[string]string{"state": "closed"}, nil)
	}
	text := marker + "\n" + body + "\n\n[Workflow run](" + link + "/actions/runs/" + os.Getenv("GITHUB_RUN_ID") + ")"
	if len(text) > 63000 {
		return errors.New("alert exceeds GitHub issue length, inspect the job summary")
	}
	if number > 0 {
		return api(ctx, "PATCH", fmt.Sprintf("%sissues/%d", apiRoot, number), map[string]string{"body": text}, nil)
	}
	return api(ctx, "POST", apiRoot+"issues", map[string]string{"title": title, "body": text}, nil)
}

func Notify(ctx context.Context, failed bool, findings string, complete bool) error {
	failure := ""
	if failed {
		failure = "An update, build, scan or promotion failed. Check the run and verify the rolling digest before retrying."
		fmt.Println("::error title=Weekly catalog needs attention::" + failure)
	}
	if findings != "" {
		fmt.Println("::warning title=Debian 13 security findings::Inspect the grouped high and critical findings in the plan summary.")
	}
	if os.Getenv("ISSUE_ALERTS") != "true" {
		return nil
	}
	var err error
	if failed || complete {
		err = issue(ctx, github, "failure", "Weekly catalog needs attention", failure)
	}
	if complete {
		findings = strings.ReplaceAll(findings, "@", "＠")
		err = errors.Join(err, issue(ctx, github, "security", "Debian 13 security findings", findings))
	}
	return err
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
	body := ""
	if problem != nil {
		body = problem.Error() + ". Inspect the schedule and run **Weekly catalog** manually with **publish** and **all** to recover."
		fmt.Println("::error title=Weekly catalog did not complete::" + body)
	}
	if os.Getenv("ISSUE_ALERTS") != "true" {
		return problem
	}
	return errors.Join(problem, issue(ctx, github, "missed", "Weekly catalog did not complete", body))
}
