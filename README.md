# gh why-pending

Find what blocks a GitHub pull request from merging and see what to do next.

[![Latest release](https://img.shields.io/github/v/release/nimalekyt-bit/gh-why-pending?style=flat-square&color=157D69)](https://github.com/nimalekyt-bit/gh-why-pending/releases/latest)
[![CI status](https://github.com/nimalekyt-bit/gh-why-pending/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/nimalekyt-bit/gh-why-pending/actions/workflows/ci.yml)
[![MIT license](https://img.shields.io/badge/license-MIT-496074?style=flat-square)](./LICENSE)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./assets/readme-hero-dark.png">
  <img src="./assets/readme-hero-light.png" alt="A pull request blocked by requested changes even though all required checks passed." width="960">
</picture>

## Install

Install the [GitHub CLI](https://cli.github.com/) and sign in with `gh auth login`. Prebuilt releases cover Linux, macOS, and Windows on x86-64 and ARM64.

```sh
gh extension install nimalekyt-bit/gh-why-pending
```

## Demo

Try a public pull request from any directory.

```sh
gh why-pending https://github.com/cli/cli/pull/15293
```

On this PR, GitHub reports requested changes and all three required checks passed. [Public PR](https://github.com/cli/cli/pull/15293)

```text
cli/cli#15293  Changes requested in review
    Address the review feedback and request another review.
    Review requesting changes by @niik
      https://github.com/cli/cli/pull/15293#pullrequestreview-6278435392
  All 3 required checks passed.
```

<details>
<summary>Terminal preview</summary>

![Terminal capture of the public PR example above.](./assets/readme-demo.png)

</details>

This excerpt was captured with `v0.5.1`. In your own checkout, run `gh why-pending` to inspect the current branch's PR. From elsewhere, pass a URL or use `-R OWNER/REPO` with a PR number or branch.

To investigate a specific workflow, focus the report on its YAML file.

```sh
gh why-pending https://github.com/cli/cli/pull/15293 --workflow lint.yml --event pull_request
```

The report points to `.github/workflows/lint.yml:16`, where a `paths` filter excludes the files changed in this PR.

## Usage

A PR number or head branch resolves against the current repository or the repository passed with `-R`. Omit the selector to use the PR for the current branch, or pass a URL to run from any directory. The overview starts with merge readiness and the next action, followed by check details. Use `--workflow` for the trigger and run history of one file.

```sh
# Diagnose a PR from outside its checkout
gh why-pending https://github.com/OWNER/REPO/pull/123

# Find the PR for a head branch
gh why-pending feature/name -R OWNER/REPO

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

# Watch for readiness changes
gh why-pending 123 --watch --interval 10s --timeout 10m

# Use the PR's merge readiness as the shell exit status
gh why-pending 123 --json --exit-code
```

`--watch` prints the initial state and new updates when the blockers, PR revision, blocking job run, or queue entry change. It stops when the PR is ready to merge or enter the queue, merged, or closed. The default polling interval is 15 seconds. Use `--timeout 10m` to cap total watch time, including API retries. Watching reuses complete branch rules for up to 45 seconds and checks them again before reporting a ready PR. Combine it with `--json` for one JSON object per line. `--watch` and `--exit-code` apply to the PR overview.

## How it works

| What you're looking for | What the report shows |
| --- | --- |
| **What blocks the merge** | GitHub's merge state, draft and review status, merge conflicts, an out-of-date branch, and the checks required for this PR. When GitHub reports a block without details, the report points to the PR's merge box. |
| **Where to follow up on a review** | Direct links to reviews requesting changes and the people, teams, or bots GitHub lists as current review recipients. |
| **What the branch requires from reviewers** | Visible approval counts, code-owner and latest-push rules, and links to open conversations when branch policy requires them to be resolved. |
| **Which review rules apply** | Visible review requirements and links to unresolved review threads when branch rules require those threads to be resolved. |
| **Which checks need attention** | GitHub check runs and commit statuses, including external CI, with their state and links. The report uses the active merge group when available, the test merge commit when it reports statuses, or the PR head. |
| **Where an Actions job failed** | The run attempt, the first failed step that GitHub reported, and a link to the job. |
| **Which environment needs deployment approval** | Pending deployments on confirmed Actions runs, including the environment, whether your account can approve, and any wait timer GitHub reports. |
| **Which required checks are missing** | The extension checks the reported names and app sources against classic branch protection and active rulesets. It marks incomplete check data and uncertain app matches. |
| **Where a missing check passed before** | A matching successful Actions job from recent commits can identify the workflow that published the old check name. The report shows the earlier commit, workflow path, and job link when available. |
| **Why a workflow would skip the PR** | The extension looks for workflow jobs with matching names and shows trigger decisions with YAML lines for activity, target-branch, and changed-path filters. For `pull_request` it also checks merge conflicts and commit skip instructions. |
| **What the merge queue is waiting for** | Queue position and state, the active group commit, and the checks reported on that commit. For a missing check, the extension can flag a workflow without the `merge_group` trigger. |
| **Whether an Actions run exists** | Matching workflows and workflows selected with `--workflow` show run status and links. A same-head run with an unconfirmed PR association is marked as a candidate. |

Trigger modeling evaluates the current revisions of an open PR on GitHub.com. It reads `pull_request` YAML from the PR's test merge commit and `pull_request_target` YAML from a pinned revision of the default branch, with `synchronize` as the default activity. The overview uses `merge_group` and `checks_requested` for an active merge group. You can choose a specific event with `--workflow` and `--event`.

For missing checks, history searches up to five earlier commits in the PR and five commits from the base branch, with up to 100 check entries per commit. Job names inferred from matrices and reusable workflows are hints. Ruleset and check data on GitHub Enterprise Server depend on the server version and account permissions.

A focused `--workflow` report reads the current Actions registration for that workflow. The PR overview does the same when a missing check maps to a candidate from current YAML or a previous successful run. JSON includes `workflow_state` when GitHub returns metadata for the path. This state describes the current repository setting. Trigger modeling uses the selected commit, and observed runs link to their GitHub execution records.

When a confirmed run is waiting or GitHub says it needs action, the report can name environments with pending deployment protection. It shows any wait timer GitHub provides and whether the current account can approve. An empty or inaccessible response leaves the waiting status in place. JSON adds `pending_deployments` to an observed run or `deployment_run` to an affected check or blocker.

<details>
<summary>Scope, JSON fields, and exit codes</summary>

The extension uses your existing `gh` authentication for read-only requests. The report identifies the commit it checked and marks incomplete check or rule data. Actions settings, fork approvals, job-level expressions, and historical event payloads can also affect a required check. The trigger model reports uncertainty for incomplete diffs, ambiguous renames, and unavailable workflow revisions.

The overview's JSON includes `readiness.state`, `readiness.reason`, and any `readiness.blockers` with their next steps. Review blockers can include `review.changes_requested`, `review.requested_reviewers`, and `review.complete`. GitHub's review decision determines review readiness. The requested reviewers are the recipients GitHub returned. `outcome` summarizes check results, including optional checks. Other fields include `check_commit`, `checks_complete`, `requirements_lookup`, `checks`, optional workflow diagnoses, and warnings. Check entries can include `job.first_failed_step` and `previous_success`. An active queue appears under `merge_queue`. With `--workflow`, the report includes `observed_runs`, `triggers`, and optional job details.

Visible review rules appear under `review_policy`. A conversation-resolution blocker includes `review_threads` when GitHub returns open threads and the branch requires their resolution.

By default, a report exits with `0`. An operational error exits with `1`, invalid usage with `2`, an expired watch timeout with `124`, and an interrupted watch with `130`. With `--exit-code`, a ready or merged PR exits with `0`, a blocked, waiting, or closed PR with `3`, and unknown readiness with `4`.

</details>

[GitHub's troubleshooting guide for required status checks](https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/troubleshooting-required-status-checks)

## Development

Use Go 1.26 or newer. The tests use local fixtures and a simulated GitHub CLI.

```sh
go test ./...
go vet ./...
go run . --help
```

If a report misses or misidentifies a blocker, share the extension version, a public PR or redacted command, and the relevant output. [Report an unexplained blocker](https://github.com/nimalekyt-bit/gh-why-pending/issues/new?template=unexplained-blocker.yml) · [Changelog](./CHANGELOG.md)
