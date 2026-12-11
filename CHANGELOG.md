# Changelog

## v0.6.0

### Changes

- A focused report with `--workflow` now reads the registered Actions state, so GitHub's disabled or deleted status appears alongside trigger and run evidence.
- Confirmed runs awaiting deployment protection now show the pending environments, your account's approval ability when available, and any configured wait timer.
- Review blockers show visible branch requirements and link to unresolved review threads when the rules require those threads to be resolved.
- Use `--watch --timeout 10m` to bound the wait. Reaching the deadline returns exit code `124`.
- Watch polls reuse complete branch rules briefly and refresh them before reporting that the PR is ready.
- Start from a public PR URL in any directory with the updated quickstart and copyable examples.
- Release publication checks the staged binaries on all six target platforms. GitHub attests the immutable release.

### Upgrade

```sh
gh extension upgrade gh-why-pending
gh why-pending https://github.com/cli/cli/pull/15293
```

## v0.5.1

- Keep the selected GitHub host when watching a pull request.
- Report new commits and retried job links during a watch.
- Back off when GitHub rate-limits part of a watch request.
- Build release binaries with Go 1.26.12.

## v0.5.0

- Find a PR by its branch name alongside its number or URL.
- Follow direct links to requested changes and see current review recipients.
- See a workflow's disabled or deleted state when GitHub confirms the state for a missing check's candidate.
