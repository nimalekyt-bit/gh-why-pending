package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

type watchReading struct {
	snapshot github.CheckSnapshot
	err      error
}

type watchSource struct {
	*testSource
	readings  []watchReading
	selectors [][2]string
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
		if selector != [2]string{"23", "octo/project"} {
			t.Fatalf("watch moved away from the selected PR: %v", source.selectors)
		}
	}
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
