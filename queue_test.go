package main

import (
	"strings"
	"testing"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

func queueSource() *testSource {
	source := sampleSource()
	source.snapshot = github.CheckSnapshot{
		Commit: "merge_group", MergeSHA: "merge", Complete: true,
		Queue: &github.QueueStatus{HeadSHA: "group", State: "awaiting_checks", Position: 2},
	}
	return source
}

func TestQueuedPRDiagnosesMissingMergeGroupTrigger(t *testing.T) {
	source := queueSource()
	const path = ".github/workflows/ci.yml"
	source.required = github.Requirements{Complete: true, Checks: []github.RequiredCheck{{Name: "Test"}}}
	source.catalog = map[string][]github.WorkflowFile{
		"group": {{Path: path, Data: []byte("on: pull_request\njobs:\n  test:\n    name: Test\n")}},
	}
	source.groupRuns = []github.Run{
		{ID: 100, Path: path, Event: mergeGroup, HeadSHA: "different-group", PullRequests: []github.RunPullRequest{{Number: 23}}},
	}
	got := jsonPRReport(t, source, "23")
	if got.CheckCommit != mergeGroup || got.Activity != checksRequested || got.Queue == nil ||
		len(got.Checks) != 1 || !got.Checks[0].Required || got.Outcome != "check_missing" ||
		len(got.Workflows) != 1 || len(got.Workflows[0].Triggers) != 1 || len(got.Workflows[0].ObservedRuns) != 0 {
		t.Fatalf("merge group report: %+v", got)
	}
	trigger := got.Workflows[0].Triggers[0]
	if trigger.Event != mergeGroup || trigger.WorkflowSHA != "group" || trigger.Reason != "event_not_configured" ||
		!strings.Contains(trigger.Next, "Add a merge_group trigger") || source.groupSHA != "group" || source.fileReads != 0 {
		t.Fatalf("merge group diagnosis: %+v", trigger)
	}
	_, body, _ := runTestCLI(t, source, "23")
	if !strings.Contains(body, "Merge queue #2 | awaiting checks | group group") {
		t.Fatalf("queue text: %q", body)
	}
}

func TestWorkflowReportFindsExactMergeGroupRunAndFailedJob(t *testing.T) {
	source := queueSource()
	const path = ".github/workflows/ci.yml"
	source.workflows["group"] = "on:\n  merge_group:\n    branches: [main]\n"
	source.groupRuns = []github.Run{
		{ID: 101, Path: path, Event: mergeGroup, HeadSHA: "different-group"},
		{ID: 100, Path: path, Event: mergeGroup, HeadSHA: "group", Status: "completed", Conclusion: "failure"},
	}
	source.jobs = []github.Job{{
		ID: 150, RunID: 100, Name: "Test", Status: "completed", Conclusion: "failure", Attempt: 2,
		Steps: []github.Step{{Name: "Go test", Number: 3, Conclusion: "failure"}},
	}}
	got := jsonReport(t, source, "23", "--workflow", "ci.yml", "--event", "merge_group", "--check", "Test")
	if got.Outcome != "run_observed" || got.Activity != checksRequested || len(got.ObservedRuns) != 1 ||
		got.ObservedRuns[0].ID != 100 || got.ObservedRuns[0].Association != mergeGroup ||
		len(got.Triggers) != 1 || got.Triggers[0].Status != "matches" ||
		got.Check == nil || got.Check.Job == nil || got.Check.Job.Attempt != 2 ||
		got.Check.Job.FirstFailedStep == nil || got.Check.Job.FirstFailedStep.Number != 3 {
		t.Fatalf("workflow report for merge group: %+v", got)
	}
}
