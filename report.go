package main

import (
	"fmt"
	"io"
	"strings"
	"unicode"
)

func (report report) write(out io.Writer) error {
	var text strings.Builder
	fmt.Fprintf(&text, "%s#%d  %s\n", oneLine(report.Repository), report.PullRequest, oneLine(report.Workflow))
	fmt.Fprintf(&text, "Base %s | head %s\n", oneLine(report.BaseBranch), shortSHA(report.HeadSHA))
	writeQueue(&text, report.Queue)
	if report.Outcome == "run_observed" && report.Queue != nil {
		fmt.Fprintln(&text, "GitHub recorded a run for this workflow and merge group commit.")
	} else {
		fmt.Fprintln(&text, summary(report.Outcome))
	}
	if report.WorkflowState == "active" {
		fmt.Fprintln(&text, "GitHub Actions currently reports this workflow as active.")
	} else {
		writeWorkflowState(&text, report.WorkflowState)
	}

	if len(report.ObservedRuns) > 0 {
		fmt.Fprintln(&text, "\nObserved runs")
		const displayedRuns = 5
		for _, run := range report.ObservedRuns[:min(len(report.ObservedRuns), displayedRuns)] {
			association := "PR confirmed"
			switch run.Association {
			case "same_head":
				association = "same head only"
			case mergeGroup:
				association = "merge group confirmed"
			}
			fmt.Fprintf(&text, "  %s %s (%s)\n", oneLine(run.Event), runState(run.Status, run.Conclusion), association)
			if run.URL != "" {
				fmt.Fprintf(&text, "    %s\n", oneLine(run.URL))
			}
			writePendingDeployments(&text, run.PendingDeployments, "    ")
		}
		if len(report.ObservedRuns) > displayedRuns {
			fmt.Fprintf(&text, "  %d more in --json.\n", len(report.ObservedRuns)-displayedRuns)
		}
	} else if report.RunLookup == "complete" && report.State == "open" {
		if report.Queue != nil {
			fmt.Fprintln(&text, "GitHub returned zero matching merge group runs for this workflow and commit.")
		} else {
			fmt.Fprintln(&text, "GitHub returned zero matching PR-event runs for this workflow and head.")
		}
	}

	if len(report.Triggers) > 0 {
		fmt.Fprintf(&text, "\nCurrent trigger model for %s\n", oneLine(report.Activity))
		for _, trigger := range report.Triggers {
			writeTrigger(&text, report.Workflow, trigger, "  ")
		}
	}

	if check := report.Check; check != nil {
		fmt.Fprintf(&text, "\nJob %q\n  %s\n", oneLine(check.Name), oneLine(check.Detail))
		if check.Status != "" {
			fmt.Fprintf(&text, "  %s\n", runState(check.Status, check.Conclusion))
		}
		writeJobNote(&text, check.Job, "  ")
		if check.URL != "" {
			fmt.Fprintf(&text, "  %s\n", oneLine(check.URL))
		}
		if check.State != "reported" && len(check.JobNames) > 0 {
			const displayedJobs = 8
			count := min(len(check.JobNames), displayedJobs)
			names := make([]string, 0, count)
			for _, name := range check.JobNames[:count] {
				names = append(names, fmt.Sprintf("%q", oneLine(name)))
			}
			fmt.Fprintf(&text, "  Jobs: %s\n", strings.Join(names, ", "))
			if len(check.JobNames) > displayedJobs {
				fmt.Fprintf(&text, "  %d more in --json.\n", len(check.JobNames)-displayedJobs)
			}
		}
	}
	if len(report.Warnings) > 0 {
		fmt.Fprintln(&text)
		for _, warning := range report.Warnings {
			fmt.Fprintf(&text, "Note: %s\n", oneLine(warning))
		}
	}
	_, err := io.WriteString(out, text.String())
	return err
}

func writeTrigger(text *strings.Builder, path string, entry trigger, indent string) {
	fmt.Fprintf(text, "%s%s — %s\n", indent, oneLine(entry.Event), statusLabel(entry.Status))
	fmt.Fprintf(text, "%s  ", indent)
	if entry.Line > 0 {
		fmt.Fprintf(text, "%s:%d  ", oneLine(path), entry.Line)
	}
	fmt.Fprintln(text, oneLine(entry.Detail))
	if entry.Next != "" {
		fmt.Fprintf(text, "%s  Next: %s\n", indent, oneLine(entry.Next))
	}
}

func summary(outcome string) string {
	switch outcome {
	case "run_observed":
		return "GitHub recorded a run for this PR and head commit."
	case "same_head_run":
		return "GitHub recorded a run for the same head. Its PR association is unverified."
	case "trigger_would_skip":
		return "The current trigger model would skip this activity."
	case "trigger_matches":
		return "The current workflow trigger matches this activity. Check Actions settings or approval if a run is still missing."
	default:
		return "The available data is insufficient to explain the workflow."
	}
}

func runState(status, conclusion string) string {
	if conclusion == "" {
		return oneLine(status)
	}
	return oneLine(status) + " / " + oneLine(conclusion)
}

func shortSHA(sha string) string {
	return oneLine(sha[:min(len(sha), 12)])
}

func oneLine(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, value)
}
