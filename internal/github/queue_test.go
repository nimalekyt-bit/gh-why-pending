package github

import (
	"errors"
	"strings"
	"testing"
)

func queueRequest(pr PullRequest) []string {
	return append(graphqlArgs(pr.Repository, queueCheckQuery), "--paginate", "-F", "number=23")
}

func queueResponse(sha, nodes string) string {
	base := checkResponse(false, "")
	entry := `"isInMergeQueue":true,"mergeQueueEntry":{"state":"AWAITING_CHECKS","position":2,"headCommit":{"oid":"` + sha +
		`","statusCheckRollup":{"contexts":{"nodes":[` + nodes + `]}}}},`
	return strings.Replace(base, `"potentialMergeCommit":`, entry+`"potentialMergeCommit":`, 1)
}

func TestChecksUseTheActiveMergeGroupCommit(t *testing.T) {
	pr := checkTestPR()
	client := withCalls(t,
		call{args: checkArguments(false), stdout: queueResponse("group", "")},
		call{args: queueRequest(pr), stdout: queueResponse("group", `{"__typename":"CheckRun","name":"Queue CI","status":"IN_PROGRESS"}`)},
	)
	got, err := client.Checks(t.Context(), pr)
	if err != nil || !got.Complete || got.Commit != "merge_group" || got.Queue == nil ||
		got.Queue.HeadSHA != "group" || got.Queue.Position != 2 || got.Queue.State != "awaiting_checks" ||
		len(got.Checks) != 1 || got.Checks[0].Name != "Queue CI" || got.Checks[0].State != "in_progress" {
		t.Fatalf("queue check snapshot: %+v, %v", got, err)
	}
}

func TestChecksRetryWhenMergeGroupChanges(t *testing.T) {
	pr := checkTestPR()
	client := withCalls(t,
		call{args: checkArguments(false), stdout: queueResponse("group", "")},
		call{args: queueRequest(pr), stdout: queueResponse("replacement-group", "")},
	)
	if _, err := client.Checks(t.Context(), pr); !errors.Is(err, ErrPullRequestChanged) {
		t.Fatalf("queue commit change: %v", err)
	}
}

func TestChecksDoNotClaimMissingGroupChecksBeforeACommitExists(t *testing.T) {
	pr := checkTestPR()
	client := withCalls(t, call{args: checkArguments(false), stdout: queueResponse("", "")})
	got, err := client.Checks(t.Context(), pr)
	if err != nil || got.Complete || got.Commit != "head" || got.Queue == nil ||
		got.Queue.HeadSHA != "" || len(got.Warnings) != 1 {
		t.Fatalf("queue without a commit: %+v, %v", got, err)
	}
}

func TestGroupRunsUsesBothTheGroupSHAAndEvent(t *testing.T) {
	pr := checkTestPR()
	client := withCalls(t, call{
		args:   apiArgs("github.com", "repos/team/project/actions/runs?event=merge_group&head_sha=group&per_page=100", true),
		stdout: `{"workflow_runs":[{"id":21,"event":"merge_group","head_sha":"group"}]}`,
	})
	runs, err := client.GroupRuns(t.Context(), pr.Repository, "group")
	if err != nil || len(runs) != 1 || runs[0].Event != "merge_group" || runs[0].HeadSHA != "group" {
		t.Fatalf("merge group runs: %+v, %v", runs, err)
	}
}
