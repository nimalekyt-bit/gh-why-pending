package main

import (
	"strings"
	"testing"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

func TestMergeReadinessDistinguishesChecksFromMergePolicy(t *testing.T) {
	pr := sampleSource().pr
	optionalFailure := github.Check{Name: "Optional", Kind: "check_run", State: "failure"}
	success := github.Check{Name: "Test", Kind: "check_run", State: "success", Required: true}
	pending := github.Check{Name: "Test", Kind: "check_run", State: "in_progress", Required: true}
	cases := []struct {
		name     string
		snapshot github.CheckSnapshot
		state    string
		reason   string
	}{
		{"optional failure", github.CheckSnapshot{Complete: true, MergeState: "unstable", Checks: []github.Check{optionalFailure, success}}, "ready", "github_mergeable"},
		{"review", github.CheckSnapshot{Complete: true, MergeState: "blocked", ReviewDecision: "review_required", Checks: []github.Check{optionalFailure, success}}, "blocked", "review_required"},
		{"changes", github.CheckSnapshot{Complete: true, MergeState: "blocked", ReviewDecision: "changes_requested"}, "blocked", "changes_requested"},
		{"draft", github.CheckSnapshot{Complete: true, MergeState: "blocked", Draft: true}, "blocked", "draft"},
		{"conflict", github.CheckSnapshot{MergeState: "dirty"}, "blocked", "merge_conflict"},
		{"outdated", github.CheckSnapshot{MergeState: "behind"}, "blocked", "branch_behind"},
		{"checks running", github.CheckSnapshot{Complete: true, MergeState: "blocked", Checks: []github.Check{pending}}, "waiting", "required_check_pending"},
		{"conflicting readiness", github.CheckSnapshot{Complete: true, MergeState: "clean", Checks: []github.Check{pending}}, "unknown", "inconsistent_evidence"},
		{"blocked without details", github.CheckSnapshot{Complete: true, MergeState: "blocked"}, "blocked", "policy_details_unavailable"},
		{"pre-receive hook", github.CheckSnapshot{MergeState: "has_hooks"}, "unknown", "pre_receive_hooks"},
		{"unknown", github.CheckSnapshot{MergeState: "unknown"}, "unknown", "merge_state_unknown"},
		{"queue head fallback", github.CheckSnapshot{MergeState: "behind", Commit: "head", Checks: []github.Check{pending}, Queue: &github.QueueStatus{State: "awaiting_checks"}}, "waiting", "merge_queue_awaiting_checks"},
		{"queue advancing", github.CheckSnapshot{MergeState: "clean", Commit: mergeGroup, Complete: true, Checks: []github.Check{success}, Queue: &github.QueueStatus{State: "mergeable"}}, "waiting", "merge_queue_mergeable"},
		{"queue enabled", github.CheckSnapshot{MergeState: "clean", Complete: true, MergeQueueEnabled: true}, "ready", "merge_queue_ready"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := assessReadiness(pr, tt.snapshot, reconcileChecks(tt.snapshot, nil))
			if got.State != tt.state || got.Reason != tt.reason {
				t.Fatalf("readiness: %+v, want %s/%s", got, tt.state, tt.reason)
			}
		})
	}
}

func TestReadinessUsesTheWholePRWithACheckFilter(t *testing.T) {
	source := sampleSource()
	source.required.Complete = true
	source.snapshot = github.CheckSnapshot{
		Complete: true, MergeState: "blocked", ReviewDecision: "review_required",
		Checks: []github.Check{
			{Name: "Test", Kind: "check_run", State: "success", Required: true},
			{Name: "Optional", Kind: "check_run", State: "failure"},
		},
	}
	code, out, stderr := runTestCLI(t, source, "23", "--check", "Optional", "--exit-code")
	if code != 3 || stderr != "" || !strings.HasPrefix(out, "octo/project#23  Approving review required\n") ||
		!strings.Contains(out, "The required check passed.") || !strings.Contains(out, "failure  Optional") {
		t.Fatalf("readiness report: %d %q %q", code, out, stderr)
	}
}

func TestReadinessDoesNotInferMissingChecksFromIncompleteEvidence(t *testing.T) {
	snapshot := github.CheckSnapshot{Commit: "head", MergeState: "blocked", Complete: false}
	requirements := []github.RequiredCheck{{Name: "Test"}}
	got := assessReadiness(sampleSource().pr, snapshot, reconcileChecks(snapshot, requirements))
	if got.Reason != "policy_details_unavailable" || len(got.Blockers) != 0 || got.RequiredTotal != 1 {
		t.Fatalf("readiness: %+v", got)
	}
}

func TestExitCodeReportsMergeReadinessOnlyWhenRequested(t *testing.T) {
	cases := []struct {
		name     string
		open     bool
		snapshot github.CheckSnapshot
		expected int
	}{
		{"ready", true, github.CheckSnapshot{MergeState: "clean", Complete: true}, 0},
		{"blocked", true, github.CheckSnapshot{MergeState: "blocked", Complete: true}, 3},
		{"unknown", true, github.CheckSnapshot{MergeState: "unknown"}, 4},
		{"closed", false, github.CheckSnapshot{}, 3},
		{"merged", false, github.CheckSnapshot{Merged: true}, 0},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			source := sampleSource()
			if !tt.open {
				source.pr.State = "closed"
			}
			source.snapshot = tt.snapshot
			code, out, stderr := runTestCLI(t, source, "23", "--json")
			if code != 0 || out == "" || stderr != "" {
				t.Fatalf("default code: %d %q %q", code, out, stderr)
			}
			code, out, stderr = runTestCLI(t, source, "23", "--json", "--exit-code")
			if code != tt.expected || out == "" || stderr != "" {
				t.Fatalf("exit code: %d %q %q", code, out, stderr)
			}
		})
	}
}
