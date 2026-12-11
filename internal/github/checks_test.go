package github

import (
	"fmt"
	"strings"
	"testing"
)

func checkTestPR() PullRequest {
	return PullRequest{
		Repository: Repository{Host: "github.com", Owner: "team", Name: "project"},
		Number:     23, State: "open", HeadSHA: "head", BaseRef: "release/main", BaseSHA: "base",
	}
}

func checkArguments(merge bool) []string {
	repo := checkTestPR().Repository
	return append(graphqlArgs(repo, checkQuery(repo)), "--paginate",
		"-F", "number=23", "-F", fmt.Sprintf("merge=%v", merge))
}

func checkResponse(merge bool, nodes string) string {
	rollup := `"statusCheckRollup":{"contexts":{"nodes":[` + nodes + `]}}`
	commits := `"commits":{"nodes":[{"commit":{"oid":"head",` + rollup + `}}]}, "potentialMergeCommit":{"oid":"merge"}`
	if merge {
		commits = `"potentialMergeCommit":{"oid":"merge",` + rollup + `}`
	}
	return `{"data":{"repository":{"pullRequest":{"headRefOid":"head","baseRefName":"release/main",` +
		`"baseRefOid":"base","state":"OPEN","mergeStateStatus":"BLOCKED",` + commits + `}}}}`
}

func TestChecksReadsPaginatedHeadAndUsesConfiguredSource(t *testing.T) {
	client := withCalls(t,
		call{args: checkArguments(false), stdout: checkResponse(false, `
			{"__typename":"CheckRun","name":"Tests","status":"COMPLETED","conclusion":"ACTION_REQUIRED","isRequired":true,
			 "detailsUrl":"https://github.com/team/project/actions/runs/123",
			 "checkSuite":{"app":{"databaseId":15368,"slug":"github-actions"},"workflowRun":{"workflow":{"name":"CI"}}}}`) +
			checkResponse(false, `{"__typename":"StatusContext","context":"external","state":"PENDING","targetUrl":"https://example.org/pending"}`)},
		call{args: checkArguments(true), stdout: checkResponse(true, "")},
	)
	got, err := client.Checks(t.Context(), checkTestPR())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Complete || got.Commit != "head" || got.MergeState != "blocked" ||
		got.MergeSHA != "merge" || len(got.Checks) != 2 {
		t.Fatalf("snapshot: %+v", got)
	}
	if check := got.Checks[0]; !check.Required || check.State != "action_required" || check.Workflow != "CI" || check.AppID != 15368 {
		t.Errorf("check run: %+v", check)
	}
	if check := got.Checks[1]; check.Kind != "commit_status" || check.State != "pending" || check.URL == "" {
		t.Errorf("commit status: %+v", check)
	}
}

func TestChecksUsesTestMergeWhenItReportedChecks(t *testing.T) {
	client := withCalls(t,
		call{args: checkArguments(false), stdout: checkResponse(false, `{"__typename":"CheckRun","name":"Head","status":"COMPLETED","conclusion":"SUCCESS"}`)},
		call{args: checkArguments(true), stdout: checkResponse(true, `{"__typename":"CheckRun","name":"Merge","status":"QUEUED"}`)},
	)
	got, err := client.Checks(t.Context(), checkTestPR())
	if err != nil || !got.Complete || got.Commit != "merge" || len(got.Checks) != 1 || got.Checks[0].Name != "Merge" {
		t.Fatalf("test merge snapshot: %+v, %v", got, err)
	}
}

func TestChecksKeepsHeadEvidenceIfTestMergeLookupFails(t *testing.T) {
	client := withCalls(t,
		call{args: checkArguments(false), stdout: checkResponse(false, `{"__typename":"CheckRun","name":"Head","status":"QUEUED"}`)},
		call{args: checkArguments(true), stderr: "gh: request timed out", err: fmt.Errorf("exit status 1")},
	)
	got, err := client.Checks(t.Context(), checkTestPR())
	if err != nil || got.Complete || got.Commit != "head" || len(got.Checks) != 1 || len(got.Warnings) != 1 {
		t.Fatalf("partial snapshot: %+v, %v", got, err)
	}
}

func TestChecksReadsMergedPullRequestHistory(t *testing.T) {
	pr := checkTestPR()
	pr.State = "closed"
	response := checkResponse(false, `{"__typename":"CheckRun","name":"CI","status":"COMPLETED","conclusion":"SUCCESS"}`)
	client := withCalls(t, call{args: checkArguments(false), stdout: strings.Replace(response, `"OPEN"`, `"MERGED"`, 1)})
	got, err := client.Checks(t.Context(), pr)
	if err != nil || !got.Complete || got.MergeSHA != "" || len(got.Checks) != 1 {
		t.Fatalf("merged PR snapshot: %+v, %v", got, err)
	}
}

func TestRequirementsReadsClassicAndActiveRulesetChecks(t *testing.T) {
	client := withCalls(t,
		call{args: apiArgs("github.com", "repos/team/project/branches/release%2Fmain", false), stdout: `
			{"name":"release/main","protection":{"required_status_checks":{
				"contexts":["Tests","Old"],
				"checks":[{"context":"Tests","app_id":15368}]
			}}}`},
		call{args: apiArgs("github.com", "repos/team/project/rules/branches/release%2Fmain", true), stdout: `
			[{"type":"pull_request"}]
			[{"type":"required_status_checks","parameters":{"required_status_checks":[
				{"context":"Deploy","integration_id":42}
			]}}]`},
	)
	got := client.Requirements(t.Context(), checkTestPR())
	if !got.Complete || len(got.Checks) != 3 ||
		got.Checks[0] != (RequiredCheck{Name: "Tests", AppID: 15368}) ||
		got.Checks[1] != (RequiredCheck{Name: "Old"}) ||
		got.Checks[2] != (RequiredCheck{Name: "Deploy", AppID: 42}) {
		t.Fatalf("requirements: %+v", got)
	}
}

func TestWorkflowCatalogKeepsReadableYAMLWhenSomeFilesAreUnavailable(t *testing.T) {
	pr := checkTestPR()
	client := withCalls(t, call{
		args: append(graphqlArgs(pr.Repository, workflowTreeQuery), "-f", "expression=merge:.github/workflows"),
		stdout: `{"data":{"repository":{"object":{"__typename":"Tree","entries":[
			{"name":"example.txt","type":"blob","object":{"text":"text"}},
			{"name":"ci.yaml","type":"blob","object":{"text":"on: pull_request"}},
			{"name":"other.yml","type":"blob","object":{"isTruncated":true,"text":""}}
		]}}}}`,
	})
	got, err := client.Workflows(t.Context(), pr.Repository, "merge")
	if err == nil || len(got) != 1 || got[0].Path != ".github/workflows/ci.yaml" || string(got[0].Data) != "on: pull_request" {
		t.Fatalf("workflow catalog: %+v, %v", got, err)
	}
}
