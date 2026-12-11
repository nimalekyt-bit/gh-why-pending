package github

import (
	"fmt"
	"testing"
)

func TestCheckHistoryKeepsEarlierActionsSuccesses(t *testing.T) {
	pr := checkTestPR()
	success := `{"__typename":"CheckRun","name":"CI","status":"COMPLETED","conclusion":"SUCCESS","detailsUrl":"https://github.com/team/project/actions/runs/123/job/456","checkSuite":{"app":{"slug":"github-actions","databaseId":15368}}}`
	failed := `{"__typename":"CheckRun","name":"failed","status":"COMPLETED","conclusion":"FAILURE","checkSuite":{"app":{"slug":"github-actions"}}}`
	checks := fmt.Sprintf(`{"statusCheckRollup":{"contexts":{"nodes":[%s,%s]}}}`, success, failed)
	commitWithChecks := func(oid string) string {
		return fmt.Sprintf(`{"oid":%q,%s}`, oid, checks[1:len(checks)-1])
	}
	response := fmt.Sprintf(`{"data":{"repository":{
		"pullRequest":{"headRefOid":"head","baseRefOid":"base","commits":{"nodes":[{"commit":%s},{"commit":%s}]}},
		"base":{"oid":"base","history":{"nodes":[%s]}}
	}}}`, commitWithChecks("old-head"), commitWithChecks("head"), commitWithChecks("base"))
	client := withCalls(t, call{
		args:   append(graphqlArgs(pr.Repository, checkHistoryQuery), "-F", "number=23", "-f", "base=base"),
		stdout: response,
	})
	history, err := client.CheckHistory(t.Context(), pr)
	if err != nil || len(history) != 2 || history[0].Commit != "old-head" || history[0].Source != "pull_request" ||
		history[1].Commit != "base" || history[1].Source != "base_branch" || history[1].Check.Name != "CI" {
		t.Fatalf("check history: %+v, %v", history, err)
	}
}
