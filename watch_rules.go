package main

import (
	"context"
	"time"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

const watchRuleLifetime = 45 * time.Second

type watchRuleKey struct {
	repo   github.Repository
	branch string
	sha    string
}

type watchObserver struct {
	githubSource
	key       watchRuleKey
	cached    github.Requirements
	expiresAt time.Time
	usedCache bool
}

func (observer *watchObserver) Requirements(ctx context.Context, pr github.PullRequest) github.Requirements {
	key := watchRuleKey{repo: pr.Repository, branch: pr.BaseRef, sha: pr.BaseSHA}
	observer.usedCache = key == observer.key && time.Now().Before(observer.expiresAt)
	if observer.usedCache {
		return observer.cached
	}

	requirements := observer.githubSource.Requirements(ctx, pr)
	observer.expiresAt = time.Time{}
	if key.sha != "" && requirements.Complete && requirements.RetryAfter == 0 && len(requirements.Warnings) == 0 {
		observer.key = key
		observer.cached = requirements
		observer.expiresAt = time.Now().Add(watchRuleLifetime)
	}
	return requirements
}

func (observer *watchObserver) observe(ctx context.Context, opts options) (github.PullRequest, prReport, error) {
	observer.usedCache = false
	pr, report, err := observePR(ctx, observer, opts)
	if err != nil || report.Readiness.State != "ready" || !observer.usedCache {
		return pr, report, err
	}
	// Re-read merge readiness and branch rules before this one-shot terminal update.
	observer.expiresAt = time.Time{}
	return observePR(ctx, observer, opts)
}
