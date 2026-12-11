package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

func watchPR(ctx context.Context, source githubSource, opts options, out, stderr io.Writer) (int, error) {
	var previous *prReport
	reportedError := false
	var rateDelay time.Duration
	for ctx.Err() == nil {
		delay := opts.interval
		poll, cancel := context.WithTimeout(ctx, reportTimeout)
		pr, report, err := observePR(poll, source, opts)
		if err != nil {
			cancel()
			if ctx.Err() != nil {
				break
			}
			backoff, retry := github.RetryDelay(err)
			if !retry {
				return 1, err
			}
			if backoff > 0 {
				rateDelay = max(backoff, min(2*rateDelay, 15*time.Minute))
				delay = max(delay, rateDelay)
			}
			if !reportedError {
				fmt.Fprintf(stderr, "gh why-pending: refresh failed. Retrying. %s\n", oneLine(err.Error()))
				reportedError = true
			}
		} else {
			// Pin the selected PR even if the checked-out branch changes.
			opts.pr, opts.repo = strconv.Itoa(report.PullRequest), report.Repository
			reportedError = false
			rateDelay = 0
			if previous == nil || !sameWatchState(*previous, report) {
				if opts.json || slices.ContainsFunc(report.Readiness.Blockers, func(blocker mergeBlocker) bool {
					return blocker.Code == "required_check_failed" || blocker.Code == "required_check_missing"
				}) {
					report.explain(poll, source, pr, opts)
				} else {
					report.explainReviews(poll, source, pr)
				}
				if ctx.Err() != nil {
					cancel()
					break
				}
				err = writeWatchUpdate(out, opts, report, previous != nil)
				if err != nil {
					cancel()
					return 1, fmt.Errorf("write report: %w", err)
				}
				previous = &report
			}
			cancel()
			switch report.Readiness.State {
			case "ready", "merged", "closed":
				if opts.exitCode {
					return report.Readiness.exitCode(), nil
				}
				return 0, nil
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	return 130, nil
}

func writeWatchUpdate(out io.Writer, opts options, report prReport, subsequent bool) error {
	if opts.json {
		return writeDiagnosis(out, opts, report)
	}
	var text strings.Builder
	if subsequent {
		text.WriteByte('\n')
	}
	report.writeHeadline(&text)
	writeQueue(&text, report.Queue)
	report.writeWarnings(&text)
	_, err := io.WriteString(out, text.String())
	return err
}

func sameWatchState(previous, current prReport) bool {
	a, b := previous.Readiness, current.Readiness
	if a.State != b.State || a.Reason != b.Reason || !sameQueueStatus(previous.Queue, current.Queue) ||
		previous.ChecksComplete != current.ChecksComplete || previous.RequirementsLookup != current.RequirementsLookup {
		return false
	}
	return slices.EqualFunc(a.Blockers, b.Blockers, func(x, y mergeBlocker) bool {
		return x.Code == y.Code && x.Check == y.Check && x.CheckKind == y.CheckKind &&
			x.CheckState == y.CheckState && x.AppID == y.AppID
	})
}

func sameQueueStatus(a, b *github.QueueStatus) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
