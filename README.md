<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./assets/readme-hero-dark.png">
    <img src="./assets/readme-hero-light.png" alt="gh why-pending — Find the rule behind a missing PR check." width="1440">
  </picture>
</p>

<p align="center">
  Diagnose GitHub Actions <strong>“Expected — Waiting for status to be reported”</strong> on a pull request.
</p>

<p align="center">
  <a href="https://github.com/nimalekyt-bit/gh-why-pending/releases/latest"><img src="https://img.shields.io/github/v/release/nimalekyt-bit/gh-why-pending?style=flat-square&amp;color=157D69" alt="Latest release"></a>
  <a href="https://github.com/nimalekyt-bit/gh-why-pending/actions/workflows/ci.yml"><img src="https://github.com/nimalekyt-bit/gh-why-pending/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI status"></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-496074?style=flat-square" alt="MIT license"></a>
</p>

<p align="center">
  <a href="#install">Install</a> · <a href="#demo">Demo</a> · <a href="#usage">Usage</a> · <a href="#how-it-works">How it works</a>
</p>

## Install

Sign in to the [GitHub CLI](https://cli.github.com/) with `gh auth login`. Prebuilt releases cover Linux, macOS, and Windows on x86-64 and ARM64.

```sh
gh extension install nimalekyt-bit/gh-why-pending
```

Then run it with a PR number and workflow filename.

```sh
gh why-pending 123 --workflow ci.yml
```

## Demo

![A terminal report for cli/cli PR 15293 points to the paths filter at lint.yml line 16. The changed file did not match the filter, and GitHub returned no matching PR-event run.](./assets/readme-demo.png)

This capture shows why `lint.yml` would skip a PR that changed a different workflow file. The report gives the exact line to inspect and a next step if the check is required. [Public PR used in the demo](https://github.com/cli/cli/pull/15293)

<details>
<summary>Copy the command and view the text output</summary>

```sh
gh why-pending 15293 -R cli/cli -w lint.yml --event pull_request
```

```text
cli/cli#15293  .github/workflows/lint.yml
Base trunk | head b0c7667e97d8
The current trigger model would skip this activity.
GitHub returned zero matching PR-event runs for this workflow and head.

Current trigger model for synchronize
  pull_request — skipped
    .github/workflows/lint.yml:16  None of the changed files match on.pull_request.paths ("**.go", "go.mod", "go.sum", ".github/golangci-lint-version", 4 more). The PR changes ".github/workflows/record-bug-fixer-outcomes.yml".
    Next: For a required check, let its workflow start for every PR that needs the check. Put optional work behind job-level conditions.
```

</details>

## Usage

A PR number resolves against the current repository. Omit it to use the PR for the current branch, or pass a URL to run from any directory. Find the workflow filename with `gh workflow list --json name,path`.

```sh
# Diagnose a PR from outside its checkout
gh why-pending https://github.com/OWNER/REPO/pull/123 --workflow ci.yml

# Evaluate the activity that opened the PR
gh why-pending 123 -R OWNER/REPO -w ci.yml --event pull_request --activity opened

# Look for an exact job name in the latest confirmed run
gh why-pending -w ci.yml --check "unit tests"

# Export the report for a script
gh why-pending -w ci.yml --json > why-pending.json
```

## How it works

| What you're looking for | What the report shows |
| --- | --- |
| **Why a workflow would skip the PR** | The trigger decision, with a YAML line for activity, target-branch, and changed-path filters. The model also checks merge conflicts and documented commit skip instructions. |
| **Whether GitHub recorded a run** | GitHub's reported run status and link for the PR head. A same-head run without a confirmed PR association is marked as a candidate. |
| **Whether a job name appears** | With `--check`, the exact job name in the latest confirmed run. A completed run with a different job name can point to a stale required-check setting. |

The trigger model defaults to `synchronize` and evaluates the current revisions of an open PR on GitHub.com. It reads `pull_request` YAML from the PR's test merge commit and `pull_request_target` YAML from a pinned revision of the default branch. GitHub Enterprise Server hosts return run and job evidence.

<details>
<summary>Scope, JSON fields, and exit codes</summary>

The extension uses your existing `gh` authentication for read-only requests. Actions settings, fork approvals, merge-queue triggers, job-level expressions, external commit statuses, and historical event payloads can also affect a required check. The model reports uncertainty for incomplete diffs, ambiguous renames, and unavailable workflow revisions.

`--json` includes `outcome`, `observed_runs`, `triggers` with reason codes and line numbers, warnings, and optional job details. Exit code `0` means the command produced a report, including an inconclusive report. Exit code `1` means it could not produce a report. Exit code `2` indicates invalid usage.

</details>

[GitHub's troubleshooting guide for required status checks](https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/troubleshooting-required-status-checks)

## Development

Use Go 1.26 or newer. The tests use local fixtures and a simulated GitHub CLI.

```sh
go test ./...
go vet ./...
go run . --help
```

Include a minimal trigger example and the relevant YAML line when reporting a filter mismatch. Use a public example or redact private paths and repository details.
