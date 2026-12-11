package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

type testSource struct {
	reviewThreads        []github.ReviewThread
	reviewThreadReads    int
	groupRuns            []github.Run
	groupSHA             string
	pr                   github.PullRequest
	nextPR               *github.PullRequest
	prErr                error
	prReads              int
	workflows            map[string]string
	catalog              map[string][]github.WorkflowFile
	catalogReads         int
	snapshot             github.CheckSnapshot
	checkErrors          []error
	required             github.Requirements
	reviews              *github.ReviewDetails
	reviewErr            error
	reviewReads          int
	files                github.FileList
	fileReads            int
	runs                 []github.Run
	runRecords           map[int64]github.Run
	runsErr              error
	pendingDeployments   map[int64][]github.PendingDeployment
	pendingDeploymentErr error
	deploymentReads      []int64
	targetRuns           []github.Run
	targetErr            error
	jobs                 []github.Job
	jobRecords           map[github.JobRef]github.Job
	checkHistory         []github.HistoricalCheck
	jobRun               int64
	message              string
	commitReads          int

	workflowStates     map[string]string
	workflowStateErr   error
	workflowStateReads []string
}

func sampleSource() *testSource {
	mergeable := true
	return &testSource{
		pr: github.PullRequest{
			Repository: github.Repository{Host: "github.com", Owner: "octo", Name: "project"},
			Number:     23, URL: "https://github.com/octo/project/pull/23", State: "open",
			BaseRef: "main", BaseSHA: "base", HeadRef: "feature", HeadSHA: "head",
			HeadRepository: "octo/project", MergeSHA: "merge", Mergeable: &mergeable, ChangedFiles: 1,
		},
		workflows: map[string]string{
			"merge":   "name: CI\non:\n  pull_request:\n    paths:\n      - 'packages/api/**'\n",
			"default": "name: CI\non: pull_request\n",
		},
		files: github.FileList{Files: []github.File{{Path: "docs/install.md"}}, Complete: true},
	}
}

func (s *testSource) PullRequest(context.Context, string, string) (github.PullRequest, error) {
	s.prReads++
	if s.prReads > 1 && s.nextPR != nil {
		return *s.nextPR, s.prErr
	}
	return s.pr, s.prErr
}

func (s *testSource) Workflow(_ context.Context, _ github.Repository, _, sha string) ([]byte, error) {
	data, ok := s.workflows[sha]
	if !ok {
		return nil, github.ErrNotFound
	}
	return []byte(data), nil
}

func (s *testSource) WorkflowState(_ context.Context, _ github.Repository, path string) (string, error) {
	s.workflowStateReads = append(s.workflowStateReads, path)
	if state, ok := s.workflowStates[path]; ok {
		return state, nil
	}
	if s.workflowStateErr != nil {
		return "", s.workflowStateErr
	}
	return "active", nil
}

func (s *testSource) Files(context.Context, github.PullRequest) (github.FileList, error) {
	s.fileReads++
	return s.files, nil
}

func (s *testSource) Runs(context.Context, github.PullRequest) ([]github.Run, error) {
	return s.runs, s.runsErr
}

func (s *testSource) Run(_ context.Context, _ github.Repository, id int64) (github.Run, error) {
	run, ok := s.runRecords[id]
	if !ok {
		return github.Run{}, errors.New("run unavailable")
	}
	return run, nil
}

func (s *testSource) PendingDeployments(_ context.Context, _ github.Repository, id int64) ([]github.PendingDeployment, error) {
	s.deploymentReads = append(s.deploymentReads, id)
	return s.pendingDeployments[id], s.pendingDeploymentErr
}

func (s *testSource) TargetRuns(context.Context, github.PullRequest) ([]github.Run, error) {
	return s.targetRuns, s.targetErr
}

func (s *testSource) GroupRuns(_ context.Context, _ github.Repository, sha string) ([]github.Run, error) {
	s.groupSHA = sha
	return s.groupRuns, nil
}

func (s *testSource) DefaultBranch(context.Context, github.Repository) (string, error) {
	return "default", nil
}

func (s *testSource) Jobs(_ context.Context, _ github.Repository, id int64) ([]github.Job, error) {
	s.jobRun = id
	return s.jobs, nil
}

func (s *testSource) Job(_ context.Context, ref github.JobRef) (github.Job, error) {
	job, ok := s.jobRecords[ref]
	if !ok {
		return github.Job{}, errors.New("job details unavailable")
	}
	return job, nil
}

func (s *testSource) HeadCommitMessage(context.Context, github.PullRequest) (string, error) {
	s.commitReads++
	return s.message, nil
}

func (s *testSource) Checks(context.Context, github.PullRequest) (github.CheckSnapshot, error) {
	if len(s.checkErrors) > 0 {
		err := s.checkErrors[0]
		s.checkErrors = s.checkErrors[1:]
		return s.snapshot, err
	}
	return s.snapshot, nil
}

func (s *testSource) Requirements(context.Context, github.PullRequest) github.Requirements {
	return s.required
}

func (s *testSource) UnresolvedReviewThreads(context.Context, github.PullRequest) ([]github.ReviewThread, error) {
	s.reviewThreadReads++
	return s.reviewThreads, nil
}

func (s *testSource) Reviews(context.Context, github.PullRequest, string) (github.ReviewDetails, error) {
	s.reviewReads++
	if s.reviews == nil {
		return github.ReviewDetails{Complete: true}, s.reviewErr
	}
	return *s.reviews, s.reviewErr
}

func (s *testSource) CheckHistory(context.Context, github.PullRequest) ([]github.HistoricalCheck, error) {
	return s.checkHistory, nil
}

func (s *testSource) Workflows(_ context.Context, _ github.Repository, sha string) ([]github.WorkflowFile, error) {
	s.catalogReads++
	return s.catalog[sha], nil
}

func runTestCLI(t *testing.T, source *testSource, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := runCLI(t.Context(), source, args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func jsonReport(t *testing.T, source *testSource, args ...string) report {
	t.Helper()
	code, out, stderr := runTestCLI(t, source, append(args, "--json")...)
	var report report
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stdout=%q, stderr=%q", code, out, stderr)
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("parse report: %v\n%s", err, out)
	}
	return report
}

func TestCLIDiagnosesPathFilter(t *testing.T) {
	source := sampleSource()
	got := jsonReport(t, source, "23", "--workflow", "ci.yml")
	if got.Outcome != "trigger_would_skip" || len(got.Triggers) != 2 || got.RunLookup != "complete" {
		t.Fatalf("unexpected report: %+v", got)
	}
	decision := got.Triggers[0]
	if decision.Reason != "path_filtered" || decision.Line == 0 || decision.WorkflowSHA != "merge" || decision.Next == "" {
		t.Fatalf("unexpected path decision: %+v", decision)
	}
	if len(got.ObservedRuns) != 0 || got.Triggers[1].Status != "not_configured" ||
		got.Triggers[1].WorkflowSHA != "default" || source.fileReads != 1 || source.commitReads != 0 {
		t.Fatalf("unexpected run, trigger, or input reads: %+v, %+v", got, source)
	}
}

func TestCLIReportsObservedRunAndJobName(t *testing.T) {
	source := sampleSource()
	source.runs = []github.Run{
		{ID: 21, Path: workflowDirectory + "ci.yml", Event: pullRequest, HeadSHA: "head", PullRequests: []github.RunPullRequest{{Number: 24}}},
		{ID: 22, Path: workflowDirectory + "ci.yml", Event: "push", HeadSHA: "head", PullRequests: []github.RunPullRequest{{Number: 23}}},
		{ID: 23, Path: workflowDirectory + "ci.yml@refs/pull/23/merge", Event: pullRequest, HeadSHA: "head",
			HeadRepository: "octo/project", Status: "completed", Conclusion: "success", PullRequests: []github.RunPullRequest{{Number: 23}}},
	}
	source.jobs = []github.Job{{Name: "build", Status: "completed", Conclusion: "success"}}
	got := jsonReport(t, source, "23", "-w", "ci.yml", "--check", "old build")
	if got.Outcome != "run_observed" || len(got.ObservedRuns) != 1 || got.ObservedRuns[0].ID != 23 {
		t.Fatalf("unexpected runs: %+v", got)
	}
	if source.jobRun != 23 || got.Check == nil || got.Check.State != "not_reported" ||
		len(got.Check.JobNames) != 1 || got.Check.JobNames[0] != "build" {
		t.Fatalf("unexpected check: %+v", got.Check)
	}
	if got.Triggers[0].Status != "skipped" {
		t.Fatalf("the observed run must preserve the trigger comparison: %+v", got.Triggers)
	}
}

func TestCLIKeepsForkCandidateUnconfirmed(t *testing.T) {
	source := sampleSource()
	source.pr.HeadRepository = "fork-owner/project"
	source.runs = []github.Run{{
		ID: 25, Path: workflowDirectory + "ci.yml", Event: pullRequest, HeadSHA: "head",
		HeadBranch: "feature", HeadRepository: "fork-owner/project", Status: "action_required",
	}}
	got := jsonReport(t, source, "-w", "ci.yml", "--check", "build")
	if got.Outcome != "same_head_run" || got.ObservedRuns[0].Association != "same_head" ||
		got.Check == nil || got.Check.State != "unavailable" || source.jobRun != 0 {
		t.Fatalf("fork candidate treated as confirmed: %+v", got)
	}
}

func TestCLILinksTargetRunByPRHeadMetadata(t *testing.T) {
	source := sampleSource()
	path := workflowDirectory + "ci.yml"
	source.runs = []github.Run{
		{ID: 60, Path: path, Event: pullRequest, HeadSHA: "head", PullRequests: []github.RunPullRequest{{Number: 23}}, CreatedAt: time.Unix(20, 0)},
	}
	current := github.Run{ID: 50, Path: path, Event: pullRequestTarget, HeadSHA: "execution-sha",
		CreatedAt: time.Unix(21, 0),
		PullRequests: []github.RunPullRequest{
			{Number: 23, HeadSHA: "head", BaseRepositoryURL: "https://api.github.com/repos/octo/project"},
			{Number: 23, HeadSHA: "another-sha", BaseRepository: "another/project"},
		},
	}
	old := github.Run{ID: 61, Path: path, Event: pullRequestTarget, HeadSHA: "execution-sha",
		PullRequests: []github.RunPullRequest{{Number: 23, HeadSHA: "old-head"}}, CreatedAt: time.Unix(24, 0)}
	source.targetRuns = []github.Run{old, current, current}
	got := jsonReport(t, source, "-w", "ci.yml", "--check", "build")
	if got.Outcome != "run_observed" || len(got.ObservedRuns) != 2 || got.ObservedRuns[0].ID != 50 || source.jobRun != 50 {
		t.Fatalf("incorrect target attribution, ordering, or deduplication: %+v", got)
	}
}

func TestCLIKeepsRunEvidenceAfterPartialLookup(t *testing.T) {
	source := sampleSource()
	source.targetErr = errors.New("target lookup failed")
	source.runs = []github.Run{
		{ID: 60, Path: workflowDirectory + "ci.yml", Event: pullRequest, HeadSHA: "head", PullRequests: []github.RunPullRequest{{Number: 23}}},
	}
	got := jsonReport(t, source, "-w", "ci.yml")
	if got.Outcome != "run_observed" || got.RunLookup != "partial" || len(got.Warnings) != 1 {
		t.Fatalf("partial lookup lost evidence: %+v", got)
	}
}

func TestCLIModelsGitHubDotComOnly(t *testing.T) {
	source := sampleSource()
	source.pr.Repository.Host = "github.example.com"
	got := jsonReport(t, source, "-w", "ci.yml")
	if got.Outcome != "inconclusive" || source.fileReads != 0 || got.Triggers[0].Reason != "unsupported_host" {
		t.Fatalf("unexpected result for an enterprise host: %+v", got)
	}
}

func TestCLIReportsPRChangeDuringRead(t *testing.T) {
	source := sampleSource()
	updated := source.pr
	updated.HeadSHA = "new-head"
	source.nextPR = &updated
	got := jsonReport(t, source, "--workflow", "ci.yml", "--event", "pull_request")
	if got.Outcome != "inconclusive" || got.Triggers[0].Reason != "path_data_incomplete" ||
		len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "same commits") {
		t.Fatalf("stale files produced a diagnosis: %+v", got)
	}
}

func TestCLIReportsConflictAndUnavailableRuns(t *testing.T) {
	source := sampleSource()
	mergeable := false
	source.pr.Mergeable = &mergeable
	source.runsErr = errors.New("access denied")
	got := jsonReport(t, source, "-w", "ci.yml", "--event", "pull_request")
	if got.Outcome != "trigger_would_skip" || got.RunLookup != "unavailable" || source.fileReads != 0 ||
		got.Triggers[0].Reason != "merge_conflict" || len(got.Warnings) != 1 {
		t.Fatalf("unexpected partial report: %+v", got)
	}
}

func TestCLIShowsSkipInstructionForPullRequestOnly(t *testing.T) {
	source := sampleSource()
	source.workflows["merge"] = "on: pull_request\n"
	source.workflows["default"] = "on: pull_request_target\n"
	source.message = "Documentation [no ci]\n"
	got := jsonReport(t, source, "--workflow", "ci.yml")
	if got.Triggers[0].Reason != "commit_skip_instruction" || got.Triggers[1].Status != "matches" ||
		got.Outcome != "trigger_matches" || source.commitReads != 1 {
		t.Fatalf("unexpected skip modeling: %+v", got)
	}
}

func TestSkipInstructionTrailer(t *testing.T) {
	tests := []struct{ text, marker string }{
		{"Update docs\r\n\r\n\r\nSigned-off-by: name\r\nskip-checks:true\r\n", "skip-checks: true"},
		{"Update docs\n\nskip-checks: true\n", ""},
		{"Update docs\n\n\nskip-checks: true\nOther: value\n", ""},
		{"Update docs [skip actions]", "[skip actions]"},
	}
	for _, tt := range tests {
		if got := skipInstruction(tt.text); got != tt.marker {
			t.Errorf("skipInstruction(%q) = %q, want %q", tt.text, got, tt.marker)
		}
	}
}

func TestCLIExitCodesAndHumanReport(t *testing.T) {
	source := sampleSource()
	code, out, stderr := runTestCLI(t, source, "--help")
	if code != 0 || !strings.Contains(out, "--workflow") || stderr != "" || source.prReads != 0 {
		t.Fatalf("help output: %d %q %q", code, out, stderr)
	}
	code, _, stderr = runTestCLI(t, source, "23", "--workflow", "../ci.yml")
	if code != 2 || !strings.Contains(stderr, "must name a .yml") || source.prReads != 0 {
		t.Fatalf("usage output: %d %q", code, stderr)
	}
	code, out, stderr = runTestCLI(t, source, "23", "-w", "ci.yml")
	if code != 0 || !strings.Contains(out, ".github/workflows/ci.yml:") || !strings.Contains(out, "would skip") || stderr != "" {
		t.Fatalf("human report: %d %q %q", code, out, stderr)
	}
	source.prErr = errors.New("could not read pull request")
	code, out, stderr = runTestCLI(t, source, "-w", "ci.yml", "--json")
	if code != 1 || out != "" || !strings.Contains(stderr, "could not read pull request") {
		t.Fatalf("failure output: %d %q %q", code, out, stderr)
	}
}
