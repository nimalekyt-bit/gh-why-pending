package main

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

type jobNote struct {
	ID              int64        `json:"id,omitempty"`
	RunID           int64        `json:"run_id,omitempty"`
	Attempt         int          `json:"attempt,omitempty"`
	FirstFailedStep *github.Step `json:"first_failed_step,omitempty"`
}

func describeJob(job github.Job) *jobNote {
	note := &jobNote{ID: job.ID, RunID: job.RunID, Attempt: job.Attempt}
	for _, step := range job.Steps {
		if step.Conclusion != "failure" && step.Conclusion != "timed_out" {
			continue
		}
		if note.FirstFailedStep == nil || step.Number < note.FirstFailedStep.Number {
			note.FirstFailedStep = &step
		}
	}
	if note.Attempt == 0 && note.FirstFailedStep == nil {
		return nil
	}
	return note
}

func (report *prReport) addJobDetails(ctx context.Context, source githubSource, pr github.PullRequest) {
	var pending sync.WaitGroup
	workers := make(chan struct{}, 4)
	failures := make([]error, len(report.Checks))
	for i := range report.Checks {
		check := &report.Checks[i]
		if check.Category != "fail" {
			continue
		}
		ref, ok := check.ActionsJob(pr)
		if !ok {
			continue
		}
		workers <- struct{}{}
		pending.Go(func() {
			defer func() { <-workers }()
			job, err := source.Job(ctx, ref)
			failures[i] = err
			if err == nil {
				check.Job = describeJob(job)
			}
		})
	}
	pending.Wait()
	for i, err := range failures {
		if err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("Could not read Actions job details for %q: %v", report.Checks[i].Name, err))
		}
	}
}

func writeJobNote(out *strings.Builder, note *jobNote, indent string) {
	if note == nil {
		return
	}
	if note.Attempt > 0 {
		fmt.Fprintf(out, "%sRun attempt %d\n", indent, note.Attempt)
	}
	if step := note.FirstFailedStep; step != nil {
		fmt.Fprintf(out, "%sStep %d (%s)  %s\n", indent, step.Number, statusLabel(step.Conclusion), oneLine(step.Name))
	}
}
