package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

func missingWorkflowSource() *testSource {
	source := sampleSource()
	source.snapshot = github.CheckSnapshot{Complete: true, Commit: "head", MergeSHA: "merge"}
	source.required = github.Requirements{Complete: true, Checks: []github.RequiredCheck{{Name: "Build"}}}
	files := []github.WorkflowFile{
		{Path: ".github/workflows/build.yml", Data: []byte("on: [pull_request, pull_request_target]\njobs:\n  build:\n    name: Build\n    runs-on: ubuntu-latest\n")},
		{Path: ".github/workflows/lint.yml", Data: []byte("on: pull_request\njobs:\n  lint:\n    name: Lint\n    runs-on: ubuntu-latest\n")},
	}
	source.catalog = map[string][]github.WorkflowFile{"merge": files, "default": files}
	source.runs = []github.Run{{
		ID: 123, Event: "pull_request", Path: files[0].Path, HeadSHA: "head", Status: "queued", PullRequests: []int{23},
	}}
	return source
}

func TestPRReportShowsCurrentDisabledStateWithExistingEvidence(t *testing.T) {
	source := missingWorkflowSource()
	path := ".github/workflows/build.yml"
	source.workflowStates = map[string]string{path: "disabled_manually"}
	report := jsonPRReport(t, source, "23")
	if report.Outcome != "check_missing" || len(report.Workflows) != 1 || len(report.Warnings) != 0 ||
		!slices.Equal(source.workflowStateReads, []string{path}) {
		t.Fatalf("report: %+v, state lookups: %v", report, source.workflowStateReads)
	}
	candidate := report.Workflows[0]
	if candidate.WorkflowState != "disabled_manually" || len(candidate.ObservedRuns) != 1 ||
		len(candidate.Triggers) != 2 || candidate.Triggers[0].Status != "matches" {
		t.Fatalf("workflow: %+v", candidate)
	}

	code, out, stderr := runTestCLI(t, source, "23")
	if code != 0 || stderr != "" || !strings.Contains(out, "currently reports this workflow as manually disabled") ||
		!strings.Contains(out, "re-enable it from the Actions page") || !strings.Contains(out, "confirmed PR run") {
		t.Fatalf("text report: %d %q %q", code, out, stderr)
	}
}

func TestPRReportLeavesWorkflowStateUnknownAfterLookupFailure(t *testing.T) {
	source := missingWorkflowSource()
	source.workflowStateErr = github.ErrNotFound
	report := jsonPRReport(t, source, "23")
	if len(report.Workflows) != 1 || report.Workflows[0].WorkflowState != "" ||
		len(report.Workflows[0].ObservedRuns) != 1 || len(report.Warnings) != 1 ||
		!strings.Contains(report.Warnings[0], "Could not verify the current Actions state for .github/workflows/build.yml") {
		t.Fatalf("report: %+v", report)
	}
}
