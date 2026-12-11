package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

func (report prReport) write(out io.Writer) error {
	var text strings.Builder
	report.writeHeadline(&text)
	fmt.Fprintf(&text, "Base %s | head %s | %s", oneLine(report.BaseBranch), shortSHA(report.HeadSHA), oneLine(report.State))
	if report.MergeState != "" {
		fmt.Fprintf(&text, " | merge state %s", statusLabel(report.MergeState))
	}
	fmt.Fprintln(&text)
	if report.CheckCommit == "merge" {
		fmt.Fprintf(&text, "Checks on the test merge commit %s\n", shortSHA(report.MergeSHA))
	}
	writeQueue(&text, report.Queue)

	counts := report.checkCounts()
	if len(report.Checks) == 0 {
		if report.ChecksComplete {
			fmt.Fprintln(&text, "GitHub returned no checks for this PR.")
		} else {
			fmt.Fprintln(&text, "No checks could be confirmed.")
		}
	} else {
		var summary []string
		for _, category := range []string{"missing", "fail", "pending", "pass", "unknown"} {
			if count := counts[category]; count > 0 {
				label := category
				switch category {
				case "fail":
					label = "failed"
				case "pass":
					label = "passed"
				}
				summary = append(summary, fmt.Sprintf("%d %s", count, label))
			}
		}
		fmt.Fprintln(&text, strings.Join(summary, ", "))
	}
	for _, check := range report.Checks {
		if check.Category == "pass" && report.CheckFilter == "" {
			continue
		}
		fmt.Fprintf(&text, "  %s  %s", statusLabel(check.State), oneLine(check.Name))
		var metadata []string
		if check.Required {
			metadata = append(metadata, "required")
		}
		if check.Workflow != "" {
			metadata = append(metadata, oneLine(check.Workflow))
		} else if check.App != "" {
			metadata = append(metadata, oneLine(check.App))
		} else if check.AppID > 0 {
			metadata = append(metadata, fmt.Sprintf("app %d", check.AppID))
		}
		if len(metadata) > 0 {
			fmt.Fprintf(&text, " [%s]", strings.Join(metadata, ", "))
		}
		fmt.Fprintln(&text)
		if check.Detail != "" {
			fmt.Fprintf(&text, "    %s\n", oneLine(check.Detail))
		}
		writeJobNote(&text, check.Job, "    ")
		if previous := check.Previous; previous != nil {
			location := "base branch"
			if previous.Source == "pull_request" {
				location = "earlier PR commit"
			}
			fmt.Fprintf(&text, "    Previous success on %s %s", location, shortSHA(previous.Commit))
			workflow := previous.Path
			if workflow == "" {
				workflow = previous.Workflow
			}
			if workflow != "" {
				fmt.Fprintf(&text, " [%s]", oneLine(workflow))
			}
			fmt.Fprintf(&text, "\n    %s\n", oneLine(previous.URL))
		}
		if check.URL != "" {
			fmt.Fprintf(&text, "    %s\n", oneLine(check.URL))
		}
		if run := check.DeploymentRun; run != nil {
			writePendingDeployments(&text, run.PendingDeployments, "    ")
		}
	}

	if len(report.Workflows) > 0 {
		fmt.Fprintf(&text, "\nWorkflows to inspect for %s\n", oneLine(report.Activity))
	}
	for _, candidate := range report.Workflows {
		fmt.Fprintf(&text, "  %s", oneLine(candidate.Path))
		if len(candidate.CheckNames) > 0 {
			fmt.Fprintf(&text, " [matching job names %s]", oneLine(strings.Join(candidate.CheckNames, ", ")))
		}
		if len(candidate.PreviousNames) > 0 {
			fmt.Fprintf(&text, " [previously reported %s]", oneLine(strings.Join(candidate.PreviousNames, ", ")))
		}
		fmt.Fprintln(&text)
		writeWorkflowState(&text, candidate.WorkflowState)
		if len(candidate.ObservedRuns) > 0 {
			run := candidate.ObservedRuns[0]
			association := "confirmed PR run"
			switch run.Association {
			case "same_head":
				association = "same-head candidate"
			case mergeGroup:
				association = "confirmed merge group run"
			}
			fmt.Fprintf(&text, "    %s %s (%s)\n", oneLine(run.Event), runState(run.Status, run.Conclusion), association)
			if run.URL != "" {
				fmt.Fprintf(&text, "      %s\n", oneLine(run.URL))
			}
			writePendingDeployments(&text, run.PendingDeployments, "      ")
		}
		for _, entry := range candidate.Triggers {
			writeTrigger(&text, candidate.Path, entry, "    ")
		}
	}

	report.writeWarnings(&text)
	_, err := io.WriteString(out, text.String())
	return err
}

func (report prReport) writeWarnings(text *strings.Builder) {
	for _, warning := range report.Warnings {
		fmt.Fprintf(text, "\n%s\n", oneLine(warning))
	}
}

func (report prReport) writeHeadline(text *strings.Builder) {
	fmt.Fprintf(text, "%s#%d  %s\n", oneLine(report.Repository), report.PullRequest, oneLine(report.Readiness.Summary))
	report.writeReadiness(text)
}

func (report prReport) writeReadiness(text *strings.Builder) {
	readiness := report.Readiness
	if readiness.Detail != "" {
		fmt.Fprintf(text, "  %s\n", oneLine(readiness.Detail))
	}
	for i, blocker := range readiness.Blockers {
		if i > 0 {
			fmt.Fprintf(text, "  %s\n", oneLine(blocker.Summary))
		}
		if blocker.Next != "" {
			fmt.Fprintf(text, "    %s\n", oneLine(blocker.Next))
		}
		if blocker.URL != "" {
			fmt.Fprintf(text, "    %s\n", oneLine(blocker.URL))
		}
		if run := blocker.DeploymentRun; run != nil && run.URL != "" && run.URL != blocker.URL {
			fmt.Fprintf(text, "    %s\n", oneLine(run.URL))
		}
		writeReviewDetails(text, blocker.Review)
		for _, thread := range blocker.ReviewThreads {
			if thread.URL != "" {
				fmt.Fprintf(text, "    %s\n", oneLine(thread.URL))
			}
		}
	}
	if readiness.State == "blocked" {
		writeReviewPolicy(text, report.ReviewPolicy)
	}
	if readiness.RequiredTotal > 0 && readiness.RequiredPassed == readiness.RequiredTotal &&
		report.ChecksComplete && report.RequirementsLookup == "complete" {
		if readiness.RequiredPassed == 1 {
			fmt.Fprintln(text, "  The required check passed.")
		} else {
			fmt.Fprintf(text, "  All %d required checks passed.\n", readiness.RequiredPassed)
		}
	}
}

func statusLabel(state string) string {
	if state == "" {
		return "unknown"
	}
	return oneLine(strings.ReplaceAll(state, "_", " "))
}

func writeQueue(text *strings.Builder, queue *github.QueueStatus) {
	if queue == nil {
		return
	}
	fmt.Fprint(text, "Merge queue")
	if queue.Position > 0 {
		fmt.Fprintf(text, " #%d", queue.Position)
	}
	fmt.Fprintf(text, " | %s", statusLabel(queue.State))
	if queue.HeadSHA != "" {
		fmt.Fprintf(text, " | group %s", shortSHA(queue.HeadSHA))
	}
	fmt.Fprintln(text)
}
