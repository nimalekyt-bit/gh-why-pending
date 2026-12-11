package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

func (report *prReport) readReviewThreads(ctx context.Context, source githubSource, pr github.PullRequest) {
	if pr.State != "open" || report.MergeState != "blocked" || !report.ReviewPolicy.ResolveThreads || report.retryAfter > 0 {
		return
	}
	threads, err := source.UnresolvedReviewThreads(ctx, pr)
	if err != nil {
		report.Warnings = append(report.Warnings, fmt.Sprintf("Could not read all unresolved review threads: %v", err))
		report.retryAfter, _ = github.RetryDelay(err)
	}
	if len(threads) == 0 {
		return
	}
	summary := "An open review thread requires resolution"
	if len(threads) > 1 {
		summary = fmt.Sprintf("%d open review threads require resolution", len(threads))
	}
	blocker := mergeBlocker{
		Code: "unresolved_review_threads", Summary: summary,
		Next: "Resolve the open review conversations.", ReviewThreads: threads,
	}
	readiness := &report.Readiness
	if readiness.State != "blocked" || len(readiness.Blockers) == 0 {
		readiness.State, readiness.Reason, readiness.Summary = "blocked", blocker.Code, blocker.Summary
		readiness.Detail = ""
		readiness.Blockers = append([]mergeBlocker{blocker}, readiness.Blockers...)
	} else {
		readiness.Blockers = append(readiness.Blockers, blocker)
	}
}

func writeReviewPolicy(text *strings.Builder, policy github.ReviewPolicy) {
	var requirements []string
	switch {
	case policy.RequiredApprovals == 1:
		requirements = append(requirements, "one approving review")
	case policy.RequiredApprovals > 1:
		requirements = append(requirements, fmt.Sprintf("%d approving reviews", policy.RequiredApprovals))
	}
	if policy.CodeOwnerReview {
		requirements = append(requirements, "code owner review")
	}
	if policy.LastPushApproval {
		requirements = append(requirements, "approval of the latest push")
	}
	if policy.ResolveThreads {
		requirements = append(requirements, "resolution of review threads")
	}
	if len(requirements) > 0 {
		fmt.Fprintf(text, "  Visible branch review rules require %s.\n", strings.Join(requirements, ", "))
	}
	if policy.DismissStaleReviews {
		fmt.Fprintln(text, "  New changes can dismiss earlier approvals.")
	}
}
