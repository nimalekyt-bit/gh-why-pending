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
			runs = append(runs, run)
		}
	}
	return runs, nil
}

type Job struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	URL        string `json:"html_url"`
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
