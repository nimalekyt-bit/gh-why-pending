package github

import (
	"context"
	"fmt"
	"net/url"
	"time"
)

type RequiredCheck struct {
	Name  string
	AppID int64
}

type Requirements struct {
	ReviewPolicy ReviewPolicy
	RetryAfter   time.Duration
	Checks       []RequiredCheck
	Complete     bool
	Warnings     []string
}

func (c *Client) Requirements(ctx context.Context, pr PullRequest) Requirements {
	repo, branch := pr.Repository, url.PathEscape(pr.BaseRef)
	var result Requirements
	var legacy struct {
		Name       string
		Protection struct {
			StatusChecks *struct {
				Contexts []string
				Checks   []struct {
					Context string
					AppID   int64 `json:"app_id"`
				}
			} `json:"required_status_checks"`
		}
	}
	if err := c.getJSON(ctx, repo, repo.endpoint("branches/"+branch), &legacy); err != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf("Could not read classic branch protection: %v", err))
		result.RetryAfter, _ = RetryDelay(err)
		if result.RetryAfter > 0 {
			return result
		}
	} else if legacy.Name != pr.BaseRef || legacy.Protection.StatusChecks == nil {
		result.Warnings = append(result.Warnings, "GitHub did not include classic status-check settings for the base branch.")
	} else {
		settings := legacy.Protection.StatusChecks
		// The checks array carries source restrictions. On older servers,
		// contexts may be the only representation.
		configured := make(map[string]bool, len(settings.Checks))
		for _, check := range settings.Checks {
			configured[check.Context] = true
			result.Checks = append(result.Checks, RequiredCheck{Name: check.Context, AppID: check.AppID})
		}
		for _, name := range settings.Contexts {
			if !configured[name] {
				result.Checks = append(result.Checks, RequiredCheck{Name: name})
			}
		}
	}

	type rule struct {
		Type       string
		Parameters struct {
			ReviewPolicy
			Checks []struct {
				Context string
				AppID   int64 `json:"integration_id"`
			} `json:"required_status_checks"`
		}
	}
	pages, err := getPages[[]rule](ctx, c, repo, repo.endpoint("rules/branches/"+branch))
	if err != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf("Could not read active rulesets: %v", err))
		result.RetryAfter, _ = RetryDelay(err)
	}
	for _, page := range pages {
		for _, rule := range page {
			if rule.Type == "pull_request" {
				result.ReviewPolicy = result.ReviewPolicy.Combine(rule.Parameters.ReviewPolicy)
			}
			if rule.Type != "required_status_checks" {
				continue
			}
			for _, check := range rule.Parameters.Checks {
				result.Checks = append(result.Checks, RequiredCheck{Name: check.Context, AppID: check.AppID})
			}
		}
	}
	result.Complete = len(result.Warnings) == 0
	return result
}
