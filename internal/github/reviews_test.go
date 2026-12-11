package github

import (
	"errors"
	"strings"
	"testing"
)

func TestReviewsReturnsCurrentChangeRequestsAndRequestedReviewers(t *testing.T) {
	pr := checkTestPR()
	client := withCalls(t, call{
		args:   append(graphqlArgs(pr.Repository, reviewDetailsQuery), "-F", "number=23", "-F", "changes=true"),
		stdout: reviewResponse,
	})
	got, err := client.Reviews(t.Context(), pr, "changes_requested")
	if err != nil || got.Complete || len(got.Changes) != 2 || len(got.Requested) != 3 {
		t.Fatalf("review details: %+v, %v", got, err)
	}
	if got.Changes[0] != (ChangeRequest{Reviewer: "alice", URL: "https://github.com/team/project/pull/23#pullrequestreview-1", Commit: "earlier-head"}) ||
		got.Changes[1] != (ChangeRequest{URL: "https://github.com/team/project/pull/23#pullrequestreview-5"}) {
		t.Fatalf("change requests: %+v", got.Changes)
	}
	if got.Requested[0] != (RequestedReview{Kind: "user", Name: "bob", URL: "https://github.com/bob"}) ||
		got.Requested[1] != (RequestedReview{Kind: "team", Name: "org/platform", URL: "https://github.com/orgs/org/teams/platform"}) ||
		got.Requested[2] != (RequestedReview{Kind: "bot", Name: "helper", URL: "https://github.com/apps/helper"}) {
		t.Fatalf("requested reviewers: %+v", got.Requested)
	}
}

func TestReviewsDoNotAttachEvidenceToAChangedPullRequest(t *testing.T) {
	pr := checkTestPR()
	for _, body := range []string{
		strings.Replace(reviewResponse, `"headRefOid": "head"`, `"headRefOid": "new-head"`, 1),
		strings.Replace(reviewResponse, `"reviewDecision": "CHANGES_REQUESTED"`, `"reviewDecision": "APPROVED"`, 1),
	} {
		client := withCalls(t, call{
			args: append(graphqlArgs(pr.Repository, reviewDetailsQuery), "-F", "number=23", "-F", "changes=true"), stdout: body,
		})
		got, err := client.Reviews(t.Context(), pr, "changes_requested")
		if !errors.Is(err, ErrPullRequestChanged) || len(got.Changes) != 0 || len(got.Requested) != 0 {
			t.Fatalf("stale review details: %+v, %v", got, err)
		}
	}
}

const reviewResponse = `{
  "data": {
    "repository": {
      "pullRequest": {
        "headRefOid": "head",
        "baseRefName": "release/main",
        "baseRefOid": "base",
        "state": "OPEN",
        "reviewDecision": "CHANGES_REQUESTED",
        "latestOpinionatedReviews": {
          "pageInfo": {"hasNextPage": true},
          "nodes": [
            {"state": "CHANGES_REQUESTED", "url": "https://github.com/team/project/pull/23#pullrequestreview-1", "author": {"login": "alice"}, "commit": {"oid": "earlier-head"}},
            {"state": "APPROVED", "url": "https://github.com/team/project/pull/23#pullrequestreview-4", "author": {"login": "frank"}},
            {"state": "CHANGES_REQUESTED", "url": "https://github.com/team/project/pull/23#pullrequestreview-5", "author": null, "commit": null}
          ]
        },
        "reviewRequests": {
          "pageInfo": {"hasNextPage": false},
          "nodes": [
            {"requestedReviewer": {"__typename": "User", "login": "bob", "url": "https://github.com/bob"}},
            {"requestedReviewer": {"__typename": "Team", "combinedSlug": "org/platform", "url": "https://github.com/orgs/org/teams/platform"}},
            {"requestedReviewer": {"__typename": "Bot", "login": "helper", "url": "https://github.com/apps/helper"}},
            {"requestedReviewer": null}
          ]
        }
      }
    }
  }
}`
