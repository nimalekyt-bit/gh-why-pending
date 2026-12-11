package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

type deploymentRun struct {
	RunID              int64                      `json:"run_id"`
	URL                string                     `json:"url,omitempty"`
	PendingDeployments []github.PendingDeployment `json:"pending_deployments"`
}

type deploymentRunKey struct {
	repo github.Repository
	id   int64
}

type deploymentLookups struct {
	source      githubSource
	results     map[deploymentRunKey][]github.PendingDeployment
	warnings    []string
	rateLimited bool
}

func deploymentCandidate(status, conclusion string) bool {
	return status == "waiting" || status == "action_required" || conclusion == "action_required"
}

func (lookups *deploymentLookups) read(ctx context.Context, key deploymentRunKey) []github.PendingDeployment {
	if previous, ok := lookups.results[key]; ok {
		return previous
	}
	if lookups.rateLimited || ctx.Err() != nil {
		return nil
	}
	if lookups.results == nil {
		lookups.results = make(map[deploymentRunKey][]github.PendingDeployment)
	}
	deployments, err := lookups.source.PendingDeployments(ctx, key.repo, key.id)
	if err != nil {
		lookups.warnings = append(lookups.warnings, fmt.Sprintf("Could not read pending deployments for Actions run %d: %v", key.id, err))
		delay, _ := github.RetryDelay(err)
		lookups.rateLimited = delay > 0
	}
	lookups.results[key] = deployments
	return deployments
}

func (lookups *deploymentLookups) enrichRuns(ctx context.Context, repo github.Repository, runs []observedRun) {
	for i := range runs {
		run := &runs[i]
		if run.ID > 0 && run.confirmed() && deploymentCandidate(run.Status, run.Conclusion) {
			run.PendingDeployments = lookups.read(ctx, deploymentRunKey{repo: repo, id: run.ID})
		}
	}
}

func (report *prReport) explainDeployments(ctx context.Context, source githubSource, pr github.PullRequest) {
	lookups := deploymentLookups{source: source}
	for i := range report.Workflows {
		lookups.enrichRuns(ctx, pr.Repository, report.Workflows[i].ObservedRuns)
	}
	runs := make(map[deploymentRunKey]github.Run)
	for i := range report.Checks {
		check := &report.Checks[i]
		if !deploymentCandidate(check.State, "") || lookups.rateLimited || ctx.Err() != nil {
			continue
		}
		ref, ok := check.ActionsJob(pr)
		if !ok {
			continue
		}
		key := deploymentRunKey{repo: ref.Repository, id: ref.RunID}
		run, fetched := runs[key]
		if !fetched {
			var err error
			run, err = source.Run(ctx, ref.Repository, ref.RunID)
			if err != nil {
				lookups.warnings = append(lookups.warnings, fmt.Sprintf("Could not confirm waiting Actions run %d: %v", ref.RunID, err))
				delay, _ := github.RetryDelay(err)
				lookups.rateLimited = delay > 0
			}
			runs[key] = run
		}
		if run.ID != ref.RunID || !deploymentCandidate(run.Status, run.Conclusion) || !report.confirmsDeploymentRun(pr, run) {
			continue
		}
		if deployments := lookups.read(ctx, key); len(deployments) > 0 {
			check.DeploymentRun = &deploymentRun{RunID: run.ID, URL: run.URL, PendingDeployments: deployments}
		}
	}
	report.Warnings = append(report.Warnings, lookups.warnings...)
}

func (report prReport) confirmsDeploymentRun(pr github.PullRequest, run github.Run) bool {
	if report.CheckCommit == mergeGroup {
		return report.Queue != nil && report.Queue.HeadSHA != "" &&
			run.Event == mergeGroup && run.HeadSHA == report.Queue.HeadSHA
	}
	switch run.Event {
	case pullRequest, pullRequestTarget:
		head := run.PullRequestHeads[pr.Number]
		if head == "" {
			head = run.HeadSHA
		}
		return slices.Contains(run.PullRequests, pr.Number) && head == pr.HeadSHA
	case mergeGroup:
		return false
	default:
		sha := report.HeadSHA
		if report.CheckCommit == "merge" {
			sha = report.MergeSHA
		}
		return sha != "" && run.HeadSHA == sha
	}
}

func (report prReport) deploymentForBlocker(blocker mergeBlocker) *deploymentRun {
	switch blocker.Code {
	case "required_check_failed", "required_check_pending":
		for _, check := range report.Checks {
			if blocker.matchesCheck(check) && check.DeploymentRun != nil {
				return check.DeploymentRun
			}
		}
	case "required_check_missing":
		candidate := report.uniqueWorkflowForCheck(blocker.Check)
		if candidate != nil {
			for _, run := range candidate.ObservedRuns {
				if !run.confirmed() {
					continue
				}
				if len(run.PendingDeployments) > 0 {
					return &deploymentRun{RunID: run.ID, URL: run.URL, PendingDeployments: run.PendingDeployments}
				}
				break
			}
		}
	}
	return nil
}

func deploymentHint(deployment github.PendingDeployment) string {
	name := oneLine(deployment.Environment)
	if deployment.CanApprove != nil && *deployment.CanApprove {
		return fmt.Sprintf("Review the pending deployment to %q in the workflow run.", name)
	}
	if deployment.HasReviewers {
		return fmt.Sprintf("Follow up with an environment reviewer for %q.", name)
	}
	return fmt.Sprintf("Inspect the pending deployment protection for %q in the workflow run.", name)
}

func writePendingDeployments(text *strings.Builder, deployments []github.PendingDeployment, indent string) {
	for _, deployment := range deployments {
		fmt.Fprintf(text, "%sEnvironment %q has pending deployment protection.\n", indent, oneLine(deployment.Environment))
		if deployment.CanApprove != nil && *deployment.CanApprove {
			fmt.Fprintf(text, "%sYou can review this deployment in the workflow run.\n", indent)
		} else if deployment.HasReviewers {
			fmt.Fprintf(text, "%sAn environment reviewer can approve this deployment.\n", indent)
		}
		if deployment.CanApprove != nil && !*deployment.CanApprove {
			fmt.Fprintf(text, "%sApproval is unavailable to your account for this deployment.\n", indent)
		}
		if deployment.WaitTimerMinutes > 0 {
			fmt.Fprintf(text, "%sConfigured wait timer %d minutes.\n", indent, deployment.WaitTimerMinutes)
		}
	}
}
