package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

func jsonPRReport(t *testing.T, source *testSource, args ...string) prReport {
	t.Helper()
	code, out, stderr := runTestCLI(t, source, append(args, "--json")...)
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stdout=%q, stderr=%q", code, out, stderr)
	}
	var report prReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("parse report: %v\n%s", err, out)
	}
	return report
}

func TestPRReportFindsMissingRequiredCheckWithoutWorkflow(t *testing.T) {
	source := sampleSource()
	source.snapshot = github.CheckSnapshot{
		Complete: true, Commit: "head", MergeSHA: "merge", MergeState: "blocked",
		Checks: []github.Check{
			{Name: "preview", Kind: "check_run", State: "queued", Workflow: "Deploy"},
			{Name: "external/lint", Kind: "commit_status", State: "failure", URL: "https://ci.example.com/lint"},
			{Name: "review", Kind: "check_run", State: "neutral"},
		},
	}
	source.required = github.Requirements{Complete: true, Checks: []github.RequiredCheck{
		{Name: "Tests (ubuntu-latest)", AppID: githubActionsApp}, {Name: "review"},
	}}
	source.catalog = map[string][]github.WorkflowFile{
		"merge": {
			{Path: ".github/workflows/ci.yml", Data: []byte(source.workflows["merge"] + `jobs:
  test:
    name: Tests (${{ matrix.os }})
    strategy:
      matrix:
        os: [ubuntu-latest]
`)},
		},
	}
	source.runs = []github.Run{{
		ID: 123, Event: "pull_request", Path: ".github/workflows/ci.yml", HeadSHA: "head",
		Status: "queued", PullRequests: []github.RunPullRequest{{Number: 23}}, URL: "https://github.com/octo/project/actions/runs/123",
	}}

	report := jsonPRReport(t, source, "23")
	if report.Readiness.Reason != "required_check_missing" || len(report.Readiness.Blockers) != 1 ||
		!strings.Contains(report.Readiness.Blockers[0].Next, ".github/workflows/ci.yml:4") {
		t.Fatalf("missing check was not explained in the merge summary: %+v", report.Readiness)
	}
	if report.Outcome != "check_missing" || report.RequirementsLookup != "complete" ||
		report.CheckCommit != "head" || len(report.Checks) != 4 {
		t.Fatalf("unexpected overview: %+v", report)
	}
	check := report.Checks[0]
	if check.Name != "Tests (ubuntu-latest)" || !check.Required || check.Kind != "requirement" || check.State != "not_reported" {
		t.Errorf("missing check: %+v", check)
	}
	counts := report.checkCounts()
	for _, category := range []string{"missing", "fail", "pending", "pass"} {
		if counts[category] != 1 {
			t.Errorf("check counts: %v", counts)
		}
	}
	if len(report.Workflows) != 1 {
		t.Fatalf("workflow diagnoses: %+v", report.Workflows)
	}
	candidate := report.Workflows[0]
	if candidate.Path != ".github/workflows/ci.yml" ||
		len(candidate.Triggers) != 1 || candidate.Triggers[0].Reason != "path_filtered" || candidate.Triggers[0].Line != 4 ||
		len(candidate.ObservedRuns) != 1 || candidate.ObservedRuns[0].Status != "queued" || source.fileReads != 1 {
		t.Fatalf("workflow diagnosis: %+v (file reads: %d)", candidate, source.fileReads)
	}

	code, out, stderr := runTestCLI(t, source, "23")
	if code != 0 || stderr != "" || !strings.Contains(out, "not reported  Tests (ubuntu-latest)") ||
		!strings.Contains(out, ".github/workflows/ci.yml:4") || !strings.Contains(out, "https://ci.example.com/lint") {
		t.Fatalf("overview text: %d, stdout=%q, stderr=%q", code, out, stderr)
	}
}

func TestPRReportFocusesOnCheckLabel(t *testing.T) {
	source := sampleSource()
	source.snapshot = github.CheckSnapshot{
		Complete: true, Commit: "head", Checks: []github.Check{
			{Name: "Unit", Kind: "check_run", State: "success", Workflow: "CI"},
			{Name: "preview", Kind: "commit_status", State: "queued"},
		},
	}
	source.required = github.Requirements{Complete: true}
	code, out, stderr := runTestCLI(t, source, "23", "--check", "CI / Unit")
	if code != 0 || stderr != "" || !strings.Contains(out, "success  Unit [CI]") ||
		strings.Contains(out, "preview") || source.catalogReads != 0 {
		t.Fatalf("filtered overview: %d, stdout=%q, stderr=%q, catalog reads=%d", code, out, stderr, source.catalogReads)
	}
}

func TestPRReportInspectsPRWorkflowsWhenNoChecksAreReported(t *testing.T) {
	source := sampleSource()
	source.snapshot = github.CheckSnapshot{Complete: true, Commit: "head", MergeSHA: "merge"}
	source.required = github.Requirements{Complete: true}
	source.catalog = map[string][]github.WorkflowFile{
		"merge": {
			{Path: ".github/workflows/ci.yml", Data: []byte(source.workflows["merge"])},
			{Path: ".github/workflows/release.yml", Data: []byte("on: push\n")},
		},
	}
	report := jsonPRReport(t, source, "23", "--event", "pull_request")
	if report.Outcome != "no_checks_reported" || len(report.Checks) != 0 ||
		len(report.Workflows) != 1 || report.Workflows[0].Path != ".github/workflows/ci.yml" ||
		report.Workflows[0].Triggers[0].Reason != "path_filtered" || len(source.workflowStateReads) != 0 {
		t.Fatalf("no-check overview: %+v", report)
	}
}

func TestPRReportHandlesCheckEvidenceAndSourceLimits(t *testing.T) {
	snapshot := github.CheckSnapshot{Complete: false, Checks: []github.Check{
		{Name: "status", Kind: "commit_status", State: "success"},
		{Name: "other-app", Kind: "check_run", State: "success", AppID: 42},
		{Name: "known-app", Kind: "check_run", State: "success", AppID: 5},
	}}
	requirements := []github.RequiredCheck{
		{Name: "status", AppID: 5}, {Name: "other-app", AppID: 5},
		{Name: "known-app", AppID: 5}, {Name: "missing"}, {Name: "missing"},
	}
	checks := reconcileChecks(snapshot, requirements)
	if len(checks) != 6 {
		t.Fatalf("check rows: %+v", checks)
	}
	byRequirement := make(map[string]prCheck)
	for _, check := range checks {
		if check.Required {
			byRequirement[check.Name] = check
		}
	}
	for name, want := range map[string]string{
		"status": "source_unknown", "other-app": "unknown", "known-app": "success", "missing": "unknown",
	} {
		if got := byRequirement[name].State; got != want {
			t.Errorf("%s: got %s, want %s", name, got, want)
		}
	}
}

func TestPRReportRetriesAfterHeadChanges(t *testing.T) {
	source := sampleSource()
	next := source.pr
	next.HeadSHA = "new-head"
	source.nextPR = &next
	source.checkErrors = []error{github.ErrPullRequestChanged}
	source.snapshot = github.CheckSnapshot{Complete: true, Commit: "head", MergeSHA: "new-merge"}
	report := jsonPRReport(t, source, "23")
	if report.HeadSHA != "new-head" || source.prReads != 2 {
		t.Fatalf("did not refresh PR: %+v (%d reads)", report, source.prReads)
	}
}
