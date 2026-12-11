package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

type watchReading struct {
	snapshot github.CheckSnapshot
	err      error
}

type watchSource struct {
	*testSource
	readings         []watchReading
	selectors        [][2]string
	requirementReads int
}

func (s *watchSource) PullRequest(ctx context.Context, selector, repo string) (github.PullRequest, error) {
	s.selectors = append(s.selectors, [2]string{selector, repo})
	return s.testSource.PullRequest(ctx, selector, repo)
}

func (s *watchSource) Checks(ctx context.Context, pr github.PullRequest) (github.CheckSnapshot, error) {
	if len(s.readings) == 0 {
		return s.testSource.Checks(ctx, pr)
	}
	reading := s.readings[0]
	s.readings = s.readings[1:]
	return reading.snapshot, reading.err
}

func (s *watchSource) Requirements(ctx context.Context, pr github.PullRequest) github.Requirements {
	s.requirementReads++
	return s.testSource.Requirements(ctx, pr)
}

func TestWatchEmitsOnlyReadinessChangesAndRetriesStaleReads(t *testing.T) {
	snapshot := func(merge, review, required, optional string) github.CheckSnapshot {
		return github.CheckSnapshot{
			MergeState: merge, ReviewDecision: review, Complete: true,
			Checks: []github.Check{
				{Name: "Test", Kind: "check_run", State: required, Required: true},
				{Name: "Optional", Kind: "check_run", State: optional},
			},
		}
	}
	source := &watchSource{
		testSource: sampleSource(),
		readings: []watchReading{
			{snapshot: snapshot("blocked", "review_required", "success", "failure")},
			{snapshot: snapshot("blocked", "review_required", "success", "success")},
			{err: github.ErrPullRequestChanged}, {err: github.ErrPullRequestChanged},
			{snapshot: snapshot("blocked", "approved", "in_progress", "success")},
			{snapshot: snapshot("clean", "approved", "success", "failure")},
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var out, stderr bytes.Buffer
	code := runCLI(ctx, source, []string{"--watch", "--interval", "1ms", "--json", "--exit-code"}, &out, &stderr)
	if code != 0 || strings.Count(stderr.String(), "Retrying") != 1 {
		t.Fatalf("watch: %d %q %q", code, out.String(), stderr.String())
	}
	var reasons []string
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var update prReport
		if err := json.Unmarshal([]byte(line), &update); err != nil {
			t.Fatalf("invalid JSON line %q: %v", line, err)
		}
		reasons = append(reasons, update.Readiness.Reason)
	}
	if !slices.Equal(reasons, []string{"review_required", "required_check_pending", "github_mergeable"}) {
		t.Fatalf("readiness updates: %v", reasons)
	}
	if len(source.selectors) != 6 || source.selectors[0] != [2]string{"", ""} {
		t.Fatalf("selectors: %v", source.selectors)
	}
	for _, selector := range source.selectors[1:] {
		if selector != [2]string{"23", "github.com/octo/project"} {
			t.Fatalf("watch moved away from the selected PR: %v", source.selectors)
		}
	}
}

func TestWatchDetectsNewRevisionsAndBlockingJobURLs(t *testing.T) {
	report := prReport{
		HeadSHA: "head", CheckCommit: "merge", MergeSHA: "merge", ChecksComplete: true,
		Readiness: mergeReadiness{
			State: "blocked", Reason: "required_check_failed",
			Blockers: []mergeBlocker{{Code: "required_check_failed", Check: "Build", CheckState: "failure", URL: "https://github.com/octo/project/actions/runs/100/job/101"}},
		},
	}
	cases := []struct {
		name   string
		change func(*prReport)
	}{
		{"PR push", func(next *prReport) { next.HeadSHA = "new-head" }},
		{"test merge rebuilt", func(next *prReport) { next.MergeSHA = "new-merge" }},
		{"check scope changed", func(next *prReport) { next.CheckCommit = "head" }},
		{"required job retried", func(next *prReport) {
			next.Readiness.Blockers[0].URL = "https://github.com/octo/project/actions/runs/100/job/102"
		}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			next := report
			next.Readiness.Blockers = slices.Clone(report.Readiness.Blockers)
			tt.change(&next)
			if sameWatchState(report, next) {
				t.Fatalf("watch ignored %s", tt.name)
			}
		})
	}
}

func TestDiffRevalidationKeepsTheSelectedRepositoryHost(t *testing.T) {
	source := &watchSource{testSource: sampleSource()}
	var out, stderr bytes.Buffer
	code := runCLI(t.Context(), source,
		[]string{"23", "-R", "github.com/octo/project", "--workflow", "ci.yml", "--event", "pull_request"},
		&out, &stderr)
	expected := [][2]string{{"23", "github.com/octo/project"}, {"23", "github.com/octo/project"}}
	if code != 0 || stderr.Len() != 0 || !slices.Equal(source.selectors, expected) {
		t.Fatalf("diff revalidation: %d, %q, selectors: %v", code, stderr.String(), source.selectors)
	}
}

func TestObservationCarriesBackoffFromPartialChecksAndRequirements(t *testing.T) {
	source := sampleSource()
	source.snapshot = github.CheckSnapshot{RetryAfter: time.Minute, MergeState: "blocked"}
	source.required = github.Requirements{Complete: true, Checks: []github.RequiredCheck{{Name: "not queried"}}}
	_, report, err := observePR(t.Context(), source, options{})
	if err != nil || report.retryAfter != time.Minute || report.RequirementsLookup != "partial" || len(report.Checks) != 0 {
		t.Fatalf("checks limited: %+v, %v", report, err)
	}

	source.snapshot = github.CheckSnapshot{Complete: true, MergeState: "blocked"}
	source.required = github.Requirements{RetryAfter: time.Minute}
	_, report, err = observePR(t.Context(), source, options{})
	if err != nil || report.retryAfter != time.Minute || report.RequirementsLookup != "partial" {
		t.Fatalf("rules limited: %+v, %v", report, err)
	}
}

func TestWatchBacksOffAfterPartialRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := sampleSource()
		source.snapshot = github.CheckSnapshot{Complete: true, MergeState: "blocked"}
		source.required = github.Requirements{RetryAfter: time.Minute, Warnings: []string{"Branch rules rate limited."}}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		var out, stderr bytes.Buffer
		code := runCLI(ctx, source, []string{"23", "--watch", "--interval", "100ms"}, &out, &stderr)
		if code != 130 || source.prReads != 1 || !strings.Contains(out.String(), "Branch rules rate limited.") {
			t.Fatalf("rate limit: exit %d, %d lookups, stdout %q, stderr %q", code, source.prReads, out.String(), stderr.String())
		}
	})
}

func TestWatchDeadlineCapsThePollingInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := sampleSource()
		source.snapshot = github.CheckSnapshot{Complete: true, MergeState: "blocked"}
		started := time.Now()
		code, out, stderr := runTestCLI(t, source, "23", "--watch", "--interval", "1m", "--timeout", "2s")
		if code != 124 || stderr != "gh why-pending: watch timed out after 2s\n" ||
			!strings.Contains(out, "GitHub reports merge blocked") {
			t.Fatalf("timeout: %d %q %q", code, out, stderr)
		}
		if elapsed := time.Since(started); elapsed != 2*time.Second || source.prReads != 1 {
			t.Fatalf("timeout after %v and %d reads", elapsed, source.prReads)
		}
	})
}

func TestWatchRejectsInvalidTimeout(t *testing.T) {
	for _, args := range [][]string{
		{"--timeout", "1s"},
		{"--watch", "--timeout", "0s"},
		{"--watch", "--timeout=-2s"},
	} {
		code, _, stderr := runTestCLI(t, sampleSource(), args...)
		if code != 2 || !strings.Contains(stderr, "--timeout requires --watch and a positive duration") {
			t.Errorf("%v: exit %d, stderr %q", args, code, stderr)
		}
	}
}

func TestWatchReusesBranchRulesUntilExpiryOrBaseChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := &watchSource{testSource: sampleSource()}
		source.required.Complete = true
		observer := watchObserver{githubSource: source}
		read := func(pr github.PullRequest, want int) {
			t.Helper()
			observer.Requirements(t.Context(), pr)
			if source.requirementReads != want {
				t.Fatalf("%s at %s: got %d rule reads, want %d", pr.BaseRef, pr.BaseSHA, source.requirementReads, want)
			}
		}

		pr := source.pr
		read(pr, 1)
		time.Sleep(watchRuleLifetime - time.Second)
		pr.HeadSHA = "new-head"
		read(pr, 1)
		time.Sleep(time.Second)
		read(pr, 2)
		pr.BaseSHA = "new-base"
		read(pr, 3)
		pr.BaseRef = "release"
		read(pr, 4)
		pr.Repository.Host = "ghe.example"
		read(pr, 5)
		read(pr, 5)
	})
}

func TestWatchOnlyCachesCompleteRulesForAKnownBase(t *testing.T) {
	cases := []struct {
		name    string
		rules   github.Requirements
		missing bool
	}{
		{name: "partial response"},
		{name: "warnings", rules: github.Requirements{Complete: true, Warnings: []string{"Branch rules unavailable."}}},
		{name: "rate limit", rules: github.Requirements{Complete: true, RetryAfter: time.Minute}},
		{name: "unknown base SHA", rules: github.Requirements{Complete: true}, missing: true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			source := &watchSource{testSource: sampleSource()}
			source.required = tt.rules
			observer := watchObserver{githubSource: source}
			pr := source.pr
			if tt.missing {
				pr.BaseSHA = ""
			}
			observer.Requirements(t.Context(), pr)
			observer.Requirements(t.Context(), pr)
			if source.requirementReads != 2 {
				t.Fatalf("got %d rule reads, want 2", source.requirementReads)
			}
		})
	}
}

func TestWatchRechecksCachedRulesBeforeReportingReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ready := github.CheckSnapshot{Complete: true, MergeState: "clean"}
		source := &watchSource{
			testSource: sampleSource(),
			readings: []watchReading{
				{snapshot: github.CheckSnapshot{Complete: true, MergeState: "blocked"}},
				{snapshot: ready},
				{snapshot: github.CheckSnapshot{Complete: true, MergeState: "behind"}},
				{snapshot: ready},
				{snapshot: ready},
			},
		}
		source.required.Complete = true
		var out, stderr bytes.Buffer
		code := runCLI(t.Context(), source, []string{"23", "--watch", "--interval", "1s", "--timeout", "5s", "--json"}, &out, &stderr)
		if code != 0 || stderr.Len() != 0 || source.prReads != 5 || source.requirementReads != 3 {
			t.Fatalf("watch: exit %d, %d PR reads, %d rule reads, stdout %q, stderr %q",
				code, source.prReads, source.requirementReads, out.String(), stderr.String())
		}
		var reasons []string
		for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
			var update prReport
			if err := json.Unmarshal([]byte(line), &update); err != nil {
				t.Fatalf("invalid JSON line %q: %v", line, err)
			}
			reasons = append(reasons, update.Readiness.Reason)
		}
		if !slices.Equal(reasons, []string{"policy_details_unavailable", "branch_behind", "github_mergeable"}) {
			t.Fatalf("readiness updates: %v", reasons)
		}
	})
}

func TestWatchCanBeInterruptedAndValidatesItsInterval(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, stderr bytes.Buffer
	if code := runCLI(ctx, sampleSource(), []string{"--watch"}, &out, &stderr); code != 130 || out.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("interrupt: %d %q %q", code, out.String(), stderr.String())
	}
	code, _, errText := runTestCLI(t, sampleSource(), "--watch", "--interval", "0s")
	if code != 2 || !strings.Contains(errText, "positive duration") {
		t.Fatalf("invalid interval: %d %q", code, errText)
	}
}
