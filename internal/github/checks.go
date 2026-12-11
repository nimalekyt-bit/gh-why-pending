package github

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var ErrPullRequestChanged = errors.New("the pull request changed during the check lookup")

type Check struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	State    string `json:"state"`
	URL      string `json:"url,omitempty"`
	Workflow string `json:"workflow,omitempty"`
	App      string `json:"app,omitempty"`
	AppID    int64  `json:"app_id,omitempty"`
	Required bool   `json:"required"`
}

type JobRef struct {
	Repository Repository
	RunID      int64
	JobID      int64
}

// An Actions job link identifies the exact job attempt. Check URLs from
// external CI apps are left as links.
func (check Check) ActionsJob(pr PullRequest) (JobRef, bool) {
	if check.Kind != "check_run" || check.App != "github-actions" {
		return JobRef{}, false
	}
	link, err := url.Parse(check.URL)
	if err != nil || link.Scheme != "https" || link.User != nil || !strings.EqualFold(link.Host, pr.Repository.hostname()) {
		return JobRef{}, false
	}
	parts := strings.Split(strings.Trim(link.Path, "/"), "/")
	if len(parts) != 7 || parts[2] != "actions" || parts[3] != "runs" || parts[5] != "job" {
		return JobRef{}, false
	}
	repo, err := parseRepository(parts[0]+"/"+parts[1], pr.Repository.hostname())
	if err != nil {
		return JobRef{}, false
	}
	if !strings.EqualFold(repo.String(), pr.Repository.String()) && !strings.EqualFold(repo.Owner+"/"+repo.Name, pr.HeadRepository) {
		return JobRef{}, false
	}
	runID, runErr := strconv.ParseInt(parts[4], 10, 64)
	jobID, jobErr := strconv.ParseInt(parts[6], 10, 64)
	if runErr != nil || jobErr != nil || runID <= 0 || jobID <= 0 {
		return JobRef{}, false
	}
	return JobRef{Repository: repo, RunID: runID, JobID: jobID}, true
}

type CheckSnapshot struct {
	ReviewPolicy      ReviewPolicy
	RetryAfter        time.Duration
	MergeQueueEnabled bool
	Checks            []Check
	MergeSHA          string
	MergeState        string
	ReviewDecision    string
	Draft             bool
	Merged            bool
	Commit            string
	Complete          bool
	Warnings          []string
	Queue             *QueueStatus
}

type QueueStatus struct {
	State    string `json:"state"`
	Position int    `json:"position,omitempty"`
	HeadSHA  string `json:"head_sha,omitempty"`
}

// Keep one paginated connection in each query. The test merge may report
// checks that are absent on the head commit.
const checkQueryTemplate = `
query($owner: String!, $repo: String!, $number: Int!, $merge: Boolean!, $endCursor: String) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $number) {
      headRefOid baseRefName baseRefOid state isDraft mergeStateStatus reviewDecision
      %s
      potentialMergeCommit { oid ...Evidence @include(if: $merge) }
      commits(last: 1) @skip(if: $merge) {
        nodes { commit { oid ...Evidence } }
      }
    }
  }
}
`

const queueMetadata = `isInMergeQueue isMergeQueueEnabled mergeQueueEntry { state position headCommit { oid } }` + classicReviewFields

const queueCheckQuery = `
query($owner: String!, $repo: String!, $number: Int!, $endCursor: String) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $number) {
      headRefOid baseRefName baseRefOid state isDraft mergeStateStatus reviewDecision isInMergeQueue isMergeQueueEnabled
` + classicReviewFields + `
      mergeQueueEntry { state position headCommit { oid ...Evidence } }
    }
  }
}
` + checkEvidence

const checkEvidence = `
fragment Evidence on Commit {
  statusCheckRollup {
    contexts(first: 100, after: $endCursor) {
      nodes {
        __typename
        ... on CheckRun {
          name status conclusion detailsUrl isRequired(pullRequestNumber: $number)
          checkSuite { app { databaseId slug } workflowRun { workflow { name } } }
        }
        ... on StatusContext {
          context state targetUrl isRequired(pullRequestNumber: $number)
        }
      }
      pageInfo { hasNextPage endCursor }
    }
  }
}`

func checkQuery(repo Repository) string {
	queueFields := ""
	if repo.hostname() == defaultHost {
		queueFields = queueMetadata
	}
	return fmt.Sprintf(checkQueryTemplate, queueFields) + checkEvidence
}

type checkNode struct {
	Type       string `json:"__typename"`
	Name       string
	Status     string
	Conclusion string
	DetailsURL string
	IsRequired bool
	CheckSuite struct {
		App struct {
			DatabaseID int64
			Slug       string
		}
		WorkflowRun struct {
			Workflow struct{ Name string }
		}
	}
	Context   string
	State     string
	TargetURL string
}

type checkCommit struct {
	OID               string
	StatusCheckRollup struct {
		Contexts struct{ Nodes []checkNode }
	}
}

type checkPull struct {
	BaseRef              struct{ BranchProtectionRule *classicReviewRule }
	IsMergeQueueEnabled  bool
	HeadRefOID           string
	BaseRefName          string
	BaseRefOID           string
	State                string
	IsDraft              bool
	MergeStateStatus     string
	ReviewDecision       string
	PotentialMergeCommit checkCommit
	Commits              struct {
		Nodes []struct{ Commit checkCommit }
	}
	IsInMergeQueue  bool
	MergeQueueEntry *struct {
		State      string
		Position   int
		HeadCommit checkCommit
	}
}

func (current checkPull) matches(pr PullRequest) bool {
	state := strings.ToLower(current.State)
	if state == "merged" {
		state = "closed" // REST uses closed for merged pull requests.
	}
	return current.HeadRefOID == pr.HeadSHA && current.BaseRefOID == pr.BaseSHA &&
		current.BaseRefName == pr.BaseRef && state == pr.State
}

func (current checkPull) queue() *QueueStatus {
	if current.MergeQueueEntry != nil {
		entry := current.MergeQueueEntry
		return &QueueStatus{State: strings.ToLower(entry.State), Position: entry.Position, HeadSHA: entry.HeadCommit.OID}
	}
	if current.IsInMergeQueue {
		return &QueueStatus{State: "queued"}
	}
	return nil
}

func (queue *QueueStatus) sameGroup(other *QueueStatus) bool {
	if queue == nil || other == nil {
		return queue == other
	}
	return queue.HeadSHA == other.HeadSHA
}

type checkPage struct {
	Data struct {
		Repository struct {
			PullRequest checkPull
		}
	}
}

func graphqlArgs(repo Repository, query string) []string {
	return []string{"api", "graphql", "--hostname", repo.hostname(),
		"-f", "query=" + query, "-f", "owner=" + repo.Owner, "-f", "repo=" + repo.Name}
}

func (c *Client) Checks(ctx context.Context, pr PullRequest) (CheckSnapshot, error) {
	head, err := c.readChecks(ctx, pr, "")
	if err != nil {
		return CheckSnapshot{}, fmt.Errorf("read PR checks: %w", err)
	}
	if pr.State != "open" {
		head.MergeSHA = ""
		return head, nil
	}
	if head.Queue != nil {
		if head.Queue.HeadSHA == "" {
			head.Complete = false
			head.Warnings = append(head.Warnings, "GitHub has not supplied the merge queue commit. Showing the PR head checks.")
			return head, nil
		}
		queue, err := c.readQueueChecks(ctx, pr, head.Queue)
		if errors.Is(err, ErrPullRequestChanged) {
			return CheckSnapshot{}, err
		}
		if err != nil {
			head.Complete = false
			head.RetryAfter, _ = RetryDelay(err)
			head.Warnings = append(head.Warnings, fmt.Sprintf("Could not read merge queue checks. Showing the PR head checks. %v", err))
			return head, nil
		}
		queue.MergeSHA = head.MergeSHA
		return queue, nil
	}
	if head.MergeSHA == "" {
		if pr.Mergeable == nil || *pr.Mergeable {
			head.Complete = false
			head.Warnings = append(head.Warnings, "The test merge commit is unavailable. GitHub may still be computing mergeability.")
		}
		return head, nil
	}
	merge, err := c.readChecks(ctx, pr, head.MergeSHA)
	if errors.Is(err, ErrPullRequestChanged) {
		return CheckSnapshot{}, err
	}
	if err != nil {
		head.Complete = false
		head.RetryAfter, _ = RetryDelay(err)
		head.Warnings = append(head.Warnings, fmt.Sprintf("Could not read checks on the test merge commit: %v", err))
		return head, nil
	}
	if !head.Queue.sameGroup(merge.Queue) {
		return CheckSnapshot{}, ErrPullRequestChanged
	}
	// GitHub uses the test merge commit's checks when it has any status.
	// An unreadable entry still indicates that the merge reported a status.
	if len(merge.Checks) > 0 || !merge.Complete {
		return merge, nil
	}
	head.MergeState, head.ReviewDecision, head.Draft = merge.MergeState, merge.ReviewDecision, merge.Draft
	head.MergeQueueEnabled = merge.MergeQueueEnabled
	head.ReviewPolicy = merge.ReviewPolicy
	return head, nil
}

func (c *Client) readChecks(ctx context.Context, pr PullRequest, mergeSHA string) (CheckSnapshot, error) {
	args := append(graphqlArgs(pr.Repository, checkQuery(pr.Repository)), "--paginate",
		"-F", "number="+strconv.Itoa(pr.Number), "-F", "merge="+strconv.FormatBool(mergeSHA != ""))
	output, err := c.execute(ctx, args...)
	if err != nil {
		return CheckSnapshot{}, err
	}
	pages, err := decodePages[checkPage](output, "pull request checks")
	if err != nil {
		return CheckSnapshot{}, err
	}
	first := pages[0].Data.Repository.PullRequest
	snapshot := CheckSnapshot{
		MergeSHA: first.PotentialMergeCommit.OID,
		Commit:   "head", Complete: true, Queue: first.queue(),
	}
	if mergeSHA != "" {
		snapshot.Commit = "merge"
	}
	for _, page := range pages {
		current := page.Data.Repository.PullRequest
		queue := current.queue()
		if !current.matches(pr) || !snapshot.Queue.sameGroup(queue) ||
			current.PotentialMergeCommit.OID != snapshot.MergeSHA {
			return CheckSnapshot{}, ErrPullRequestChanged
		}
		snapshot.Queue = queue
		snapshot.updateMergeMetadata(current)
		commit := current.PotentialMergeCommit
		if mergeSHA == "" {
			if len(current.Commits.Nodes) != 1 || current.Commits.Nodes[0].Commit.OID != pr.HeadSHA {
				return CheckSnapshot{}, fmt.Errorf("GitHub did not return the head commit's check rollup")
			}
			commit = current.Commits.Nodes[0].Commit
		} else if commit.OID != mergeSHA {
			return CheckSnapshot{}, ErrPullRequestChanged
		}
		snapshot.appendChecks(commit)
	}
	return snapshot, nil
}

func (c *Client) readQueueChecks(ctx context.Context, pr PullRequest, expected *QueueStatus) (CheckSnapshot, error) {
	args := append(graphqlArgs(pr.Repository, queueCheckQuery), "--paginate", "-F", "number="+strconv.Itoa(pr.Number))
	output, err := c.execute(ctx, args...)
	if err != nil {
		return CheckSnapshot{}, err
	}
	pages, err := decodePages[checkPage](output, "merge queue checks")
	if err != nil {
		return CheckSnapshot{}, err
	}
	snapshot := CheckSnapshot{Commit: "merge_group", Complete: true}
	for _, page := range pages {
		current := page.Data.Repository.PullRequest
		queue := current.queue()
		if !current.matches(pr) || !expected.sameGroup(queue) || current.MergeQueueEntry == nil {
			return CheckSnapshot{}, ErrPullRequestChanged
		}
		snapshot.Queue = queue
		snapshot.updateMergeMetadata(current)
		snapshot.appendChecks(current.MergeQueueEntry.HeadCommit)
	}
	return snapshot, nil
}

func (snapshot *CheckSnapshot) updateMergeMetadata(current checkPull) {
	snapshot.MergeState = strings.ToLower(current.MergeStateStatus)
	snapshot.ReviewDecision = strings.ToLower(current.ReviewDecision)
	snapshot.Draft = current.IsDraft
	snapshot.Merged = current.State == "MERGED"
	snapshot.MergeQueueEnabled = current.IsMergeQueueEnabled
	snapshot.ReviewPolicy = current.BaseRef.BranchProtectionRule.reviewPolicy()
}

func (snapshot *CheckSnapshot) appendChecks(commit checkCommit) {
	for _, node := range commit.StatusCheckRollup.Contexts.Nodes {
		check := node.check()
		if check.Name != "" {
			snapshot.Checks = append(snapshot.Checks, check)
		} else if snapshot.Complete {
			snapshot.Complete = false
			snapshot.Warnings = append(snapshot.Warnings, "GitHub returned check entries without a readable name.")
		}
	}
}

func (node checkNode) check() Check {
	check := Check{Required: node.IsRequired}
	switch node.Type {
	case "CheckRun":
		check.Kind, check.Name, check.URL = "check_run", node.Name, node.DetailsURL
		check.State = strings.ToLower(node.Status)
		if check.State == "completed" {
			check.State = strings.ToLower(node.Conclusion)
		}
		check.App, check.AppID = node.CheckSuite.App.Slug, node.CheckSuite.App.DatabaseID
		check.Workflow = node.CheckSuite.WorkflowRun.Workflow.Name
	case "StatusContext":
		check.Kind, check.Name, check.URL = "commit_status", node.Context, node.TargetURL
		check.State = strings.ToLower(node.State)
	}
	return check
}
