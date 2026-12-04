---
about: "the referral exit code lives in one constant (ui.ExitRefer = 4) bridged to the App at its boundary; no workflow or script in this repo branches on it, but lydite/actions and gt's reusable workflows are outside the repo and must read 4 as refer"
saw:
  - source/cli/internal/ui/report.go
  - source/cli/internal/app/app.go
  - source/cli/internal/app/exit_test.go
  - agentic/references/output-grammar.md
  - docs/adr/0084-the-commands-run-on-vipengele-cli-core-and-a-referral-exits-4.md
---

- Single source: `ui.ExitRefer = 4` (`internal/ui/report.go`); `Report.ExitCode` maps a verdict to
  it. `internal/app/app.go` registers `cli.WithExitCodeAs[ui.ExitError]` so the code reaches the
  process, and `verdicts()` marks the error `spec.Reported` so nothing prints after a verdict.
  `internal/ui` does not import cli/spec.
- 2 is cli/core's usage exit and it refuses to register it for a custom error; 3 is
  `ExitIncomplete` (a public contract); 130 is an interrupted run.
- In-repo CI never branches on the referral code (checked `.github/workflows`, `.github/*.py`,
  `.github/actions`, `scripts/`); the consumers that must treat 4 as refer are in `lydite/actions`
  (`review/action.yml`, `lydite-referral-publish.yml`) and `pedromvgomes/gt`'s
  `reusable-lydite*.yml`, not verified from here.
- Tests assert it through `ui.ExitRefer` rather than a literal where they can
  (`internal/app/review_test.go`, `status_test.go`, `exit_test.go`).
