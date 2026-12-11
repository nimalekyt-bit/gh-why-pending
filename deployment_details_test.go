package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

func TestFocusedWorkflowOnlyReadsDeploymentsForConfirmedWaitingRuns(t *testing.T) {
	source := sampleSource()
	waiting := github.Run{
		ID: 22, Path: ".github/workflows/deploy.yml", Event: pullRequest, Status: "waiting",
		HeadSHA: "head", HeadBranch: "feature", HeadRepository: "octo/project", PullRequests: []int{23},
	}
	sameHead, complete, approval := waiting, waiting, waiting
	sameHead.ID, sameHead.PullRequests = 23, nil
	complete.ID, complete.Status, complete.Conclusion = 24, "completed", "success"
	approval.ID, approval.Status, approval.Conclusion = 25, "completed", "action_required"
	source.runs = []github.Run{sameHead, approval, complete, waiting}
	source.pendingDeployments = map[int64][]github.PendingDeployment{
		22: {{Environment: "preview", WaitTimerMinutes: 5}},
		25: {{Environment: "production", HasReviewers: true}},
	}
	got := jsonReport(t, source, "23", "--workflow", "deploy.yml", "--event", "pull_request")
	if got.Outcome != "run_observed" || !slices.Equal(source.deploymentReads, []int64{25, 22}) ||
		len(got.ObservedRuns) != 4 || len(got.ObservedRuns[0].PendingDeployments) != 1 ||
		got.ObservedRuns[0].PendingDeployments[0].Environment != "production" ||
		len(got.ObservedRuns[1].PendingDeployments) != 0 || len(got.ObservedRuns[2].PendingDeployments) != 0 ||
		len(got.ObservedRuns[3].PendingDeployments) != 1 || got.ObservedRuns[3].PendingDeployments[0].WaitTimerMinutes != 5 {
		t.Fatalf("focused report: %+v, reads: %v", got, source.deploymentReads)
	}

	code, out, stderr := runTestCLI(t, source, "23", "--workflow", "deploy.yml", "--event", "pull_request")
	if code != 0 || stderr != "" || !strings.Contains(out, "Environment \"production\" has pending deployment protection.") ||
		!strings.Contains(out, "wait timer 5 minutes") {
		t.Fatalf("exit %d, text %q, stderr %q", code, out, stderr)
	}
}

func TestOverviewNamesDeploymentProtectionForConfirmedCheck(t *testing.T) {
	source := sampleSource()
	check := github.Check{
		Name: "Deploy", Kind: "check_run", State: "waiting", App: "github-actions", AppID: githubActionsApp, Required: true,
		URL: "https://github.com/octo/project/actions/runs/22/job/123",
	}
	source.snapshot = github.CheckSnapshot{Complete: true, Commit: "head", MergeState: "blocked", Checks: []github.Check{check}}
	source.runRecords = map[int64]github.Run{
		22: {ID: 22, Event: pullRequest, HeadSHA: "head", PullRequests: []int{23}, Status: "waiting",
			URL: "https://github.com/octo/project/actions/runs/22"},
	}
	canApprove := true
	source.pendingDeployments = map[int64][]github.PendingDeployment{
		22: {{Environment: "production", CanApprove: &canApprove}},
	}
	got := jsonPRReport(t, source, "23")
	if got.Outcome != "check_pending" || len(got.Readiness.Blockers) != 1 ||
		got.Checks[0].DeploymentRun == nil || got.Readiness.Blockers[0].DeploymentRun == nil ||
		!strings.Contains(got.Readiness.Blockers[0].Next, "production") ||
		got.Readiness.Blockers[0].URL != check.URL || !slices.Equal(source.deploymentReads, []int64{22}) {
		t.Fatalf("overview: %+v, reads: %v", got, source.deploymentReads)
	}

	source.deploymentReads = nil
	source.runRecords[22] = github.Run{ID: 22, Event: pullRequest, HeadSHA: "another-sha", PullRequests: []int{23}, Status: "waiting"}
	stale := jsonPRReport(t, source, "23")
	if len(source.deploymentReads) != 0 || stale.Checks[0].DeploymentRun != nil ||
		!strings.Contains(stale.Readiness.Blockers[0].Next, "finish") {
		t.Fatalf("stale run was treated as confirmed: %+v, reads: %v", stale, source.deploymentReads)
	}
}

func TestPendingDeploymentLookupFailuresKeepTheConfirmedWorkflowRun(t *testing.T) {
	source := sampleSource()
	source.runs = []github.Run{{
		ID: 22, Path: ".github/workflows/deploy.yml", Event: pullRequest, Status: "waiting",
		HeadSHA: "head", PullRequests: []int{23},
	}}
	source.pendingDeploymentErr = errors.New("HTTP 403: access denied")
	got := jsonReport(t, source, "23", "--workflow", "deploy.yml", "--event", "pull_request")
	if got.Outcome != "run_observed" || len(got.ObservedRuns[0].PendingDeployments) != 0 ||
		len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "Could not read pending deployments for Actions run 22") {
		t.Fatalf("focused report: %+v", got)
	}
}
