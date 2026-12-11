package github

import (
	"slices"
	"testing"
)

func TestRequirementsIncludesTheVisibleReviewRules(t *testing.T) {
	pr := checkTestPR()
	pr.BaseRef = "main"
	client := withCalls(t,
		call{args: apiArgs("github.com", "repos/team/project/branches/main", false),
			stdout: `{"name":"main","protection":{"required_status_checks":{"contexts":[]}}}`},
		call{args: apiArgs("github.com", "repos/team/project/rules/branches/main", true),
			stdout: `[{"type":"pull_request","parameters":{"required_approving_review_count":1,"require_code_owner_review":true}},{"type":"pull_request","parameters":{"required_approving_review_count":2,"require_last_push_approval":true,"required_review_thread_resolution":true}}]`},
	)
	want := ReviewPolicy{RequiredApprovals: 2, CodeOwnerReview: true, LastPushApproval: true, ResolveThreads: true}
	got := client.Requirements(t.Context(), pr)
	if !got.Complete || got.ReviewPolicy != want {
		t.Fatalf("rules: %+v", got)
	}
}

func TestUnresolvedReviewThreadsKeepsOnlyOpenThreadsOnThisPR(t *testing.T) {
	pr := checkTestPR()
	pr.BaseRef, pr.BaseSHA, pr.HeadSHA = "main", "base", "head"
	first := `{"data":{"repository":{"pullRequest":{"headRefOid":"head","baseRefName":"main","baseRefOid":"base","state":"OPEN","mergeStateStatus":"BLOCKED","reviewThreads":{"nodes":[{"id":"open-1","isResolved":false,"comments":{"nodes":[{"url":"https://github.com/team/project/pull/23#discussion_r1"}]}},{"id":"resolved","isResolved":true},{"id":"open-hidden","isResolved":false}]}}}}}`
	second := `{"data":{"repository":{"pullRequest":{"headRefOid":"head","baseRefName":"main","baseRefOid":"base","state":"OPEN","mergeStateStatus":"BLOCKED","reviewThreads":{"nodes":[{"id":"open-1","isResolved":false},null]}}}}}`
	client := withCalls(t,
		call{args: append(graphqlArgs(pr.Repository, unresolvedThreadsQuery), "--paginate", "-F", "number=23"), stdout: first + "\n" + second},
	)
	got, err := client.UnresolvedReviewThreads(t.Context(), pr)
	want := []ReviewThread{{ID: "open-1", URL: "https://github.com/team/project/pull/23#discussion_r1"}, {ID: "open-hidden"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("threads: %+v, %v", got, err)
	}
}
