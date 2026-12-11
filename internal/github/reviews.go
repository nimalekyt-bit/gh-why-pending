package github

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const reviewDetailsQuery = `
query($owner: String!, $repo: String!, $number: Int!, $changes: Boolean!) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $number) {
      headRefOid baseRefOid baseRefName state reviewDecision
      latestOpinionatedReviews(first: 100) @include(if: $changes) {
        pageInfo { hasNextPage }
        nodes { state url author { login } commit { oid } }
      }
      reviewRequests(first: 100) {
        pageInfo { hasNextPage }
        nodes {
          requestedReviewer {
            __typename
            ... on User { login url }
            ... on Team { combinedSlug url }
            ... on Bot { login url }
          }
        }
      }
    }
  }
}`

type ReviewDetails struct {
	Changes   []ChangeRequest   `json:"changes_requested,omitempty"`
	Requested []RequestedReview `json:"requested_reviewers,omitempty"`
	Complete  bool              `json:"complete"`
}

type ChangeRequest struct {
	Reviewer string `json:"reviewer,omitempty"`
	URL      string `json:"url"`
	Commit   string `json:"commit,omitempty"`
}

type RequestedReview struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

// Reviews reads evidence for a review decision the overview already observed.
// A review request identifies a recipient and does not establish merge policy.
func (c *Client) Reviews(ctx context.Context, pr PullRequest, decision string) (ReviewDetails, error) {
	var response struct {
		Data struct {
			Repository struct {
				PullRequest struct {
					checkPull
					LatestOpinionatedReviews *struct {
						PageInfo struct{ HasNextPage bool }
						Nodes    []struct {
							State  string
							URL    string
							Author *struct{ Login string }
							Commit *struct{ OID string }
						}
					}
					ReviewRequests *struct {
						PageInfo struct{ HasNextPage bool }
						Nodes    []struct {
							RequestedReviewer struct {
								Type         string `json:"__typename"`
								Login        string
								CombinedSlug string
								URL          string
							}
						}
					}
				}
			}
		}
	}
	changes := decision == "changes_requested"
	args := append(graphqlArgs(pr.Repository, reviewDetailsQuery), "-F", "number="+strconv.Itoa(pr.Number),
		"-F", "changes="+strconv.FormatBool(changes))
	data, err := c.execute(ctx, args...)
	if err != nil {
		return ReviewDetails{}, err
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return ReviewDetails{}, fmt.Errorf("decode GitHub review details: %w", err)
	}
	pull := response.Data.Repository.PullRequest
	if !pull.matches(pr) || !strings.EqualFold(pull.ReviewDecision, decision) {
		return ReviewDetails{}, ErrPullRequestChanged
	}

	details := ReviewDetails{Complete: true}
	if changes {
		reviews := pull.LatestOpinionatedReviews
		if reviews == nil {
			details.Complete = false
		} else {
			details.Complete = !reviews.PageInfo.HasNextPage
			for _, node := range reviews.Nodes {
				if node.State != "CHANGES_REQUESTED" {
					continue
				}
				if node.URL == "" {
					details.Complete = false
					continue
				}
				change := ChangeRequest{URL: node.URL}
				if node.Author != nil {
					change.Reviewer = node.Author.Login
				}
				if node.Commit != nil {
					change.Commit = node.Commit.OID
				}
				details.Changes = append(details.Changes, change)
			}
		}
	}
	if pull.ReviewRequests == nil {
		details.Complete = false
		return details, nil
	}
	details.Complete = details.Complete && !pull.ReviewRequests.PageInfo.HasNextPage
	for _, node := range pull.ReviewRequests.Nodes {
		reviewer := node.RequestedReviewer
		request := RequestedReview{Kind: strings.ToLower(reviewer.Type), URL: reviewer.URL}
		switch reviewer.Type {
		case "User", "Bot":
			request.Name = reviewer.Login
		case "Team":
			request.Name = reviewer.CombinedSlug
		}
		if request.Name == "" {
			details.Complete = false
			continue
		}
		details.Requested = append(details.Requested, request)
	}
	return details, nil
}
