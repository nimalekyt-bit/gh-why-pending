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

const githubActionsApp = 15368 // GitHub.com Actions integration ID

type workflowDiagnosis struct {
	Path          string        `json:"path"`
	WorkflowState string        `json:"workflow_state,omitempty"`
	CheckNames    []string      `json:"check_names,omitempty"`
	PreviousNames []string      `json:"previous_check_names,omitempty"`
	Triggers      []trigger     `json:"triggers"`
	ObservedRuns  []observedRun `json:"observed_runs,omitempty"`
}

func discoverWorkflows(ctx context.Context, model *triggerModel, names []string, history map[string]string) (
	[]workflowDiagnosis, []string, []string,
) {
	slices.Sort(names)
	names = slices.Compact(names)
	source, pr, opts := model.source, model.pr, model.opts
	candidates := make(map[string]*workflowDiagnosis)
	matched := make(map[string]bool)
	catalog := make(map[string][]github.WorkflowFile)
	var warnings []string
	for _, event := range eventsToModel(opts.event) {
		revision := model.revision(ctx, event)
		if revision.WorkflowSHA == "" {
			warnings = append(warnings, fmt.Sprintf("%s — %s", event, revision.Detail))
			continue
		}
		files, loaded := catalog[revision.WorkflowSHA]
		if !loaded {
			var err error
			files, err = source.Workflows(ctx, pr.Repository, revision.WorkflowSHA)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("Could not read all %s workflows: %v", event, err))
			}
			catalog[revision.WorkflowSHA] = files
		}
		for _, file := range files {
			var checkNames, previousNames []string
			if len(names) > 0 {
				jobs, err := workflow.ReadJobNames(file.Data)
				if err != nil {
					warnings = append(warnings, fmt.Sprintf("Could not read job names in %s: %v", file.Path, err))
				}
				for _, name := range names {
					if jobs.Matches(name) {
						checkNames = append(checkNames, name)
						matched[name] = true
					} else if history[name] == file.Path {
						previousNames = append(previousNames, name)
						matched[name] = true
					}
				}
				if len(checkNames) == 0 && len(previousNames) == 0 {
					continue
				}
			}
			entry := model.evaluateYAML(ctx, revision, file.Data)
			if len(names) == 0 && entry.Status == "not_configured" {
				continue
			}
			candidate := candidates[file.Path]
			if candidate == nil {
				candidate = &workflowDiagnosis{Path: file.Path}
				candidates[file.Path] = candidate
			}
			candidate.CheckNames = append(candidate.CheckNames, checkNames...)
			candidate.PreviousNames = append(candidate.PreviousNames, previousNames...)
			candidate.Triggers = append(candidate.Triggers, entry)
		}
	}

	var unmatched []string
	for _, name := range names {
		if path := history[name]; path != "" {
			candidate := candidates[path]
			if candidate == nil {
				candidate = &workflowDiagnosis{Path: path, Triggers: []trigger{}}
				candidates[path] = candidate
				warnings = append(warnings, fmt.Sprintf("GitHub did not return a current workflow definition for the historical path %s.", path))
			}
			if !slices.Contains(candidate.CheckNames, name) && !slices.Contains(candidate.PreviousNames, name) {
				candidate.PreviousNames = append(candidate.PreviousNames, name)
			}
			matched[name] = true
		}
		if !matched[name] {
			unmatched = append(unmatched, name)
		}
	}
	warnings = append(warnings, model.warnings...)
	if len(candidates) == 0 {
		return nil, unmatched, warnings
	}
	runs, _, runWarnings := readRuns(ctx, source, pr, opts.event, model.groupSHA)
	warnings = append(warnings, runWarnings...)
	result := make([]workflowDiagnosis, 0, len(candidates))
	for _, candidate := range candidates {
		slices.Sort(candidate.CheckNames)
		candidate.CheckNames = slices.Compact(candidate.CheckNames)
		slices.Sort(candidate.PreviousNames)
		candidate.PreviousNames = slices.Compact(candidate.PreviousNames)
		opts.workflow = candidate.Path
		candidate.ObservedRuns = associateRuns(pr, opts, runs, model.groupSHA)
		result = append(result, *candidate)
	}
	slices.SortFunc(result, func(a, b workflowDiagnosis) int { return cmp.Compare(a.Path, b.Path) })
	if len(names) > 0 {
		for i := range result {
			candidate := &result[i]
			state, err := source.WorkflowState(ctx, pr.Repository, candidate.Path)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("Could not verify the current Actions state for %s: %v", candidate.Path, err))
				continue
			}
			candidate.WorkflowState = state
		}
	}
	return result, unmatched, warnings
}

func writeWorkflowState(text *strings.Builder, state string) {
	switch state {
	case "", "active":
		return
	case "deleted":
		fmt.Fprintln(text, "    GitHub Actions currently reports this workflow as deleted.")
		fmt.Fprintln(text, "    Check whether a replacement workflow should report this check.")
		return
	}
	disabled := disabledWorkflowReason(state)
	if disabled == "" {
		fmt.Fprintf(text, "    GitHub Actions currently reports state %q.\n", oneLine(state))
		return
	}
	fmt.Fprintf(text, "    GitHub Actions currently reports this workflow as %s.\n", disabled)
	fmt.Fprintln(text, "    If this workflow should run, a repository maintainer can re-enable it from the Actions page.")
}

func disabledWorkflowReason(state string) string {
	switch state {
	case "disabled_manually":
		return "manually disabled"
	case "disabled_inactivity":
		return "disabled for inactivity"
	case "disabled_fork":
		return "disabled in this fork"
	default:
		return ""
	}
}
