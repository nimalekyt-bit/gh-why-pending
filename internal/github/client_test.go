package github

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
)

type call struct {
	args   []string
	stdout string
	stderr string
	err    error
}

func withCalls(t *testing.T, calls ...call) *Client {
	t.Helper()
	next := 0
	t.Cleanup(func() {
		if next != len(calls) {
			t.Errorf("used %d of %d GitHub calls", next, len(calls))
		}
	})
	return &Client{run: func(_ context.Context, args ...string) ([]byte, []byte, error) {
		t.Helper()
		if next >= len(calls) {
			t.Fatalf("unexpected gh command: %q", args)
		}
		current := calls[next]
		next++
		if !reflect.DeepEqual(args, current.args) {
			t.Fatalf("gh arguments:\n got %q\nwant %q", args, current.args)
		}
		return []byte(current.stdout), []byte(current.stderr), current.err
	}}
}

func apiArgs(host, endpoint string, paginate bool) []string {
	args := []string{"api", "--method", "GET", "--hostname", host, "--header", "Accept: application/vnd.github+json"}
	if paginate {
		args = append(args, "--paginate")
	}
	return append(args, endpoint)
}

func TestPullRequestReadsPinnedMetadata(t *testing.T) {
	client := withCalls(t, call{
		args: apiArgs("ghe.example.com", "repos/old-team/project/pulls/23", false),
		stdout: `{
			"number":23,"html_url":"https://ghe.example.com/team/project/pull/23","state":"open",
			"base":{"ref":"release/1","sha":"base-sha","repo":{"full_name":"team/project","id":431}},
			"head":{"ref":"fix-branch","sha":"head-sha","repo":{"full_name":"fork/project"}},
			"merge_commit_sha":"merge-sha","mergeable":true,"changed_files":3,"commits":1
		}`,
	})
	pr, err := client.PullRequest(context.Background(), "#23", "GHE.EXAMPLE.COM/old-team/project")
	if err != nil {
		t.Fatal(err)
	}
	if pr.Repository.String() != "ghe.example.com/team/project" || pr.RepositoryID != 431 || pr.Number != 23 || pr.State != "open" ||
		pr.BaseRef != "release/1" || pr.BaseSHA != "base-sha" || pr.HeadRef != "fix-branch" ||
		pr.HeadSHA != "head-sha" || pr.HeadRepository != "fork/project" ||
		pr.MergeSHA != "merge-sha" || pr.Mergeable == nil || !*pr.Mergeable ||
		pr.ChangedFiles != 3 || pr.Commits != 1 || pr.URL != "https://ghe.example.com/team/project/pull/23" {
		t.Fatalf("unexpected pull request: %+v", pr)
	}
}

func TestResolvePullFromCurrentBranch(t *testing.T) {
	client := withCalls(t, call{
		args:   []string{"pr", "view", "--json", "url"},
		stdout: `{"url":"https://github.com/team/project/pull/23/files?diff=split"}`,
	})
	repo, number, err := client.resolvePull(context.Background(), "", "")
	if err != nil || repo.String() != "team/project" || number != 23 {
		t.Fatalf("resolved %v#%d: %v", repo, number, err)
	}
}

func TestResolvePullFromHeadBranch(t *testing.T) {
	t.Setenv("GH_HOST", "ghe.example.com")
	for _, tt := range []struct {
		name, selector, override, repoArg, positional, found, wantErr string
	}{
		{"current repository", "feature/name", "", "", "feature/name", "team/project", ""},
		{"GitHub.com override", "feature/name", "github.com/Team/Project", "github.com/Team/Project", "feature/name", "team/project", ""},
		{"Enterprise default", "feature/name", "team/project", "ghe.example.com/team/project", "feature/name", "ghe.example.com/team/project", ""},
		{"dash-prefixed selector", "--web", "", "", "--web", "team/project", ""},
		{"number has precedence", "#023", "", "", "23", "team/project", ""},
		{"unexpected repository", "feature/name", "github.com/team/project", "github.com/team/project", "feature/name", "team/other", "does not match --repo"},
		{"unexpected host", "feature/name", "github.com/team/project", "github.com/team/project", "feature/name", "ghe.example.com/team/project", "does not match --repo"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args := []string{"pr", "view", "--json", "url"}
			if tt.repoArg != "" {
				args = append(args, "--repo", tt.repoArg)
			}
			hostPath := tt.found
			if strings.Count(hostPath, "/") == 1 {
				hostPath = "github.com/" + hostPath
			}
			client := withCalls(t, call{
				args:   append(args, "--", tt.positional),
				stdout: fmt.Sprintf(`{"url":"https://%s/pull/23"}`, hostPath),
			})
			repo, number, err := client.resolvePull(t.Context(), tt.selector, tt.override)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("got %v, want error containing %q", err, tt.wantErr)
				}
			} else if err != nil || repo.String() != tt.found || number != 23 {
				t.Fatalf("resolved %v#%d: %v", repo, number, err)
			}
		})
	}
}

func TestResolvePullRejectsUnconfirmedHostAndRepoMismatch(t *testing.T) {
	t.Setenv("GH_HOST", "")
	client := withCalls(t)
	for _, tc := range []struct {
		selector, override, want string
	}{
		{"https://other.example.com/team/project/pull/23", "", "confirm the Enterprise host"},
		{"https://github.com/team/project/pull/23", "team/other", "does not match"},
		{"https://user:secret@github.com/team/project/pull/23", "", "invalid pull request URL"},
		{"https://github.com/team/project/issues/23", "", "invalid pull request URL"},
		{"0", "", "positive number"},
		{"", "team/project", "when using --repo"},
	} {
		_, _, err := client.resolvePull(context.Background(), tc.selector, tc.override)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("resolve %q with %q: got %v, want error containing %q", tc.selector, tc.override, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "user:secret") {
			t.Errorf("error exposed URL credentials")
		}
	}
}

func TestResolvePullAllowsConfiguredEnterpriseHost(t *testing.T) {
	t.Setenv("GH_HOST", "ghe.example.com")
	client := withCalls(t)
	repo, number, err := client.resolvePull(context.Background(), "https://ghe.example.com/team/project/pull/23", "")
	if err != nil || repo.String() != "ghe.example.com/team/project" || number != 23 {
		t.Fatalf("resolved %v#%d: %v", repo, number, err)
	}
}

func TestWorkflowReadsEncodedFileAtRequestedCommit(t *testing.T) {
	repo := Repository{Owner: "team", Name: "project"}
	source := "on: pull_request\n"
	encoded := base64.StdEncoding.EncodeToString([]byte(source))
	client := withCalls(t, call{
		args:   apiArgs("github.com", "repos/team/project/contents/.github/workflows/ci%20checks.yaml?ref=merge-sha", false),
		stdout: fmt.Sprintf(`{"type":"file","encoding":"base64","content":%q}`, encoded[:8]+"\n"+encoded[8:]),
	})
	content, err := client.Workflow(context.Background(), repo, ".github/workflows/ci checks.yaml", "merge-sha")
	if err != nil || string(content) != source {
		t.Fatalf("workflow = %q, error = %v", content, err)
	}
}

func TestWorkflowClassifiesOnly404AsNotFound(t *testing.T) {
	repo := Repository{Owner: "team", Name: "project"}
	for _, tc := range []struct {
		stderr string
		miss   bool
	}{
		{"gh: Not Found (HTTP 404)\r\n", true},
		{"gh: Resource not accessible (HTTP 403)\n", false},
	} {
		client := withCalls(t, call{
			args:   apiArgs("github.com", "repos/team/project/contents/.github/workflows/ci.yml?ref=merge-sha", false),
			stderr: tc.stderr,
			err:    errors.New("exit status 1"),
		})
		_, err := client.Workflow(context.Background(), repo, "ci.yml", "merge-sha")
		if err == nil || errors.Is(err, ErrNotFound) != tc.miss {
			t.Errorf("workflow err = %v, want ErrNotFound = %t", err, tc.miss)
		}
	}
}

func TestWorkflowStateUsesFilenameAndVerifiesMetadataPath(t *testing.T) {
	repo := Repository{Owner: "team", Name: "project"}
	path := ".github/workflows/ci checks.yaml"
	request := apiArgs("github.com", "repos/team/project/actions/workflows/ci%20checks.yaml", false)
	client := withCalls(t,
		call{args: request, stdout: `{"path":".github/workflows/ci checks.yaml","state":"disabled_inactivity"}`},
		call{args: request, stdout: `{"path":".github/workflows/other.yaml","state":"disabled_manually"}`},
		call{args: request, stderr: "gh: Not Found (HTTP 404)", err: errors.New("exit status 1")},
	)
	state, err := client.WorkflowState(t.Context(), repo, path)
	if err != nil || state != "disabled_inactivity" {
		t.Fatalf("state = %q, error = %v", state, err)
	}
	if state, err := client.WorkflowState(t.Context(), repo, path); state != "" || err == nil {
		t.Fatalf("state from mismatched path = %q, error = %v", state, err)
	}
	if state, err := client.WorkflowState(t.Context(), repo, path); state != "" || !errors.Is(err, ErrNotFound) {
		t.Fatalf("state from missing workflow = %q, error = %v", state, err)
	}
}

func TestFilesPaginatesAndTracksCompleteness(t *testing.T) {
	pr := PullRequest{Repository: Repository{Owner: "team", Name: "project"}, Number: 23, ChangedFiles: 2}
	calls := call{
		args: apiArgs("github.com", "repos/team/project/pulls/23/files?per_page=100", true),
		stdout: `[{"filename":"app/new.go","previous_filename":"old/new.go"}]
			[{"filename":"app/second.go"}]`,
	}
	client := withCalls(t, calls, calls)
	got, err := client.Files(context.Background(), pr)
	want := FileList{Files: []File{{Path: "app/new.go", PreviousPath: "old/new.go"}, {Path: "app/second.go"}}, Complete: true}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %+v, error = %v, want %+v", got, err, want)
	}
	pr.ChangedFiles++
	got, err = client.Files(context.Background(), pr)
	if err != nil || got.Complete {
		t.Fatalf("incomplete files were marked complete: %+v (%v)", got, err)
	}
}

func TestRunsPaginatesByHeadSHA(t *testing.T) {
	pr := PullRequest{Repository: Repository{Owner: "team", Name: "project"}, HeadSHA: "head-sha"}
	client := withCalls(t, call{
		args: apiArgs("github.com", "repos/team/project/actions/runs?head_sha=head-sha&per_page=100", true),
		stdout: `{
			"workflow_runs":[{"id":48588722692,"path":".github/workflows/ci.yml@refs/pull/23/merge","event":"pull_request",
				"head_sha":"head-sha","head_branch":"feature","head_repository":{"full_name":"author/project"},
				"html_url":"https://github.com/team/project/actions/runs/48588722692",
				"status":"completed","conclusion":"success","pull_requests":[{"number":23}]}]}
			{"workflow_runs":[{"id":26,"event":"pull_request_target","head_sha":"head-sha","pull_requests":[]}]}`,
	})
	runs, err := client.Runs(context.Background(), pr)
	if err != nil || len(runs) != 2 {
		t.Fatalf("runs = %+v, error = %v", runs, err)
	}
	want := Run{
		ID: 48588722692, Path: ".github/workflows/ci.yml@refs/pull/23/merge", Event: "pull_request",
		HeadSHA: "head-sha", HeadBranch: "feature", HeadRepository: "author/project", URL: "https://github.com/team/project/actions/runs/48588722692",
		Status: "completed", Conclusion: "success", PullRequests: []RunPullRequest{{Number: 23}},
	}
	if !reflect.DeepEqual(runs[0], want) || runs[1].Event != "pull_request_target" {
		t.Fatalf("runs = %+v, want first run %+v", runs, want)
	}
}

func TestTargetRunsFindsLinkedPRHeadWhenTopLevelSHAIsDifferent(t *testing.T) {
	pr := PullRequest{
		Repository: Repository{Owner: "example", Name: "project"},
		Number:     140266, HeadRef: "topic/feature", HeadSHA: "pr-head",
	}
	client := withCalls(t, call{
		args: apiArgs("github.com", "repos/example/project/actions/runs?branch=topic%2Ffeature&event=pull_request_target&per_page=100", true),
		stdout: `{"workflow_runs":[
			{"id":48784145480,"event":"pull_request_target","created_at":"2026-12-11T12:37:46Z",
			 "head_sha":"base-commit","head_branch":"topic/feature",
			 "pull_requests":[
				{"number":140266,"head":{"sha":"pr-head"},"base":{"repo":{"url":"https://api.github.com/repos/example/project"}}},
				{"number":140266,"head":{"sha":"foreign-head"},"base":{"repo":{"id":51,"name":"project","owner":{"login":"foreign"}}}},
				{"number":140267,"head":null}
			 ]}
		]}`,
	})
	got, err := client.TargetRuns(context.Background(), pr)
	if err != nil || len(got) != 1 {
		t.Fatalf("target runs = %+v, error = %v", got, err)
	}
	want := Run{
		ID: 48784145480, Event: "pull_request_target",
		CreatedAt: time.Date(2026, 12, 11, 12, 37, 46, 0, time.UTC),
		HeadSHA:   "base-commit", HeadBranch: "topic/feature",
		PullRequests: []RunPullRequest{
			{Number: 140266, HeadSHA: "pr-head", BaseRepositoryURL: "https://api.github.com/repos/example/project"},
			{Number: 140266, HeadSHA: "foreign-head", BaseRepositoryID: 51, BaseRepository: "foreign/project"},
			{Number: 140267},
		},
	}
	if !reflect.DeepEqual(got[0], want) || !got[0].MatchesPullRequest(pr) {
		t.Fatalf("target run = %+v, want %+v", got[0], want)
	}
}

func TestJobsSelectsLatestAttemptAndPaginates(t *testing.T) {
	repo := Repository{Owner: "team", Name: "project"}
	client := withCalls(t, call{
		args:   apiArgs("github.com", "repos/team/project/actions/runs/48588722692/jobs?filter=latest&per_page=100", true),
		stdout: `{"jobs":[{"name":"test (windows)","status":"in_progress","conclusion":null,"html_url":"https://example.test/job/1"}]}{"jobs":[{"name":"lint","status":"completed","conclusion":"success"}]}`,
	})
	got, err := client.Jobs(context.Background(), repo, 48588722692)
	want := []Job{
		{Name: "test (windows)", Status: "in_progress", URL: "https://example.test/job/1"},
		{Name: "lint", Status: "completed", Conclusion: "success"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("jobs = %+v, error = %v, want %+v", got, err, want)
	}
}

func TestDefaultBranchAndForkCommitMessage(t *testing.T) {
	repo := Repository{Owner: "team", Name: "project"}
	client := withCalls(t,
		call{args: apiArgs("github.com", "repos/team/project/commits?per_page=1", false), stdout: `[{"sha":"default-sha"}]`},
		call{args: apiArgs("github.com", "repos/team/project/commits/head-sha", false), stderr: "gh: Not Found (HTTP 404)", err: errors.New("exit status 1")},
		call{args: apiArgs("github.com", "repos/author/project/commits/head-sha", false), stdout: `{"commit":{"message":"Describe changes\n\n[skip ci]"}}`},
	)
	sha, err := client.DefaultBranch(context.Background(), repo)
	if err != nil || sha != "default-sha" {
		t.Fatalf("default branch = %q, error = %v", sha, err)
	}
	msg, err := client.HeadCommitMessage(context.Background(), PullRequest{Repository: repo, HeadRepository: "author/project", HeadSHA: "head-sha"})
	if err != nil || msg != "Describe changes\n\n[skip ci]" {
		t.Fatalf("head message = %q, error = %v", msg, err)
	}
}

func TestCommandErrorsPreserveActionableFailure(t *testing.T) {
	client := withCalls(t, call{args: []string{"pr", "view"}, err: exec.ErrNotFound}, call{args: []string{"pr", "view"}, err: errors.New("killed")})
	if _, err := client.execute(context.Background(), "pr", "view"); err == nil || !strings.Contains(err.Error(), "add it to PATH") {
		t.Errorf("missing gh = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.execute(ctx, "pr", "view"); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled gh = %v", err)
	}
}

func TestRunGHUsesDispatchingExecutable(t *testing.T) {
	const mode = "WHY_PENDING_TEST_GH_DISPATCH"
	if os.Getenv(mode) == "1" {
		fmt.Println("dispatched through GH_PATH")
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(mode, "1")
	t.Setenv("GH_EXTENSION", "1")
	t.Setenv("GH_PATH", self)
	stdout, stderr, err := runGH(context.Background(), "-test.run=^TestRunGHUsesDispatchingExecutable$")
	if err != nil || !strings.Contains(string(stdout), "dispatched through GH_PATH") {
		t.Fatalf("run using GH_PATH: stdout %q, stderr %q, error %v", stdout, stderr, err)
	}
}
