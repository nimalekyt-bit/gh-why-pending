# gh-why-pending

Explain GitHub Actions **“Expected — Waiting for status to be reported”** on a pull request. Get the workflow line that filtered out your PR, or see what run and job names GitHub actually reported.

## Install

Use the [GitHub CLI](https://cli.github.com/) with an active `gh auth login`. Prebuilt releases support Linux, macOS, and Windows on x86-64 and ARM64.

```sh
gh extension install nimalekyt-bit/gh-why-pending
gh why-pending --version
```

## Diagnose a pull request

```sh
gh why-pending 123 --workflow ci.yml
```

The number resolves against your current repository. Omit it to use the PR for the current branch, or pass a PR URL to run from any directory. If GitHub shows a check name and you need its workflow filename, use `gh workflow list --json name,path`.

In a monorepo, a change under `docs/` can leave a required API check pending when the whole workflow is filtered to `packages/api/**`. The report points to that filter and explains how to keep the required check reporting.

```text
octo/project#123  .github/workflows/ci.yml
Base main | head 53cb6600a625
The current trigger model would skip this activity.
GitHub returned zero matching PR-event runs for this workflow and head.

Current trigger model for synchronize
  pull_request — skipped
    .github/workflows/ci.yml:7  None of the changed files match on.pull_request.paths ("packages/api/**"). The PR changes "docs/install.md".
    Next: For a required check, let its workflow start for every PR that needs the check. Put optional work behind job-level conditions.
  pull_request_target — not configured
    .github/workflows/ci.yml:3  The workflow has no on.pull_request_target trigger.
    Next: Check which event is meant to report the required check on this PR.
```

### More examples

```sh
# Diagnose a PR from outside its checkout
gh why-pending https://github.com/OWNER/REPO/pull/123 --workflow ci.yml

# Evaluate the activity that opened the PR
gh why-pending 123 -R OWNER/REPO -w ci.yml --event pull_request --activity opened

# Compare GitHub's displayed required check with the jobs in the latest confirmed run
gh why-pending -w ci.yml --check "unit tests"

# Save the run evidence, trigger decisions, and workflow revisions
gh why-pending -w ci.yml --json > why-pending.json
```

## How to read the report

- **Observed runs** come from GitHub for the selected workflow and PR head. A run matched to the same head, branch, and fork without a PR number is shown as an unconfirmed candidate.
- **Current trigger model** evaluates the requested activity, which defaults to `synchronize`. It checks `types`, target-branch filters, changed-path filters, merge conflicts, and GitHub's documented commit skip instructions. It reads `pull_request` workflow YAML from the PR test merge commit and `pull_request_target` YAML from a pinned revision of the repository's default branch.
- **Job lookup** compares the supplied name with actual Actions job names. It can highlight a renamed job in a completed run. Compare it with the required check in branch protection or rulesets.

Trigger modeling uses an open PR's current revisions and follows GitHub.com behavior. With a GitHub Enterprise Server host, the report provides run and job evidence. Actions settings, fork approvals, merge-queue triggers, job-level expressions, external commit statuses, and historic event payloads can also affect whether a required check appears. The workflow model reports uncertainty for issues such as incomplete diffs, ambiguous renames, or unavailable revisions. The extension uses your existing `gh` authentication and makes read-only requests to GitHub.

For scripts, `--json` provides `outcome`, `observed_runs`, `triggers` with reason codes and line numbers, warnings, and optional job details. Exit code `0` means a report was produced, including skip and inconclusive reports. Exit code `1` means a report could not be produced, and `2` indicates invalid usage.

[GitHub's troubleshooting guide for required status checks](https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/troubleshooting-required-status-checks)

## Development

Use Go 1.26 or newer. The tests use local fixtures and a simulated GitHub CLI.

```sh
go test ./...
go vet ./...
go run . --help
```

Submit a minimal trigger example and the relevant source line when reporting a filter mismatch. Omit private paths and repository details from public issues.
