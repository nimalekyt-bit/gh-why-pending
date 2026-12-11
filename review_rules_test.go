package main

import (
	"strings"
	"testing"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

func TestPRReportExplainsUnresolvedThreadsOnlyWhenTheBranchRequiresIt(t *testing.T) {
	source := sampleSource()
	source.snapshot = github.CheckSnapshot{Complete: true, MergeState: "blocked",
		ReviewPolicy: github.ReviewPolicy{RequiredApprovals: 1, CodeOwnerReview: true},
		Checks:       []github.Check{{Name: "Build", Kind: "check_run", State: "success", Required: true}},
	}
	source.required = github.Requirements{Complete: true}
	thread := github.ReviewThread{ID: "thread", URL: "https://github.com/octo/project/pull/23#discussion_r1"}
	source.reviewThreads = []github.ReviewThread{thread}
	got := jsonPRReport(t, source, "23")
	if source.reviewThreadReads != 0 || got.Readiness.Reason != "policy_details_unavailable" {
		t.Fatalf("unenforced thread: %+v", got.Readiness)
	}

	source.required.ReviewPolicy = github.ReviewPolicy{ResolveThreads: true, RequiredApprovals: 2}
	got = jsonPRReport(t, source, "23")
	if source.reviewThreadReads != 1 || got.ReviewPolicy.RequiredApprovals != 2 || !got.ReviewPolicy.CodeOwnerReview ||
		got.Readiness.Reason != "unresolved_review_threads" || len(got.Readiness.Blockers) != 1 ||
		len(got.Readiness.Blockers[0].ReviewThreads) != 1 || got.Readiness.Blockers[0].ReviewThreads[0] != thread {
		t.Fatalf("enforced thread: %+v, policy: %+v", got.Readiness, got.ReviewPolicy)
	}
	code, text, stderr := runTestCLI(t, source, "23", "--exit-code")
	if code != 3 || stderr != "" || !strings.Contains(text, thread.URL) ||
		!strings.Contains(text, "2 approving reviews, code owner review, resolution of review threads") {
		t.Fatalf("merge overview: %d %q %q", code, text, stderr)
	}
}
