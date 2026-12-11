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
		ID: 123, Event: "pull_request", Path: files[0].Path, HeadSHA: "head", Status: "queued", PullRequests: []github.RunPullRequest{{Number: 23}},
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
	if len(report.Readiness.Blockers) != 1 || !strings.Contains(report.Readiness.Blockers[0].Next, "build.yml as manually disabled") {
		t.Fatalf("merge blocker has no workflow state: %+v", report.Readiness)
	}

	code, out, stderr := runTestCLI(t, source, "23")
	if code != 0 || stderr != "" || !strings.Contains(out, "currently reports this workflow as manually disabled") ||
		!strings.Contains(out, "re-enable it from the Actions page") || !strings.Contains(out, "confirmed PR run") {
		t.Fatalf("text report: %d %q %q", code, out, stderr)
	}
}

func TestPRReportUsesACurrentDeletedStateForAHistoricalWorkflow(t *testing.T) {
	source := missingWorkflowSource()
	const path = ".github/workflows/old-build.yml"
	source.catalog = nil
	source.checkHistory = []github.HistoricalCheck{{
		Commit: "old-head", Source: "pull_request",
		Check: github.Check{Name: "Build", Kind: "check_run", App: "github-actions",
			State: "success", URL: "https://github.com/octo/project/actions/runs/100/job/200"},
	}}
	source.runRecords = map[int64]github.Run{100: {ID: 100, Path: path}}
	source.workflowStates = map[string]string{path: "deleted"}

	report := jsonPRReport(t, source, "23")
	if len(report.Workflows) != 1 || report.Workflows[0].Path != path || report.Workflows[0].WorkflowState != "deleted" ||
		len(report.Workflows[0].Triggers) != 0 || !slices.Equal(report.Workflows[0].PreviousNames, []string{"Build"}) {
		t.Fatalf("history-only workflow: %+v", report.Workflows)
	}
	if len(report.Readiness.Blockers) != 1 || !strings.Contains(report.Readiness.Blockers[0].Next, "as deleted") {
		t.Fatalf("merge blocker has no deletion evidence: %+v", report.Readiness)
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

func TestFocusedWorkflowReportsActionsStateAlongsideTrigger(t *testing.T) {
	source := sampleSource()
	path := ".github/workflows/build.yml"
	source.workflowStates = map[string]string{path: "disabled_manually"}
	got := jsonReport(t, source, "23", "--workflow", path, "--event", "pull_request")
	if got.WorkflowState != "disabled_manually" || got.Outcome != "trigger_would_skip" ||
		len(got.Triggers) != 1 || !slices.Equal(source.workflowStateReads, []string{path}) {
		t.Fatalf("focused report: %+v, state lookups: %v", got, source.workflowStateReads)
	}
	code, out, stderr := runTestCLI(t, source, "23", "--workflow", path, "--event", "pull_request")
	if code != 0 || stderr != "" || !strings.Contains(out, "manually disabled") || !strings.Contains(out, "path") {
		t.Fatalf("exit %d, text %q, stderr %q", code, out, stderr)
	}
}

func TestFocusedWorkflowKeepsTriggerWhenActionsStateIsUnavailable(t *testing.T) {
	source := sampleSource()
	source.workflowStateErr = github.ErrNotFound
	got := jsonReport(t, source, "23", "--workflow", "build.yml", "--event", "pull_request")
	if got.WorkflowState != "" || got.Outcome != "trigger_would_skip" ||
		len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "Could not verify the current Actions state") {
		t.Fatalf("focused report: %+v", got)
	}
}
