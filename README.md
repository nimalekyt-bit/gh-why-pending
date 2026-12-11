<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./assets/readme-hero-dark.png">
    <img src="./assets/readme-hero-light.png" alt="gh why-pending — Find the rule behind a missing PR check." width="1440">
  </picture>
</p>

<p align="center">
  Diagnose missing, pending, and failed checks on a GitHub pull request.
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

Run it from a branch with an open PR, or pass a PR number or URL.

```sh
gh why-pending
gh why-pending 123
```

## Demo

![A terminal report for cli/cli PR 15293 points to the paths filter at lint.yml line 16. The changed file did not match the filter, and GitHub returned no matching PR-event run.](./assets/readme-demo.png)

On this public PR, looking up the `lint` check finds `lint.yml` and the path filter that would skip the PR. The screenshot shows the single-workflow report for the same filter. [Public PR used in the demo](https://github.com/cli/cli/pull/15293)

<details>
<summary>Copy the command and view the text output</summary>

```sh
gh why-pending 15293 -R cli/cli --check lint --event pull_request
```

```text
cli/cli#15293  PR checks
Base trunk | head b0c7667e97d8 | open | merge state blocked
1 missing
  not reported  lint

Workflows to inspect for synchronize
  .github/workflows/lint.yml [matching job names lint]
    pull_request — skipped
      .github/workflows/lint.yml:16  None of the changed files match on.pull_request.paths ("**.go", "go.mod", "go.sum", ".github/golangci-lint-version", 4 more). The PR changes ".github/workflows/record-bug-fixer-outcomes.yml".
      Next: For a required check, let its workflow start for every PR that needs the check. Put optional work behind job-level conditions.
```

</details>

## Usage

A PR number resolves against the current repository. Omit it to use the PR for the current branch, or pass a URL to run from any directory. The default report shows problem checks, their links, and totals including passing checks. Use `--workflow` when you want the trigger and run history for a specific file.

```sh
# Diagnose a PR from outside its checkout
gh why-pending https://github.com/OWNER/REPO/pull/123

# Look up a check by its name in GitHub
gh why-pending 123 -R OWNER/REPO --check "unit tests"

# See the failed step in a GitHub Actions check
gh why-pending 15293 -R cli/cli --check "integration-tests (windows-latest)"

# Inspect one workflow and evaluate the activity that opened the PR
gh why-pending 123 -R OWNER/REPO -w ci.yml --event pull_request --activity opened

# Inspect a workflow on the active merge group
gh why-pending 123 -R OWNER/REPO -w ci.yml --event merge_group

# Find an exact job name in the latest confirmed run of one workflow
gh why-pending -w ci.yml --check "unit tests"

# Export every check, including passing checks
gh why-pending --json > why-pending.json
```

## How it works

| What you're looking for | What the report shows |
| --- | --- |
| **Which checks need attention** | GitHub check runs and commit statuses, including external CI, with their state and links. The report uses the active merge group when available, the test merge commit when it reports statuses, or the PR head. |
| **Where an Actions job failed** | The run attempt, the first failed step that GitHub reported, and a link to the job. |
| **Which required checks are missing** | The extension checks the reported names and app sources against classic branch protection and active rulesets. It marks incomplete check data and uncertain app matches. |
| **Where a missing check passed before** | A matching successful Actions job from recent commits can identify the workflow that published the old check name. The report shows the earlier commit, workflow path, and job link when available. |
| **Why a workflow would skip the PR** | The extension looks for workflow jobs with matching names and shows trigger decisions with YAML lines for activity, target-branch, and changed-path filters. For `pull_request` it also checks merge conflicts and commit skip instructions. |
| **What the merge queue is waiting for** | Queue position and state, the active group commit, and the checks reported on that commit. For a missing check, the extension can flag a workflow without the `merge_group` trigger. |
| **Whether an Actions run exists** | Matching workflows and workflows selected with `--workflow` show run status and links. A same-head run with an unconfirmed PR association is marked as a candidate. |

Trigger modeling evaluates the current revisions of an open PR on GitHub.com. It reads `pull_request` YAML from the PR's test merge commit and `pull_request_target` YAML from a pinned revision of the default branch, with `synchronize` as the default activity. The overview uses `merge_group` and `checks_requested` for an active merge group. You can choose a specific event with `--workflow` and `--event`.

For missing checks, history searches up to five earlier commits in the PR and five commits from the base branch, with up to 100 check entries per commit. Job names inferred from matrices and reusable workflows are hints. Ruleset and check data on GitHub Enterprise Server depend on the server version and account permissions.

<details>
<summary>Scope, JSON fields, and exit codes</summary>

The extension uses your existing `gh` authentication for read-only requests. The report identifies the commit it checked and marks incomplete check or rule data. Actions settings, fork approvals, job-level expressions, and historical event payloads can also affect a required check. The trigger model reports uncertainty for incomplete diffs, ambiguous renames, and unavailable workflow revisions.

Without `--workflow`, `--json` includes `outcome`, `check_commit`, `checks_complete`, `requirements_lookup`, `checks`, optional workflow diagnoses, and warnings. Check entries can include `job.first_failed_step` and `previous_success`. An active queue appears under `merge_queue`. With `--workflow`, the report includes `observed_runs`, `triggers`, and optional job details.

Exit code `0` means the command produced a report, including an inconclusive report. Exit code `1` means it could not produce a report. Exit code `2` indicates invalid usage.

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
