package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

var errWatchTimeout = errors.New("watch deadline expired")

func watchPR(ctx context.Context, source githubSource, opts options, out, stderr io.Writer) (int, error) {
	if opts.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, opts.timeout, errWatchTimeout)
		defer cancel()
	}
	observer := watchObserver{githubSource: source}
	var previous *prReport
	reportedError := false
	var rateDelay time.Duration
	for ctx.Err() == nil {
		delay := opts.interval
		var retryAfter time.Duration
		poll, cancel := context.WithTimeout(ctx, reportTimeout)
		pr, report, err := observer.observe(poll, opts)
		if err != nil {
			cancel()
			if ctx.Err() != nil {
				break
			}
			backoff, retry := github.RetryDelay(err)
			if !retry {
				return 1, err
			}
			retryAfter = backoff
			if !reportedError {
				fmt.Fprintf(stderr, "gh why-pending: refresh failed. Retrying. %s\n", oneLine(err.Error()))
				reportedError = true
			}
		} else {
			// Pin the selected PR even if the checked-out branch changes.
			opts.pr, opts.repo = strconv.Itoa(pr.Number), pr.Repository.QualifiedName()
			reportedError = false
			retryAfter = report.retryAfter
			if retryAfter == 0 {
				rateDelay = 0
			}
			if previous == nil || !sameWatchState(*previous, report) {
				if opts.json || slices.ContainsFunc(report.Readiness.Blockers, func(blocker mergeBlocker) bool {
					return blocker.Code == "required_check_failed" || blocker.Code == "required_check_missing" ||
						blocker.Code == "required_check_pending" && blocker.CheckState == "waiting"
				}) {
					report.explain(poll, source, pr, opts)
				} else if report.retryAfter == 0 {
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
		if retryAfter > 0 {
			rateDelay = max(retryAfter, min(2*rateDelay, 15*time.Minute))
			delay = max(delay, rateDelay)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	if errors.Is(context.Cause(ctx), errWatchTimeout) {
		return 124, fmt.Errorf("watch timed out after %s", opts.timeout)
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
	fmt.Fprintf(&text, "  Head %s", shortSHA(report.HeadSHA))
	if report.CheckCommit == "merge" {
		fmt.Fprintf(&text, " | test merge %s", shortSHA(report.MergeSHA))
	}
	fmt.Fprintln(&text)
	writeQueue(&text, report.Queue)
	report.writeWarnings(&text)
	_, err := io.WriteString(out, text.String())
	return err
}

func sameWatchState(previous, current prReport) bool {
	a, b := previous.Readiness, current.Readiness
	if a.State != b.State || a.Reason != b.Reason || !sameQueueStatus(previous.Queue, current.Queue) ||
		previous.HeadSHA != current.HeadSHA || previous.CheckCommit != current.CheckCommit ||
		current.CheckCommit == "merge" && previous.MergeSHA != current.MergeSHA ||
		(previous.retryAfter > 0) != (current.retryAfter > 0) ||
		previous.ReviewPolicy != current.ReviewPolicy ||
		previous.ChecksComplete != current.ChecksComplete || previous.RequirementsLookup != current.RequirementsLookup {
		return false
	}
	return slices.EqualFunc(a.Blockers, b.Blockers, func(x, y mergeBlocker) bool {
		return x.Code == y.Code && x.Check == y.Check && x.CheckKind == y.CheckKind &&
			x.CheckState == y.CheckState && x.AppID == y.AppID && x.URL == y.URL &&
			slices.Equal(x.ReviewThreads, y.ReviewThreads)
	})
}

func sameQueueStatus(a, b *github.QueueStatus) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
