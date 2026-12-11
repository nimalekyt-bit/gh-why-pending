package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
	"github.com/nimalekyt-bit/gh-why-pending/internal/workflow"
)

type triggerModel struct {
	source   githubSource
	pr       github.PullRequest
	opts     options
	groupSHA string
	files    github.FileList
	readDiff bool
	readHead bool
	marker   string
	warnings []string
}

func (m *triggerModel) revision(ctx context.Context, event string) trigger {
	entry := trigger{Event: event}
	if !strings.EqualFold(m.pr.Repository.Host, "github.com") {
		return entry.unknown("unsupported_host",
			"The trigger model follows GitHub.com behavior. Other hosts can apply different rules.", "")
	}
	if event == mergeGroup {
		if m.groupSHA == "" {
			return entry.unknown("merge_group_unavailable", "GitHub did not supply an active merge group commit for this PR.", "")
		}
		entry.WorkflowSHA = m.groupSHA
		return entry
	}
	if event == pullRequest && m.pr.Mergeable != nil && !*m.pr.Mergeable {
		entry.Result = workflow.Result{
			Status: "skipped", Reason: "merge_conflict",
			Detail: "GitHub does not trigger pull_request workflows while the PR has merge conflicts.",
		}
		entry.Next = "Resolve the merge conflicts and check the new head commit."
		return entry
	}

	if event == pullRequest {
		if m.pr.Mergeable == nil || m.pr.MergeSHA == "" {
			return entry.unknown("merge_commit_unavailable",
				"GitHub has not supplied a usable test merge commit yet.", "Wait for the PR's mergeability to finish computing and try again.")
		}
		entry.WorkflowSHA = m.pr.MergeSHA
	} else {
		var err error
		entry.WorkflowSHA, err = m.source.DefaultBranch(ctx, m.pr.Repository)
		if err != nil {
			return entry.unknown("default_branch_unavailable",
				fmt.Sprintf("Could not resolve the base repository's default branch: %v", err), "")
		}
	}
	return entry
}

func (m *triggerModel) evaluate(ctx context.Context, event string) trigger {
	entry := m.revision(ctx, event)
	if entry.WorkflowSHA == "" {
		return entry
	}
	data, err := m.source.Workflow(ctx, m.pr.Repository, m.opts.workflow, entry.WorkflowSHA)
	if errors.Is(err, github.ErrNotFound) {
		return entry.unknown("workflow_not_found", "GitHub did not return this workflow file at the evaluated revision.",
			"Verify the file name and repository contents access. List filenames with 'gh workflow list --json name,path'.")
	}
	if err != nil {
		return entry.unknown("workflow_unavailable", fmt.Sprintf("Could not read this workflow at the evaluated revision: %v", err), "")
	}
	return m.evaluateYAML(ctx, entry, data)
}

func (m *triggerModel) evaluateYAML(ctx context.Context, entry trigger, data []byte) trigger {
	input := workflow.Input{
		Event: entry.Event, Activity: m.opts.activity, BaseBranch: m.pr.BaseRef,
		ChangedFiles: m.pr.ChangedFiles, Commits: m.pr.Commits,
		FilesComplete: m.pr.ChangedFiles == 0,
	}
	result, err := workflow.Evaluate(data, input)
	entry.Result = result
	if err == nil && entry.Reason == "path_data_incomplete" {
		m.loadFiles(ctx)
		input.FilesComplete = m.files.Complete
		for _, file := range m.files.Files {
			input.Files = append(input.Files, workflow.File{Path: file.Path, PreviousPath: file.PreviousPath})
		}
		entry.Result, err = workflow.Evaluate(data, input)
	}
	if err != nil {
		return entry.unknown("invalid_workflow", fmt.Sprintf("Could not evaluate the workflow YAML: %v", err),
			"Check the workflow's on configuration and the Actions filter syntax.")
	}
	if entry.Status == "matches" && entry.Event == pullRequest {
		if marker := m.headSkipInstruction(ctx); marker != "" {
			entry.Result = workflow.Result{
				Status: "skipped", Reason: "commit_skip_instruction",
				Detail: fmt.Sprintf("The PR's HEAD commit contains the Actions skip instruction %q.", marker),
			}
			entry.Next = "If checks should run, push a new commit without a skip instruction."
			return entry
		}
	}
	entry.Next = triggerAdvice(entry.Reason)
	if entry.Event == mergeGroup && entry.Reason == "event_not_configured" {
		entry.Next = "Add a merge_group trigger for required checks that must run in the merge queue."
	}
	return entry
}

func (m *triggerModel) headSkipInstruction(ctx context.Context) string {
	if !m.readHead {
		m.readHead = true
		message, err := m.source.HeadCommitMessage(ctx, m.pr)
		if err != nil {
			m.warnings = append(m.warnings, fmt.Sprintf("Could not check the HEAD commit for Actions skip instructions: %v", err))
		} else {
			m.marker = skipInstruction(message)
		}
	}
	return m.marker
}

func (entry trigger) unknown(reason, detail, next string) trigger {
	entry.Result = workflow.Result{Status: "unknown", Reason: reason, Detail: detail}
	entry.Next = next
	return entry
}

func (m *triggerModel) loadFiles(ctx context.Context) {
	if m.readDiff {
		return
	}
	m.readDiff = true
	files, err := m.source.Files(ctx, m.pr)
	if err != nil {
		m.warnings = append(m.warnings, fmt.Sprintf("Could not read the PR's changed files: %v", err))
		return
	}
	if !files.Complete {
		return
	}
	// The PR files endpoint follows the live PR rather than accepting a pinned commit.
	current, err := m.source.PullRequest(ctx, strconv.Itoa(m.pr.Number), m.pr.Repository.QualifiedName())
	if err != nil || current.HeadSHA != m.pr.HeadSHA || current.BaseSHA != m.pr.BaseSHA || current.State != m.pr.State {
		m.warnings = append(m.warnings, "Could not confirm that the PR stayed on the same commits while reading its files. Try the command again.")
		return
	}
	m.files = files
}

func skipInstruction(message string) string {
	for _, marker := range []string{"[skip ci]", "[ci skip]", "[no ci]", "[skip actions]", "[actions skip]"} {
		if strings.Contains(message, marker) {
			return marker
		}
	}
	message = strings.TrimRight(strings.ReplaceAll(message, "\r\n", "\n"), "\n")
	if separator := strings.LastIndex(message, "\n\n\n"); separator >= 0 {
		trailers := message[separator+3:]
		last := trailers[strings.LastIndex(trailers, "\n")+1:]
		key, value, ok := strings.Cut(last, ":")
		if ok && key == "skip-checks" && strings.TrimSpace(value) == "true" {
			return "skip-checks: true"
		}
	}
	return ""
}

func triggerAdvice(reason string) string {
	switch reason {
	case "branch_filtered", "path_filtered":
		return "For a required check, let its workflow start for every PR that needs the check. Put optional work behind job-level conditions."
	case "activity_filtered":
		return "Check the event's types list. For an opening event, try --activity opened."
	case "event_not_configured":
		return "Check which event is meant to report the required check on this PR."
	default:
		return ""
	}
}
