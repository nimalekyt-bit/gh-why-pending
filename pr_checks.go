package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

type prReport struct {
	ReviewPolicy       github.ReviewPolicy `json:"review_policy,omitzero"`
	retryAfter         time.Duration
	Readiness          mergeReadiness      `json:"readiness"`
	Repository         string              `json:"repository"`
	PullRequest        int                 `json:"pull_request"`
	URL                string              `json:"url"`
	State              string              `json:"state"`
	BaseBranch         string              `json:"base_branch"`
	HeadSHA            string              `json:"head_sha"`
	MergeSHA           string              `json:"merge_sha,omitempty"`
	MergeState         string              `json:"merge_state,omitempty"`
	CheckCommit        string              `json:"check_commit"`
	Queue              *github.QueueStatus `json:"merge_queue,omitempty"`
	Activity           string              `json:"activity"`
	CheckFilter        string              `json:"check_filter,omitempty"`
	Outcome            string              `json:"outcome"`
	ChecksComplete     bool                `json:"checks_complete"`
	RequirementsLookup string              `json:"requirements_lookup"`
	Checks             []prCheck           `json:"checks"`
	Workflows          []workflowDiagnosis `json:"workflows,omitempty"`
	Warnings           []string            `json:"warnings,omitempty"`
}

type prCheck struct {
	github.Check
	reportedRequired bool
	Category         string         `json:"category"`
	Detail           string         `json:"detail,omitempty"`
	Job              *jobNote       `json:"job,omitempty"`
	Previous         *previousCheck `json:"previous_success,omitempty"`
	DeploymentRun    *deploymentRun `json:"deployment_run,omitempty"`
}

func diagnosePR(ctx context.Context, source githubSource, opts options) (prReport, error) {
	pr, report, err := observePR(ctx, source, opts)
	if err != nil {
		return prReport{}, err
	}
	report.explain(ctx, source, pr, opts)
	return report, nil
}

func observePR(ctx context.Context, source githubSource, opts options) (github.PullRequest, prReport, error) {
	pr, snapshot, err := readPRChecks(ctx, source, opts)
	if err != nil {
		return github.PullRequest{}, prReport{}, err
	}
	report := prReport{
		retryAfter:   snapshot.RetryAfter,
		ReviewPolicy: snapshot.ReviewPolicy,
		Repository:   pr.Repository.String(), PullRequest: pr.Number, URL: pr.URL,
		State: pr.State, BaseBranch: pr.BaseRef, HeadSHA: pr.HeadSHA,
		MergeSHA: snapshot.MergeSHA, MergeState: snapshot.MergeState, CheckCommit: snapshot.Commit,
		Queue:    snapshot.Queue,
		Activity: opts.activity, CheckFilter: opts.check, ChecksComplete: snapshot.Complete,
		RequirementsLookup: "not_checked", Warnings: snapshot.Warnings,
	}
	var requirements []github.RequiredCheck
	if pr.State == "open" {
		report.RequirementsLookup = "partial"
		if report.retryAfter > 0 {
			report.Warnings = append(report.Warnings, "Branch rule lookup deferred while GitHub limits requests.")
		} else {
			configured := source.Requirements(ctx, pr)
			requirements = configured.Checks
			report.ReviewPolicy = report.ReviewPolicy.Combine(configured.ReviewPolicy)
			report.retryAfter = configured.RetryAfter
			if configured.Complete {
				report.RequirementsLookup = "complete"
			}
			report.Warnings = append(report.Warnings, configured.Warnings...)
		}
	}
	checks := reconcileChecks(snapshot, requirements)
	report.Readiness = assessReadiness(pr, snapshot, checks)
	report.Checks = filterChecks(checks, opts.check, snapshot.Complete)
	report.Outcome = checksOutcome(report)
	report.readReviewThreads(ctx, source, pr)
	return pr, report, nil
}

func (report *prReport) explain(ctx context.Context, source githubSource, pr github.PullRequest, opts options) {
	if report.retryAfter > 0 {
		return
	}
	report.explainReviews(ctx, source, pr)
	report.addJobDetails(ctx, source, pr)
	report.explainWorkflows(ctx, source, pr, opts)
	report.explainDeployments(ctx, source, pr)
	report.addBlockerHints()
}

func (report *prReport) explainWorkflows(ctx context.Context, source githubSource, pr github.PullRequest, opts options) {
	if pr.State == "open" {
		// The check lookup has verified this test merge against the same PR.
		pr.MergeSHA = report.MergeSHA
		model := triggerModel{source: source, pr: pr, opts: opts}
		switch {
		case report.CheckCommit == mergeGroup && report.Queue != nil:
			model.groupSHA = report.Queue.HeadSHA
			model.opts.event, model.opts.activity = mergeGroup, checksRequested
			report.Activity = model.opts.activity
		case report.Queue != nil:
			return
		case opts.event == mergeGroup:
			report.Warnings = append(report.Warnings, "GitHub did not supply an active merge group commit for this PR.")
			return
		}
		report.addWorkflowDiagnostics(ctx, &model)
	}
}

func readPRChecks(ctx context.Context, source githubSource, opts options) (github.PullRequest, github.CheckSnapshot, error) {
	for attempt := 0; ; attempt++ {
		pr, err := source.PullRequest(ctx, opts.pr, opts.repo)
		if err != nil {
			return github.PullRequest{}, github.CheckSnapshot{}, err
		}
		snapshot, err := source.Checks(ctx, pr)
		if attempt == 0 && errors.Is(err, github.ErrPullRequestChanged) {
			continue
		}
		return pr, snapshot, err
	}
}

func reconcileChecks(snapshot github.CheckSnapshot, requirements []github.RequiredCheck) []prCheck {
	checks := make([]prCheck, 0, len(snapshot.Checks))
	byName := make(map[string][]int)
	for _, check := range snapshot.Checks {
		byName[check.Name] = append(byName[check.Name], len(checks))
		checks = append(checks, prCheck{Check: check, Category: checkCategory(check.State), reportedRequired: check.Required})
	}
	seen := make(map[github.RequiredCheck]bool)
	for _, required := range requirements {
		required.AppID = max(0, required.AppID)
		if required.Name == "" || seen[required] {
			continue
		}
		seen[required] = true
		matched, unknownSource := false, false
		for _, index := range byName[required.Name] {
			check := &checks[index]
			if required.AppID == 0 || check.AppID == required.AppID {
				matched, check.Required = true, true
			} else if check.AppID == 0 {
				unknownSource = true
			}
		}
		if matched {
			continue
		}
		missing := unreportedCheck(required.Name, snapshot.Complete)
		missing.Kind, missing.AppID, missing.Required = "requirement", required.AppID, true
		if unknownSource {
			missing.State, missing.Category = "source_unknown", "unknown"
			missing.Detail = "A check with this name was reported. GitHub did not identify its source app."
		} else if len(byName[required.Name]) > 0 {
			missing.Detail = "A check with this name was reported by a different app."
		}
		checks = append(checks, missing)
	}
	slices.SortStableFunc(checks, func(a, b prCheck) int {
		if a.Required != b.Required {
			if a.Required {
				return -1
			}
			return 1
		}
		if order := cmp.Compare(a.Name, b.Name); order != 0 {
			return order
		}
		if order := cmp.Compare(a.Kind, b.Kind); order != 0 {
			return order
		}
		return cmp.Compare(a.AppID, b.AppID)
	})
	return checks
}

func filterChecks(checks []prCheck, name string, complete bool) []prCheck {
	if name == "" {
		return checks
	}
	checks = slices.DeleteFunc(checks, func(check prCheck) bool {
		return !matchesCheckName(check.Check, name)
	})
	if len(checks) == 0 {
		checks = append(checks, unreportedCheck(name, complete))
	}
	return checks
}

func unreportedCheck(name string, complete bool) prCheck {
	check := prCheck{Check: github.Check{Name: name, Kind: "requested_check", State: "not_reported"}, Category: "missing"}
	if !complete {
		check.State, check.Category = "unknown", "unknown"
		check.Detail = "GitHub returned incomplete check data for this PR."
	}
	return check
}

func checkCategory(state string) string {
	switch state {
	case "success", "neutral", "skipped":
		return "pass"
	case "error", "failure", "action_required", "cancelled", "stale", "startup_failure", "timed_out":
		return "fail"
	case "pending", "queued", "requested", "waiting", "in_progress":
		return "pending"
	case "expected", "not_reported":
		return "missing"
	default:
		return "unknown"
	}
}

func checksOutcome(report prReport) string {
	counts := report.checkCounts()
	switch {
	case counts["missing"] > 0:
		return "check_missing"
	case counts["fail"] > 0:
		return "check_failed"
	case counts["pending"] > 0:
		return "check_pending"
	case counts["unknown"] > 0 || !report.ChecksComplete:
		return "inconclusive"
	case len(report.Checks) > 0:
		return "checks_passing"
	default:
		return "no_checks_reported"
	}
}

func (report prReport) checkCounts() map[string]int {
	counts := make(map[string]int)
	for _, check := range report.Checks {
		counts[check.Category]++
	}
	return counts
}

func (report *prReport) addWorkflowDiagnostics(ctx context.Context, model *triggerModel) {
	var missing []string
	var missingChecks []*prCheck
	for i := range report.Checks {
		check := &report.Checks[i]
		if check.Category == "missing" && check.Kind != "commit_status" &&
			(check.AppID == 0 || check.AppID == githubActionsApp) {
			missingChecks = append(missingChecks, check)
			missing = append(missing, check.Name)
		}
	}
	if len(missing) == 0 && (len(report.Checks) > 0 || !report.ChecksComplete) {
		return
	}
	if !strings.EqualFold(model.pr.Repository.Host, "github.com") {
		report.Warnings = append(report.Warnings, "Workflow trigger modeling is available on GitHub.com.")
		return
	}
	historicalPaths := report.addCheckHistory(ctx, model.source, model.pr, missingChecks)
	workflows, unmatched, warnings := discoverWorkflows(ctx, model, missing, historicalPaths)
	report.Workflows = workflows
	report.Warnings = append(report.Warnings, warnings...)
	for _, name := range unmatched {
		report.Warnings = append(report.Warnings, fmt.Sprintf("No matching Actions job name was found in the readable workflows for %q.", name))
	}
}
