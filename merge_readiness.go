package main

import (
	"fmt"
	"slices"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

type mergeReadiness struct {
	State          string         `json:"state"`
	Reason         string         `json:"reason"`
	Summary        string         `json:"summary"`
	Detail         string         `json:"detail,omitempty"`
	RequiredPassed int            `json:"required_passed"`
	RequiredTotal  int            `json:"required_total"`
	Blockers       []mergeBlocker `json:"blockers,omitempty"`
}

type mergeBlocker struct {
	ReviewThreads []github.ReviewThread `json:"review_threads,omitempty"`
	Code          string                `json:"code"`
	Summary       string                `json:"summary"`
	Next          string                `json:"next,omitempty"`
	Check         string                `json:"check,omitempty"`
	CheckKind     string                `json:"check_kind,omitempty"`
	CheckState    string                `json:"check_state,omitempty"`
	AppID         int64                 `json:"app_id,omitempty"`
	URL           string                `json:"url,omitempty"`
	Review        *github.ReviewDetails `json:"review,omitempty"`
	DeploymentRun *deploymentRun        `json:"deployment_run,omitempty"`
}

func assessReadiness(pr github.PullRequest, snapshot github.CheckSnapshot, checks []prCheck) mergeReadiness {
	var result mergeReadiness
	set := func(state, reason, summary, detail string) mergeReadiness {
		result.State, result.Reason, result.Summary, result.Detail = state, reason, summary, detail
		return result
	}
	if pr.State != "open" {
		if snapshot.Merged {
			return set("merged", "merged", "Pull request merged", "")
		}
		return set("closed", "closed", "Pull request closed", "")
	}

	queued := snapshot.Queue != nil
	githubReady := !queued && (snapshot.MergeState == "clean" || snapshot.MergeState == "unstable")
	conflicts := snapshot.MergeState == "dirty" || !queued && pr.Mergeable != nil && !*pr.Mergeable
	checkScopeKnown := snapshot.Complete || snapshot.Commit == "merge" || snapshot.Commit == mergeGroup
	checkScopeKnown = checkScopeKnown && (!queued || snapshot.Commit == mergeGroup)
	var failed, missing, pending []mergeBlocker
	conflictingCheck := false
	for _, check := range checks {
		if !check.Required {
			continue
		}
		result.RequiredTotal++
		if check.Category == "pass" {
			result.RequiredPassed++
			continue
		}
		if !checkScopeKnown || check.Category == "unknown" {
			continue
		}
		conflictingCheck = conflictingCheck || check.reportedRequired
		switch check.Category {
		case "fail":
			summary := fmt.Sprintf("Required check %q failed", check.Name)
			if check.State != "failure" && check.State != "error" {
				summary = fmt.Sprintf("Required check %q %s", check.Name, statusLabel(check.State))
			}
			failed = append(failed, checkBlocker(check, "required_check_failed", summary, "Open the check result to see what needs attention."))
		case "missing":
			missing = append(missing, checkBlocker(check, "required_check_missing",
				fmt.Sprintf("Required check %q has not reported", check.Name), "Check which workflow or app is expected to report it."))
		case "pending":
			pending = append(pending, checkBlocker(check, "required_check_pending",
				fmt.Sprintf("Waiting for required check %q", check.Name), "Wait for the check to finish."))
		}
	}

	if snapshot.Draft || snapshot.MergeState == "draft" {
		result.Blockers = append(result.Blockers, mergeBlocker{
			Code: "draft", Summary: "Pull request is a draft", Next: "Finish the draft and mark it ready for review.",
		})
	}
	if githubReady && len(result.Blockers) == 0 {
		if conflicts || conflictingCheck || snapshot.ReviewDecision == "review_required" {
			return set("unknown", "inconsistent_evidence", "Merge readiness is updating",
				"GitHub returned conflicting merge and check or review states. Try again shortly.")
		}
		if snapshot.MergeQueueEnabled {
			return set("ready", "merge_queue_ready", "Ready to enter the merge queue", "Add the PR to the merge queue.")
		}
		return set("ready", "github_mergeable", "Ready to merge", "")
	}
	if conflicts {
		result.Blockers = append(result.Blockers, mergeBlocker{
			Code: "merge_conflict", Summary: "Merge conflicts need resolution", Next: "Resolve the conflicts with the base branch.",
		})
	}
	if !queued && snapshot.MergeState == "behind" {
		result.Blockers = append(result.Blockers, mergeBlocker{
			Code: "branch_behind", Summary: "Branch must be updated", Next: "Update the PR branch with the latest base branch.",
		})
	}
	if snapshot.ReviewDecision == "changes_requested" && snapshot.MergeState == "blocked" {
		result.Blockers = append(result.Blockers, mergeBlocker{
			Code: "changes_requested", Summary: "Changes requested in review", Next: "Address the review feedback and request another review.",
		})
	}
	result.Blockers = append(result.Blockers, failed...)
	result.Blockers = append(result.Blockers, missing...)
	if snapshot.ReviewDecision == "review_required" {
		result.Blockers = append(result.Blockers, mergeBlocker{
			Code: "review_required", Summary: "Approving review required", Next: "Request a review from someone who can approve this PR.",
		})
	}
	if len(result.Blockers) > 0 {
		first := result.Blockers[0]
		result.Blockers = append(result.Blockers, pending...)
		return set("blocked", first.Code, first.Summary, "")
	}
	if queued && snapshot.Queue.State == "unmergeable" {
		return set("blocked", "merge_queue_unmergeable", "Merge queue reports a problem",
			"Open the PR to inspect the queue entry and its merge group checks.")
	}
	if len(pending) > 0 {
		result.Blockers = pending
		return set("waiting", pending[0].Code, pending[0].Summary, "")
	}
	if queued {
		switch snapshot.Queue.State {
		case "awaiting_checks":
			return set("waiting", "merge_queue_awaiting_checks", "Merge queue is waiting for checks", "")
		case "mergeable":
			return set("waiting", "merge_queue_mergeable", "Merge queue is preparing to merge this PR", "")
		case "locked":
			return set("waiting", "merge_queue_locked", "Merge queue entry is locked", "")
		default:
			return set("waiting", "merge_queue", "Waiting in the merge queue", "")
		}
	}
	switch snapshot.MergeState {
	case "blocked":
		return set("blocked", "policy_details_unavailable", "GitHub reports merge blocked",
			"Open the PR's merge box to inspect the remaining requirements.")
	case "has_hooks":
		return set("unknown", "pre_receive_hooks", "A pre-receive hook applies",
			"The hook result is available when GitHub attempts the merge.")
	default:
		return set("unknown", "merge_state_unknown", "Merge readiness is unknown",
			"Check again once GitHub has computed the merge state.")
	}
}

func checkBlocker(check prCheck, code, summary, next string) mergeBlocker {
	return mergeBlocker{
		Code: code, Summary: summary, Next: next, Check: check.Name, CheckKind: check.Kind,
		CheckState: check.State, AppID: check.AppID, URL: check.URL,
	}
}

func (report *prReport) addBlockerHints() {
	for i := range report.Readiness.Blockers {
		blocker := &report.Readiness.Blockers[i]
		if run := report.deploymentForBlocker(*blocker); run != nil {
			blocker.DeploymentRun = run
			blocker.Next = deploymentHint(run.PendingDeployments[0])
			continue
		}
		switch blocker.Code {
		case "required_check_failed":
			for _, check := range report.Checks {
				if blocker.matchesCheck(check) && check.Job != nil && check.Job.FirstFailedStep != nil {
					step := check.Job.FirstFailedStep
					blocker.Next = fmt.Sprintf("Open the job and inspect step %d (%s).", step.Number, oneLine(step.Name))
					break
				}
			}
		case "required_check_missing":
			if hint := report.workflowHint(blocker.Check); hint != "" {
				blocker.Next = hint
			}
		}
	}
}

func (report prReport) workflowHint(check string) string {
	match := report.uniqueWorkflowForCheck(check)
	if match == nil {
		return ""
	}
	if reason := disabledWorkflowReason(match.WorkflowState); reason != "" {
		return fmt.Sprintf("GitHub currently marks %s as %s. A maintainer can re-enable it if it should report this check.", match.Path, reason)
	}
	if match.WorkflowState == "deleted" {
		return fmt.Sprintf("GitHub reports %s as deleted. Check whether a replacement workflow should report this check.", match.Path)
	}
	var hint string
	for _, trigger := range match.Triggers {
		switch trigger.Status {
		case "matches", "unknown":
			return ""
		case "skipped":
			if hint == "" && trigger.Line > 0 {
				hint = fmt.Sprintf("Inspect %s:%d for a possible workflow skip.", match.Path, trigger.Line)
			}
		case "not_configured":
			if trigger.Event == mergeGroup {
				hint = fmt.Sprintf("Check the merge_group trigger in %s.", match.Path)
			}
		}
	}
	return hint
}

func (report prReport) uniqueWorkflowForCheck(check string) *workflowDiagnosis {
	var match *workflowDiagnosis
	for i := range report.Workflows {
		candidate := &report.Workflows[i]
		if !slices.Contains(candidate.CheckNames, check) && !slices.Contains(candidate.PreviousNames, check) {
			continue
		}
		if match != nil {
			return nil
		}
		match = candidate
	}
	return match
}

func (blocker mergeBlocker) matchesCheck(check prCheck) bool {
	return check.Name == blocker.Check && check.Kind == blocker.CheckKind &&
		check.AppID == blocker.AppID && check.URL == blocker.URL
}

func (readiness mergeReadiness) exitCode() int {
	switch readiness.State {
	case "ready", "merged":
		return 0
	case "closed", "blocked", "waiting":
		return 3
	default:
		return 4
	}
}
