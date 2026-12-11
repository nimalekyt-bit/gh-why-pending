package github

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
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

type CheckSnapshot struct {
	Checks     []Check
	MergeSHA   string
	MergeState string
	Commit     string
	Complete   bool
	Warnings   []string
}

// Keep one paginated connection in each query. The test merge may report
// checks that are absent on the head commit.
const checkQuery = `
query($owner: String!, $repo: String!, $number: Int!, $merge: Boolean!, $endCursor: String) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $number) {
      headRefOid baseRefName baseRefOid state mergeStateStatus
      potentialMergeCommit { oid ...Evidence @include(if: $merge) }
      commits(last: 1) @skip(if: $merge) {
        nodes { commit { oid ...Evidence } }
      }
    }
  }
}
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

type checkPage struct {
	Data struct {
		Repository struct {
			PullRequest struct {
				HeadRefOID           string
				BaseRefName          string
				BaseRefOID           string
				State                string
				MergeStateStatus     string
				PotentialMergeCommit checkCommit
				Commits              struct {
					Nodes []struct{ Commit checkCommit }
				}
			}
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
		head.Warnings = append(head.Warnings, fmt.Sprintf("Could not read checks on the test merge commit: %v", err))
		return head, nil
	}
	// GitHub uses the test merge commit's checks when it has any status.
	// An unreadable entry still indicates that the merge reported a status.
	if len(merge.Checks) > 0 || !merge.Complete {
		merge.MergeState = head.MergeState
		return merge, nil
	}
	return head, nil
}

func (c *Client) readChecks(ctx context.Context, pr PullRequest, mergeSHA string) (CheckSnapshot, error) {
	args := append(graphqlArgs(pr.Repository, checkQuery), "--paginate",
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
	snapshot := CheckSnapshot{MergeState: strings.ToLower(first.MergeStateStatus), MergeSHA: first.PotentialMergeCommit.OID, Commit: "head", Complete: true}
	if mergeSHA != "" {
		snapshot.Commit = "merge"
	}
	for _, page := range pages {
		current := page.Data.Repository.PullRequest
		state := strings.ToLower(current.State)
		if state == "merged" {
			state = "closed" // REST uses closed for merged pull requests.
		}
		if current.HeadRefOID != pr.HeadSHA || current.BaseRefOID != pr.BaseSHA ||
			current.BaseRefName != pr.BaseRef || state != pr.State ||
			current.PotentialMergeCommit.OID != snapshot.MergeSHA {
			return CheckSnapshot{}, ErrPullRequestChanged
		}
		commit := current.PotentialMergeCommit
		if mergeSHA == "" {
			if len(current.Commits.Nodes) != 1 || current.Commits.Nodes[0].Commit.OID != pr.HeadSHA {
				return CheckSnapshot{}, fmt.Errorf("GitHub did not return the head commit's check rollup")
			}
			commit = current.Commits.Nodes[0].Commit
		} else if commit.OID != mergeSHA {
			return CheckSnapshot{}, ErrPullRequestChanged
		}
		for _, node := range commit.StatusCheckRollup.Contexts.Nodes {
			check := node.check()
			if check.Name == "" {
				snapshot.Complete = false
				continue
			}
			snapshot.Checks = append(snapshot.Checks, check)
		}
	}
	if !snapshot.Complete {
		snapshot.Warnings = append(snapshot.Warnings, "GitHub returned check entries without a readable name.")
	}
	return snapshot, nil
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
