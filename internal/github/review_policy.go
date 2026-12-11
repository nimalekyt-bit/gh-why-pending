package github

import (
	"context"
	"fmt"
	"strconv"
)

type ReviewPolicy struct {
	RequiredApprovals   int  `json:"required_approving_review_count,omitempty"`
	CodeOwnerReview     bool `json:"require_code_owner_review,omitempty"`
	LastPushApproval    bool `json:"require_last_push_approval,omitempty"`
	ResolveThreads      bool `json:"required_review_thread_resolution,omitempty"`
	DismissStaleReviews bool `json:"dismiss_stale_reviews_on_push,omitempty"`
}

func (policy ReviewPolicy) Combine(other ReviewPolicy) ReviewPolicy {
	return ReviewPolicy{
		RequiredApprovals:   max(policy.RequiredApprovals, other.RequiredApprovals),
		CodeOwnerReview:     policy.CodeOwnerReview || other.CodeOwnerReview,
		LastPushApproval:    policy.LastPushApproval || other.LastPushApproval,
		ResolveThreads:      policy.ResolveThreads || other.ResolveThreads,
		DismissStaleReviews: policy.DismissStaleReviews || other.DismissStaleReviews,
	}
}

const classicReviewFields = `
      baseRef { branchProtectionRule {
        requiresApprovingReviews requiredApprovingReviewCount requiresCodeOwnerReviews
        requireLastPushApproval requiresConversationResolution dismissesStaleReviews
      } }`

type classicReviewRule struct {
	RequiresApprovingReviews       bool
	RequiredApprovingReviewCount   int
	RequiresCodeOwnerReviews       bool
	RequireLastPushApproval        bool
	RequiresConversationResolution bool
	DismissesStaleReviews          bool
}

func (rule *classicReviewRule) reviewPolicy() ReviewPolicy {
	if rule == nil {
		return ReviewPolicy{}
	}
	policy := ReviewPolicy{
		CodeOwnerReview: rule.RequiresCodeOwnerReviews, LastPushApproval: rule.RequireLastPushApproval,
		ResolveThreads: rule.RequiresConversationResolution, DismissStaleReviews: rule.DismissesStaleReviews,
	}
	if rule.RequiresApprovingReviews {
		policy.RequiredApprovals = rule.RequiredApprovingReviewCount
	}
	return policy
}

type ReviewThread struct {
	ID  string `json:"id"`
	URL string `json:"url,omitempty"`
}

const unresolvedThreadsQuery = `
query($owner: String!, $repo: String!, $number: Int!, $endCursor: String) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $number) {
      headRefOid baseRefName baseRefOid state mergeStateStatus
      reviewThreads(first: 100, after: $endCursor) {
        nodes { id isResolved comments(first: 1) { nodes { url } } }
        pageInfo { hasNextPage endCursor }
      }
    }
  }
}`

// UnresolvedReviewThreads reads threads on the same blocked PR snapshot.
func (c *Client) UnresolvedReviewThreads(ctx context.Context, pr PullRequest) ([]ReviewThread, error) {
	args := append(graphqlArgs(pr.Repository, unresolvedThreadsQuery), "--paginate", "-F", "number="+strconv.Itoa(pr.Number))
	output, err := c.execute(ctx, args...)
	if err != nil {
		return nil, err
	}
	type reviewPage struct {
		Data struct {
			Repository struct {
				PullRequest struct {
					checkPull
					ReviewThreads *struct {
						Nodes []struct {
							ID         string
							IsResolved bool
							Comments   struct{ Nodes []struct{ URL string } }
						}
					}
				}
			}
		}
	}
	pages, err := decodePages[reviewPage](output, "pull request review threads")
	if err != nil {
		return nil, err
	}
	var threads []ReviewThread
	seen := make(map[string]bool)
	for _, page := range pages {
		pull := page.Data.Repository.PullRequest
		if !pull.matches(pr) || pull.MergeStateStatus != "BLOCKED" {
			return nil, ErrPullRequestChanged
		}
		if pull.ReviewThreads == nil {
			return threads, fmt.Errorf("GitHub did not include review threads for this pull request")
		}
		for _, node := range pull.ReviewThreads.Nodes {
			if node.ID == "" || node.IsResolved || seen[node.ID] {
				continue
			}
			seen[node.ID] = true
			thread := ReviewThread{ID: node.ID}
			if len(node.Comments.Nodes) > 0 {
				thread.URL = node.Comments.Nodes[0].URL
			}
			threads = append(threads, thread)
		}
	}
	return threads, nil
}
