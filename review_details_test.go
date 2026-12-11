package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

func TestPRReportLinksReviewEvidence(t *testing.T) {
	source := sampleSource()
	source.snapshot = github.CheckSnapshot{
		MergeState: "blocked", ReviewDecision: "changes_requested", Complete: true,
		Checks: []github.Check{{Name: "CI", State: "success", Required: true}},
	}
	change := github.ChangeRequest{Reviewer: "alice", URL: "https://github.com/octo/project/pull/23#pullrequestreview-25", Commit: "head"}
	source.reviews = &github.ReviewDetails{Changes: []github.ChangeRequest{change}, Complete: true}
	report := jsonPRReport(t, source, "23")
	if report.Readiness.Reason != "changes_requested" || len(report.Readiness.Blockers) != 1 {
		t.Fatalf("readiness: %+v", report.Readiness)
	}
	details := report.Readiness.Blockers[0].Review
	if details == nil || !details.Complete || len(details.Changes) != 1 || details.Changes[0] != change {
		t.Fatalf("review details: %+v", details)
	}
	code, out, diagnostics := runTestCLI(t, source, "23")
	if code != 0 || diagnostics != "" || !strings.Contains(out, "Review requesting changes by @alice") || !strings.Contains(out, change.URL) {
		t.Fatalf("review output: %d %q %q", code, out, diagnostics)
	}
	source.snapshot.MergeState = "clean"
	runTestCLI(t, source, "23")
	if source.reviewReads != 2 {
		t.Fatalf("review reads: %d", source.reviewReads)
	}
}

func TestReviewRequestsAndPartialEvidenceKeepGitHubReviewDecision(t *testing.T) {
	source := sampleSource()
	source.snapshot = github.CheckSnapshot{MergeState: "blocked", ReviewDecision: "review_required", Complete: true}
	source.reviews = &github.ReviewDetails{Requested: []github.RequestedReview{
		{Kind: "team", Name: "org/platform", URL: "https://github.com/orgs/org/teams/platform"},
	}}
	report := jsonPRReport(t, source, "23")
	blocker := report.Readiness.Blockers[0]
	if report.Readiness.Reason != "review_required" || blocker.Next != "Follow up on the existing review requests." ||
		blocker.Review == nil || blocker.Review.Complete || blocker.Review.Requested[0].Name != "org/platform" {
		t.Fatalf("readiness: %+v", report.Readiness)
	}
	code, out, _ := runTestCLI(t, source, "23", "--exit-code")
	if code != 3 || !strings.Contains(out, "Review requested from @org/platform") || !strings.Contains(out, "Some review details are unavailable.") {
		t.Fatalf("review output: %d %q", code, out)
	}
	source.reviews = &github.ReviewDetails{Requested: []github.RequestedReview{
		{Kind: "bot", Name: "helper", URL: "https://github.com/apps/helper"},
	}, Complete: true}
	code, out, _ = runTestCLI(t, source, "23", "--exit-code")
	if code != 3 || !strings.Contains(out, "Review requested from @helper (bot)") ||
		!strings.Contains(out, "Request a review from someone who can approve this PR.") {
		t.Fatalf("bot review output: %d %q", code, out)
	}
	source.reviewErr = errors.New("permission denied")
	code, out, _ = runTestCLI(t, source, "23", "--exit-code")
	if code != 3 || !strings.Contains(out, "Approving review required") || strings.Contains(out, "@org/platform") {
		t.Fatalf("review fallback: %d %q", code, out)
	}
}
