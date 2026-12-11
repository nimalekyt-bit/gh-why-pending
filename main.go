package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
	"github.com/spf13/pflag"
)

var version = "dev"

const (
	pullRequest       = "pull_request"
	pullRequestTarget = "pull_request_target"
	mergeGroup        = "merge_group"
	checksRequested   = "checks_requested"
	workflowDirectory = ".github/workflows/"
	reportTimeout     = 90 * time.Second
)

var activityName = regexp.MustCompile("^[a-z][a-z_]*$")

type options struct {
	pr       string
	repo     string
	workflow string
	event    string
	activity string
	check    string
	json     bool
	watch    bool
	interval time.Duration
	timeout  time.Duration
	exitCode bool
	version  bool
	help     bool
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := runCLI(ctx, github.NewClient(), os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func runCLI(ctx context.Context, source githubSource, args []string, stdout, stderr io.Writer) int {
	opts, flags, err := parseOptions(args)
	if err != nil {
		fmt.Fprintf(stderr, "gh why-pending: %v\nSee 'gh why-pending --help'.\n", err)
		return 2
	}
	if opts.help {
		printHelp(stdout, flags)
		return 0
	}
	if opts.version {
		fmt.Fprintln(stdout, version)
		return 0
	}
	if opts.watch {
		code, err := watchPR(ctx, source, opts, stdout, stderr)
		if err != nil {
			fmt.Fprintf(stderr, "gh why-pending: %v\n", err)
		}
		return code
	}

	ctx, cancel := context.WithTimeout(ctx, reportTimeout)
	defer cancel()
	exitCode := 0
	var result interface{ write(io.Writer) error }
	if opts.workflow == "" {
		diagnosis, diagnoseErr := diagnosePR(ctx, source, opts)
		result, err = diagnosis, diagnoseErr
		if opts.exitCode {
			exitCode = diagnosis.Readiness.exitCode()
		}
	} else {
		result, err = diagnose(ctx, source, opts)
	}
	if err != nil {
		fmt.Fprintf(stderr, "gh why-pending: %v\n", err)
		return 1
	}
	if err := writeDiagnosis(stdout, opts, result); err != nil {
		fmt.Fprintf(stderr, "gh why-pending: write report: %v\n", err)
		return 1
	}
	return exitCode
}

func writeDiagnosis(out io.Writer, opts options, result interface{ write(io.Writer) error }) error {
	if !opts.json {
		return result.write(out)
	}
	encoder := json.NewEncoder(out)
	if !opts.watch {
		encoder.SetIndent("", "  ")
	}
	encoder.SetEscapeHTML(false)
	return encoder.Encode(result)
}

func parseOptions(args []string) (options, *pflag.FlagSet, error) {
	var opts options
	flags := pflag.NewFlagSet("gh why-pending", pflag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.SortFlags = false
	flags.StringVarP(&opts.workflow, "workflow", "w", "", "Focus on a workflow filename or .github/workflows/ path")
	flags.StringVarP(&opts.repo, "repo", "R", "", "GitHub repository in [HOST/]OWNER/REPO format")
	flags.StringVar(&opts.event, "event", "auto", "Event to model: auto, pull_request, pull_request_target, or merge_group")
	flags.StringVar(&opts.activity, "activity", "synchronize", "Activity to model (checks_requested by default for merge_group)")
	flags.StringVar(&opts.check, "check", "", "Focus on a check name, or an exact job name with --workflow")
	flags.BoolVar(&opts.json, "json", false, "Print a JSON report")
	flags.BoolVar(&opts.watch, "watch", false, "Report changes to merge readiness until the PR is ready or closed")
	flags.DurationVar(&opts.interval, "interval", 15*time.Second, "Time between polls with --watch")
	flags.DurationVar(&opts.timeout, "timeout", 0, "Maximum total time to wait with --watch")
	flags.BoolVar(&opts.exitCode, "exit-code", false, "Exit 3 if the PR is blocked or waiting, and 4 if readiness is unknown")
	flags.BoolVar(&opts.version, "version", false, "Print the version")
	flags.BoolVarP(&opts.help, "help", "h", false, "Show help")
	if err := flags.Parse(args); err != nil {
		return opts, flags, err
	}
	if opts.help || opts.version {
		return opts, flags, nil
	}
	if flags.NArg() > 1 {
		return opts, flags, fmt.Errorf("expected at most one pull request number, URL, or branch")
	}
	if flags.NArg() == 1 {
		opts.pr = flags.Arg(0)
	}
	if flags.Changed("workflow") {
		var err error
		opts.workflow, err = workflowPath(opts.workflow)
		if err != nil {
			return opts, flags, err
		}
	}
	if opts.event != "auto" && opts.event != pullRequest && opts.event != pullRequestTarget && opts.event != mergeGroup {
		return opts, flags, fmt.Errorf("--event must be auto, pull_request, pull_request_target, or merge_group")
	}
	if opts.event == mergeGroup && !flags.Changed("activity") {
		opts.activity = checksRequested
	}
	if !activityName.MatchString(opts.activity) {
		return opts, flags, fmt.Errorf("--activity must be a GitHub pull request activity such as opened or synchronize")
	}
	if flags.Changed("check") && strings.TrimSpace(opts.check) == "" {
		return opts, flags, fmt.Errorf("--check requires a check or job name")
	}
	if opts.workflow != "" && (opts.watch || opts.exitCode) {
		return opts, flags, fmt.Errorf("--watch and --exit-code use the PR overview; omit --workflow")
	}
	if flags.Changed("interval") && (!opts.watch || opts.interval <= 0) {
		return opts, flags, fmt.Errorf("--interval requires --watch and a positive duration")
	}
	if flags.Changed("timeout") && (!opts.watch || opts.timeout <= 0) {
		return opts, flags, fmt.Errorf("--timeout requires --watch and a positive duration")
	}
	return opts, flags, nil
}

func workflowPath(value string) (string, error) {
	filename := strings.TrimPrefix(value, workflowDirectory)
	ext := path.Ext(filename)
	if (ext != ".yml" && ext != ".yaml") || len(filename) == len(ext) ||
		strings.ContainsAny(filename, "/\\") || strings.IndexFunc(filename, unicode.IsControl) >= 0 {
		return "", fmt.Errorf("--workflow must name a .yml or .yaml file in %s", workflowDirectory)
	}
	return workflowDirectory + filename, nil
}

func printHelp(out io.Writer, flags *pflag.FlagSet) {
	fmt.Fprintln(out, "Explain what is blocking a GitHub pull request from merging.")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Usage: gh why-pending [<number> | <url> | <branch>] [flags]")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "With no pull request argument, use the pull request for the current branch.")
	fmt.Fprintln(out, "Use --workflow to inspect one file's triggers and runs.")
	fmt.Fprintln(out)
	fmt.Fprint(out, flags.FlagUsages())
	fmt.Fprintln(out, "\nExamples:")
	fmt.Fprintln(out, "  gh why-pending 123")
	fmt.Fprintln(out, "  gh why-pending feature/name -R OWNER/REPO")
	fmt.Fprintln(out, "  gh why-pending 123 --check 'unit tests'")
	fmt.Fprintln(out, "  gh why-pending 123 --workflow ci.yml")
	fmt.Fprintln(out, "  gh why-pending 123 --watch --interval 10s --timeout 10m")
	fmt.Fprintln(out, "  gh why-pending https://github.com/OWNER/REPO/pull/123 --json")
}
