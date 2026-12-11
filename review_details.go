package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

func (report *prReport) explainReviews(ctx context.Context, source githubSource, pr github.PullRequest) {
	for i := range report.Readiness.Blockers {
		blocker := &report.Readiness.Blockers[i]
		if blocker.Code != "changes_requested" && blocker.Code != "review_required" {
			continue
		}
		details, err := source.Reviews(ctx, pr, blocker.Code)
		if err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("Could not read review details: %v", err))
			details = github.ReviewDetails{}
		}
		blocker.Review = &details
		if blocker.Code == "review_required" && slices.ContainsFunc(details.Requested, func(request github.RequestedReview) bool {
			return request.Kind == "user" || request.Kind == "team"
		}) {
			blocker.Next = "Follow up on the existing review requests."
		}
		return
	}
}

func writeReviewDetails(text *strings.Builder, details *github.ReviewDetails) {
	if details == nil {
		return
	}
	for _, change := range details.Changes {
		fmt.Fprint(text, "    Review requesting changes")
		if change.Reviewer != "" {
			fmt.Fprintf(text, " by @%s", oneLine(change.Reviewer))
		}
		fmt.Fprintf(text, "\n      %s\n", oneLine(change.URL))
	}
	for _, request := range details.Requested {
		fmt.Fprintf(text, "    Review requested from @%s", oneLine(request.Name))
		if request.Kind == "bot" {
			fmt.Fprint(text, " (bot)")
		}
		fmt.Fprintln(text)
		if request.URL != "" {
			fmt.Fprintf(text, "      %s\n", oneLine(request.URL))
		}
	}
	if !details.Complete {
		fmt.Fprintln(text, "    Some review details are unavailable.")
	}
}
