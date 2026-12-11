package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
	"github.com/nimalekyt-bit/gh-why-pending/internal/workflow"
)

type githubSource interface {
	PullRequest(context.Context, string, string) (github.PullRequest, error)
	Workflow(context.Context, github.Repository, string, string) ([]byte, error)
	Files(context.Context, github.PullRequest) (github.FileList, error)
	Runs(context.Context, github.PullRequest) ([]github.Run, error)
	TargetRuns(context.Context, github.PullRequest) ([]github.Run, error)
	DefaultBranch(context.Context, github.Repository) (string, error)
	Jobs(context.Context, github.Repository, int64) ([]github.Job, error)
	HeadCommitMessage(context.Context, github.PullRequest) (string, error)
	Checks(context.Context, github.PullRequest) (github.CheckSnapshot, error)
	Requirements(context.Context, github.PullRequest) github.Requirements
	Workflows(context.Context, github.Repository, string) ([]github.WorkflowFile, error)
}

type report struct {
	Repository   string        `json:"repository"`
	PullRequest  int           `json:"pull_request"`
	URL          string        `json:"url"`
	State        string        `json:"state"`
	BaseBranch   string        `json:"base_branch"`
	HeadSHA      string        `json:"head_sha"`
	Workflow     string        `json:"workflow"`
	Activity     string        `json:"activity"`
	Outcome      string        `json:"outcome"`
	RunLookup    string        `json:"run_lookup"`
	ObservedRuns []observedRun `json:"observed_runs"`
	Triggers     []trigger     `json:"triggers"`
	Check        *checkResult  `json:"check,omitempty"`
	Warnings     []string      `json:"warnings,omitempty"`
}

type observedRun struct {
	ID          int64  `json:"id"`
	Event       string `json:"event"`
	Status      string `json:"status"`
	Conclusion  string `json:"conclusion,omitempty"`
	URL         string `json:"url,omitempty"`
	Association string `json:"association"`
}

type trigger struct {
	Event       string `json:"event"`
	WorkflowSHA string `json:"workflow_sha,omitempty"`
	workflow.Result
	Next string `json:"next,omitempty"`
}

type checkResult struct {
	Name       string   `json:"name"`
	RunID      int64    `json:"run_id,omitempty"`
	State      string   `json:"state"`
	Detail     string   `json:"detail"`
	JobNames   []string `json:"job_names,omitempty"`
	Status     string   `json:"status,omitempty"`
	Conclusion string   `json:"conclusion,omitempty"`
	URL        string   `json:"url,omitempty"`
}

func diagnose(ctx context.Context, source githubSource, opts options) (report, error) {
	pr, err := source.PullRequest(ctx, opts.pr, opts.repo)
	if err != nil {
		return report{}, err
	}
	result := report{
		Repository:   pr.Repository.String(),
		PullRequest:  pr.Number,
		URL:          pr.URL,
		State:        pr.State,
		BaseBranch:   pr.BaseRef,
		HeadSHA:      pr.HeadSHA,
		Workflow:     opts.workflow,
		Activity:     opts.activity,
		ObservedRuns: []observedRun{},
		Triggers:     []trigger{},
	}

	runs, lookup, warnings := readRuns(ctx, source, pr, opts.event)
	result.RunLookup, result.Warnings = lookup, warnings
	result.ObservedRuns = associateRuns(pr, opts, runs)
	if opts.check != "" {
		result.Check = checkJobs(ctx, source, pr.Repository, result.ObservedRuns, opts.check)
	}

	if pr.State != "open" {
		result.Warnings = append(result.Warnings, "Trigger modeling uses an open PR's current test merge commit. This PR is closed.")
	} else {
		model := triggerModel{source: source, pr: pr, opts: opts}
		for _, event := range eventsToModel(opts.event) {
			result.Triggers = append(result.Triggers, model.evaluate(ctx, event))
		}
		result.Warnings = append(result.Warnings, model.warnings...)
	}
	result.Outcome = outcome(result)
	return result, nil
}

func readRuns(ctx context.Context, source githubSource, pr github.PullRequest, event string) ([]github.Run, string, []string) {
	runs, headErr := source.Runs(ctx, pr)
	lookup := "complete"
	var warnings []string
	if headErr != nil {
		lookup = "unavailable"
		warnings = append(warnings, fmt.Sprintf("Could not read workflow runs for the PR head: %v", headErr))
	}
	if event == pullRequest {
		return runs, lookup, warnings
	}
	targetRuns, err := source.TargetRuns(ctx, pr)
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("Could not look up pull_request_target runs by branch: %v", err))
	}
	if (headErr == nil) != (err == nil) {
		lookup = "partial"
	}
	return append(runs, targetRuns...), lookup, warnings
}

func eventsToModel(event string) []string {
	if event == "auto" {
		return []string{pullRequest, pullRequestTarget}
	}
	return []string{event}
}

func associateRuns(pr github.PullRequest, opts options, runs []github.Run) []observedRun {
	slices.SortStableFunc(runs, func(left, right github.Run) int {
		if order := right.CreatedAt.Compare(left.CreatedAt); order != 0 {
			return order
		}
		return cmp.Compare(right.ID, left.ID)
	})
	observed := []observedRun{}
	positions := make(map[int64]int)
	events := eventsToModel(opts.event)
	for _, run := range runs {
		if !slices.Contains(events, run.Event) ||
			!(run.Path == opts.workflow || strings.HasPrefix(run.Path, opts.workflow+"@")) {
			continue
		}
		var association string
		switch {
		case slices.Contains(run.PullRequests, pr.Number):
			headSHA := run.PullRequestHeads[pr.Number]
			if headSHA == "" {
				headSHA = run.HeadSHA
			}
			if headSHA != pr.HeadSHA {
				continue
			}
			association = "pull_request"
		case len(run.PullRequests) == 0 && run.HeadSHA == pr.HeadSHA && run.HeadBranch == pr.HeadRef &&
			run.HeadRepository != "" && strings.EqualFold(run.HeadRepository, pr.HeadRepository):
			association = "same_head"
		default:
			continue
		}
		match := observedRun{
			ID: run.ID, Event: run.Event, Status: run.Status, Conclusion: run.Conclusion,
			URL: run.URL, Association: association,
		}
		if index, duplicate := positions[run.ID]; duplicate {
			if observed[index].Association == "same_head" && association == "pull_request" {
				observed[index] = match
			}
			continue
		}
		positions[run.ID] = len(observed)
		observed = append(observed, match)
	}
	return observed
}

func checkJobs(ctx context.Context, source githubSource, repository github.Repository, runs []observedRun, name string) *checkResult {
	result := &checkResult{Name: name, State: "unavailable", Detail: "Job lookup needs a confirmed run for this PR."}
	index := slices.IndexFunc(runs, func(run observedRun) bool { return run.Association == "pull_request" })
	if index == -1 {
		return result
	}
	run := runs[index]
	result.RunID = run.ID
	jobs, err := source.Jobs(ctx, repository, run.ID)
	if err != nil {
		result.Detail = fmt.Sprintf("Could not read jobs for the latest confirmed run: %v", err)
		return result
	}
	for _, job := range jobs {
		result.JobNames = append(result.JobNames, job.Name)
		if job.Name == name && result.State != "reported" {
			result.State = "reported"
			result.Detail = "This job name appears in the latest confirmed run."
			result.Status, result.Conclusion, result.URL = job.Status, job.Conclusion, job.URL
		}
	}
	slices.Sort(result.JobNames)
	result.JobNames = slices.Compact(result.JobNames)
	if result.State == "reported" {
		return result
	}
	if run.Status != "completed" {
		result.State = "awaiting_jobs"
		result.Detail = "The run is still active. GitHub may report more jobs as it progresses."
		return result
	}
	result.State = "not_reported"
	result.Detail = "No job with this exact name appears in the latest confirmed run. Compare the required check name in branch protection or rulesets with the job names below."
	return result
}

func outcome(result report) string {
	for _, run := range result.ObservedRuns {
		if run.Association == "pull_request" {
			return "run_observed"
		}
	}
	if len(result.ObservedRuns) > 0 {
		return "same_head_run"
	}
	if len(result.Triggers) == 0 {
		return "inconclusive"
	}
	for _, trigger := range result.Triggers {
		if trigger.Status == "matches" {
			return "trigger_matches"
		}
	}
	for _, trigger := range result.Triggers {
		if trigger.Status == "unknown" {
			return "inconclusive"
		}
	}
	return "trigger_would_skip"
}
