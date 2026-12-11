package github

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
)

type HistoricalCheck struct {
	Check  Check
	Commit string
	Source string
}

// History is evidence from a bounded sample. A check absent from this sample
// may have run on an older commit or been replaced by a newer check run.
const checkHistoryQuery = `
query($owner: String!, $repo: String!, $number: Int!, $base: GitObjectID!) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $number) {
      headRefOid baseRefOid
      commits(last: 6) { nodes { commit { ...History } } }
    }
    base: object(oid: $base) {
      ... on Commit { oid history(first: 5) { nodes { ...History } } }
    }
  }
}
fragment History on Commit {
  oid
  statusCheckRollup {
    contexts(first: 100) {
      nodes {
        __typename
        ... on CheckRun {
          name status conclusion detailsUrl
          checkSuite { app { databaseId slug } workflowRun { workflow { name } } }
        }
      }
    }
  }
}`

func (c *Client) CheckHistory(ctx context.Context, pr PullRequest) ([]HistoricalCheck, error) {
	args := append(graphqlArgs(pr.Repository, checkHistoryQuery),
		"-F", "number="+strconv.Itoa(pr.Number), "-f", "base="+pr.BaseSHA)
	output, err := c.execute(ctx, args...)
	if err != nil {
		return nil, err
	}
	var response struct {
		Data struct {
			Repository struct {
				PullRequest struct {
					HeadRefOID string
					BaseRefOID string
					Commits    struct {
						Nodes []struct{ Commit checkCommit }
					}
				}
				Base struct {
					OID     string
					History struct{ Nodes []checkCommit }
				}
			}
		}
	}
	if err := json.Unmarshal(output, &response); err != nil {
		return nil, fmt.Errorf("decode GitHub check history: %w", err)
	}
	current := response.Data.Repository
	if current.PullRequest.HeadRefOID != pr.HeadSHA || current.PullRequest.BaseRefOID != pr.BaseSHA {
		return nil, ErrPullRequestChanged
	}

	seen := map[string]bool{pr.HeadSHA: true}
	var result []HistoricalCheck
	appendCommit := func(commit checkCommit, source string) {
		if commit.OID == "" || seen[commit.OID] {
			return
		}
		seen[commit.OID] = true
		for _, node := range commit.StatusCheckRollup.Contexts.Nodes {
			check := node.check()
			if check.State == "success" && check.App == "github-actions" && check.Name != "" {
				result = append(result, HistoricalCheck{Check: check, Commit: commit.OID, Source: source})
			}
		}
	}
	pullCommits := current.PullRequest.Commits.Nodes
	for i := len(pullCommits) - 1; i >= 0; i-- {
		appendCommit(pullCommits[i].Commit, "pull_request")
	}
	if current.Base.OID != pr.BaseSHA {
		return result, fmt.Errorf("GitHub did not return history for the selected base commit")
	}
	for _, commit := range current.Base.History.Nodes {
		appendCommit(commit, "base_branch")
	}
	return result, nil
}
