package main

import (
	"strings"
	"testing"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

func TestPRReportShowsExactFailedJobAttempt(t *testing.T) {
	source := sampleSource()
	ciURL := "https://github.com/octo/project/actions/runs/48584637926/job/149287491794"
	source.snapshot = github.CheckSnapshot{Complete: true, Checks: []github.Check{
		{Name: "Windows", Kind: "check_run", App: "github-actions", State: "failure", URL: ciURL},
		{Name: "External", Kind: "commit_status", State: "failure", URL: "https://build.example.com/check"},
	}}
	source.jobRecords = map[github.JobRef]github.Job{
		{Repository: source.pr.Repository, RunID: 48584637926, JobID: 149287491794}: {
			ID: 149287491794, RunID: 48584637926, Attempt: 2, Steps: []github.Step{
				{Name: "Checkout", Number: 1, Conclusion: "success"},
				{Name: "Cleanup", Number: 7, Conclusion: "failure"},
				{Name: "Run integration tests", Number: 5, Conclusion: "failure"},
			},
		},
	}
	report := jsonPRReport(t, source, "23")
	if len(report.Checks) != 2 || report.Checks[0].Job != nil || len(report.Warnings) != 0 {
		t.Fatalf("report: %+v", report)
	}
	job := report.Checks[1].Job
	if job == nil || job.Attempt != 2 || job.FirstFailedStep == nil || job.FirstFailedStep.Number != 5 {
		t.Fatalf("Windows job: %+v", job)
	}
	code, text, stderr := runTestCLI(t, source, "23", "--check", "Windows")
	if code != 0 || stderr != "" || !strings.Contains(text, "Run attempt 2") ||
		!strings.Contains(text, "Step 5 (failure)  Run integration tests") || !strings.Contains(text, ciURL) {
		t.Fatalf("report text: %d %q %q", code, text, stderr)
	}
}

func TestUnavailableActionsJobKeepsCheckFailure(t *testing.T) {
	source := sampleSource()
	source.snapshot = github.CheckSnapshot{Complete: true, Checks: []github.Check{{
		Name: "CI", Kind: "check_run", App: "github-actions", State: "failure",
		URL: "https://github.com/octo/project/actions/runs/123/job/456",
	}}}
	report := jsonPRReport(t, source, "23")
	if report.Outcome != "check_failed" || report.Checks[0].Job != nil ||
		len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], "job details unavailable") {
		t.Fatalf("report: %+v", report)
	}
}
