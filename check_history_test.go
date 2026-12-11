package main

import (
	"strings"
	"testing"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

func TestMissingCheckFindsWorkflowAfterJobNameChanges(t *testing.T) {
	source := sampleSource()
	const oldJob = "lint (ubuntu-latest)"
	const filepath = ".github/workflows/ci.yml"
	const jobURL = "https://github.com/octo/project/actions/runs/100/job/200"
	source.snapshot = github.CheckSnapshot{Complete: true, MergeSHA: "merge", Commit: "head"}
	source.required = github.Requirements{Complete: true, Checks: []github.RequiredCheck{{Name: oldJob, AppID: githubActionsApp}}}
	source.checkHistory = []github.HistoricalCheck{
		{Commit: "old-head", Source: "pull_request", Check: github.Check{
			Kind: "check_run", Name: oldJob, App: "github-actions", AppID: githubActionsApp,
			URL: jobURL, State: "success", Workflow: "CI",
		}},
	}
	source.runRecords = map[int64]github.Run{
		100: {ID: 100, Path: filepath + "@refs/heads/main"},
	}
	source.catalog = map[string][]github.WorkflowFile{
		"merge": {{Path: filepath, Data: []byte("on: pull_request\njobs:\n  lint-new:\n    name: Lint v2\n")}},
	}
	report := jsonPRReport(t, source, "23", "--event", "pull_request")
	if len(report.Checks) != 1 || report.Checks[0].Previous == nil || report.Checks[0].Previous.Path != filepath ||
		report.Checks[0].Previous.URL != jobURL || report.Checks[0].Previous.Commit != "old-head" ||
		len(report.Workflows) != 1 || len(report.Workflows[0].CheckNames) != 0 ||
		len(report.Workflows[0].PreviousNames) != 1 || len(report.Warnings) != 0 {
		t.Fatalf("historical match: %+v", report)
	}
	_, text, _ := runTestCLI(t, source, "23", "--event", "pull_request")
	if !strings.Contains(text, "Previous success on earlier PR commit old-head") ||
		!strings.Contains(text, "[previously reported "+oldJob+"]") {
		t.Fatalf("history text %q", text)
	}
}
