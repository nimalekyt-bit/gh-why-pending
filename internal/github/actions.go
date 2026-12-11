package github

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

type Run struct {
	ID               int64
	Path             string
	URL              string
	Event            string
	Status           string
	Conclusion       string
	CreatedAt        time.Time
	HeadSHA          string
	HeadRepository   string
	HeadBranch       string
	PullRequests     []int
	PullRequestHeads map[int]string
}

type runResponse struct {
	ID             int64     `json:"id"`
	Path           string    `json:"path"`
	URL            string    `json:"html_url"`
	Event          string    `json:"event"`
	Status         string    `json:"status"`
	Conclusion     string    `json:"conclusion"`
	CreatedAt      time.Time `json:"created_at"`
	HeadSHA        string    `json:"head_sha"`
	HeadBranch     string    `json:"head_branch"`
	HeadRepository struct {
		FullName string `json:"full_name"`
	} `json:"head_repository"`
	PullRequests []struct {
		Number int `json:"number"`
		Head   struct {
			SHA string `json:"sha"`
		} `json:"head"`
	} `json:"pull_requests"`
}

// WorkflowState reads the current Actions metadata for the workflow in repo.
func (c *Client) WorkflowState(ctx context.Context, repo Repository, path string) (string, error) {
	name, err := workflowFileName(path)
	if err != nil {
		return "", err
	}
	var metadata struct {
		Path  string `json:"path"`
		State string `json:"state"`
	}
	endpoint := repo.endpoint("actions/workflows/" + url.PathEscape(name))
	if err := c.getJSON(ctx, repo, endpoint, &metadata); err != nil {
		return "", err
	}
	if metadata.Path != workflowDirectory+name || metadata.State == "" {
		return "", fmt.Errorf("GitHub did not return Actions state for %s", path)
	}
	return metadata.State, nil
}

// Runs fetches candidates for the PR's head commit, including events other than pull_request.
// A caller must still match a run to the PR and workflow before interpreting it.
func (c *Client) Runs(ctx context.Context, pr PullRequest) ([]Run, error) {
	if pr.HeadSHA == "" {
		return nil, fmt.Errorf("the pull request head SHA is required to find its workflow runs")
	}
	return c.runs(ctx, pr.Repository, url.Values{"head_sha": {pr.HeadSHA}})
}

// TargetRuns finds pull_request_target candidates by branch. Their top-level head_sha can be
// a base repository commit, so the embedded PR head SHA, when present, identifies the revision.
func (c *Client) TargetRuns(ctx context.Context, pr PullRequest) ([]Run, error) {
	if pr.HeadRef == "" {
		return nil, fmt.Errorf("the pull request head branch is required to find target workflow runs")
	}
	return c.runs(ctx, pr.Repository, url.Values{"branch": {pr.HeadRef}, "event": {"pull_request_target"}})
}

func (c *Client) GroupRuns(ctx context.Context, repo Repository, sha string) ([]Run, error) {
	if sha == "" {
		return nil, fmt.Errorf("a merge group SHA is required to find its workflow runs")
	}
	return c.runs(ctx, repo, url.Values{"head_sha": {sha}, "event": {"merge_group"}})
}

func (c *Client) runs(ctx context.Context, repo Repository, query url.Values) ([]Run, error) {
	query.Set("per_page", "100")
	endpoint := repo.endpoint("actions/runs?" + query.Encode())
	type page struct {
		Runs []runResponse `json:"workflow_runs"`
	}
	pages, err := getPages[page](ctx, c, repo, endpoint)
	if err != nil {
		return nil, err
	}
	var runs []Run
	for _, page := range pages {
		for _, item := range page.Runs {
			runs = append(runs, item.run())
		}
	}
	return runs, nil
}

func (c *Client) Run(ctx context.Context, repo Repository, runID int64) (Run, error) {
	if runID <= 0 {
		return Run{}, fmt.Errorf("a valid GitHub Actions run ID is required")
	}
	var item runResponse
	endpoint := repo.endpoint("actions/runs/" + strconv.FormatInt(runID, 10))
	if err := c.getJSON(ctx, repo, endpoint, &item); err != nil {
		return Run{}, err
	}
	if item.ID != runID {
		return Run{}, fmt.Errorf("GitHub returned a different Actions run")
	}
	return item.run(), nil
}

type PendingDeployment struct {
	Environment        string     `json:"environment"`
	HasReviewers       bool       `json:"has_reviewers,omitempty"`
	CanApprove         *bool      `json:"current_user_can_approve,omitempty"`
	WaitTimerMinutes   int        `json:"wait_timer_minutes,omitempty"`
	WaitTimerStartedAt *time.Time `json:"wait_timer_started_at,omitempty"`
}

// PendingDeployments reads the environments currently awaiting protection rules.
func (c *Client) PendingDeployments(ctx context.Context, repo Repository, runID int64) ([]PendingDeployment, error) {
	if runID <= 0 {
		return nil, fmt.Errorf("a valid GitHub Actions run ID is required to read pending deployments")
	}
	var pending []struct {
		Environment struct {
			Name string
		}
		CanApprove         *bool `json:"current_user_can_approve"`
		Reviewers          []struct{ Type string }
		WaitTimer          int        `json:"wait_timer"`
		WaitTimerStartedAt *time.Time `json:"wait_timer_started_at"`
	}
	endpoint := repo.endpoint("actions/runs/" + strconv.FormatInt(runID, 10) + "/pending_deployments")
	if err := c.getJSON(ctx, repo, endpoint, &pending); err != nil {
		return nil, err
	}
	var result []PendingDeployment
	for _, item := range pending {
		if item.Environment.Name == "" {
			continue
		}
		result = append(result, PendingDeployment{
			Environment: item.Environment.Name, HasReviewers: len(item.Reviewers) > 0,
			CanApprove: item.CanApprove, WaitTimerMinutes: item.WaitTimer, WaitTimerStartedAt: item.WaitTimerStartedAt,
		})
	}
	return result, nil
}

func (item runResponse) run() Run {
	run := Run{
		ID: item.ID, Path: item.Path, URL: item.URL, Event: item.Event,
		Status: item.Status, Conclusion: item.Conclusion, CreatedAt: item.CreatedAt, HeadSHA: item.HeadSHA,
		HeadRepository: item.HeadRepository.FullName, HeadBranch: item.HeadBranch,
	}
	for _, pull := range item.PullRequests {
		run.PullRequests = append(run.PullRequests, pull.Number)
		if pull.Head.SHA != "" {
			if run.PullRequestHeads == nil {
				run.PullRequestHeads = make(map[int]string)
			}
			run.PullRequestHeads[pull.Number] = pull.Head.SHA
		}
	}
	return run
}

type Job struct {
	ID         int64  `json:"id"`
	RunID      int64  `json:"run_id"`
	Attempt    int    `json:"run_attempt"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	URL        string `json:"html_url"`
	Steps      []Step `json:"steps"`
}

type Step struct {
	Name       string `json:"name"`
	Number     int    `json:"number"`
	Conclusion string `json:"conclusion"`
}

func (c *Client) Job(ctx context.Context, ref JobRef) (Job, error) {
	if ref.JobID <= 0 || ref.RunID <= 0 {
		return Job{}, fmt.Errorf("a valid GitHub Actions job reference is required")
	}
	var job Job
	endpoint := ref.Repository.endpoint("actions/jobs/" + strconv.FormatInt(ref.JobID, 10))
	if err := c.getJSON(ctx, ref.Repository, endpoint, &job); err != nil {
		return Job{}, err
	}
	if job.ID != ref.JobID || job.RunID != ref.RunID {
		return Job{}, fmt.Errorf("GitHub returned a different Actions job or run")
	}
	return job, nil
}

func (c *Client) Jobs(ctx context.Context, repo Repository, runID int64) ([]Job, error) {
	if runID <= 0 {
		return nil, fmt.Errorf("a valid GitHub Actions run ID is required to list jobs")
	}
	endpoint := repo.endpoint("actions/runs/" + strconv.FormatInt(runID, 10) + "/jobs?filter=latest&per_page=100")
	type page struct {
		Jobs []Job `json:"jobs"`
	}
	pages, err := getPages[page](ctx, c, repo, endpoint)
	if err != nil {
		return nil, err
	}
	var jobs []Job
	for _, page := range pages {
		jobs = append(jobs, page.Jobs...)
	}
	return jobs, nil
}
