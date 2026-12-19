# `internal/app` — the commands

Each command assembles gates that live in `internal/`, so the reference that governs a change
here is usually the one named after the package it drives rather than after this file. Read it
before changing the command.

| Changing | Read |
|---|---|
| `coverage.go`, `measurements.go`, `record.go` | [`coverage.md`](../../../../agentic/references/coverage.md), and [`crap.md`](../../../../agentic/references/crap.md) for the CRAP rows |
| `test.go`, `plan.go`, `merge.go`, `fold.go` | [`components.md`](../../../../agentic/references/components.md), [`services-and-scheduling.md`](../../../../agentic/references/services-and-scheduling.md), [`shards-and-the-fold.md`](../../../../agentic/references/shards-and-the-fold.md), [`orphan-and-affected.md`](../../../../agentic/references/orphan-and-affected.md) |
| `mutation.go`, `mutation_merge.go`, `mutants.go` | [`architecture.md`](../../../../agentic/references/architecture.md) for the flow it runs, and [`mutation.md`](../../../../agentic/references/mutation.md) for what it decides |
| `scan.go` | [`scanning.md`](../../../../agentic/references/scanning.md), [`linters.md`](../../../../agentic/references/linters.md), [`semgrep.md`](../../../../agentic/references/semgrep.md) |
| `publish.go`, `threads.go` | [`surface.md`](../../../../agentic/references/surface.md), [`findings.md`](../../../../agentic/references/findings.md) |
| `review.go`, `review_apisurface.go`, `review_compare.go`, `status.go`, `mergequeue.go` | [`referral-and-clearance.md`](../../../../agentic/references/referral-and-clearance.md) |
| `clearance.go` | [`architecture.md`](../../../../agentic/references/architecture.md) for the flow it runs, and [`referral-and-clearance.md`](../../../../agentic/references/referral-and-clearance.md) for what it decides |
| `release.go` | [`referral-and-clearance.md`](../../../../agentic/references/referral-and-clearance.md) for the declared-break rule this gates, and [`release-notes.md`](../../../../agentic/references/release-notes.md) for how it differs from the release notes |
| `report.go`, `report_reader.go` | [`architecture.md`](../../../../agentic/references/architecture.md) for the flow it runs, and [`quality-history.md`](../../../../agentic/references/quality-history.md) for the history it reads |
| `history.go`, the ledger rows | [`quality-history.md`](../../../../agentic/references/quality-history.md) |
| anything that adds a row or a status | [`output-grammar.md`](../../../../agentic/references/output-grammar.md) |

`cmd/lydite/main.go` holds `var version = "dev"`, `commit` and `date`, overridden at release via
`-ldflags "-X main.version=<tag> -X main.commit=<sha> -X main.date=<time>"`, and calls
`app.Run(version, commit, date)`. Keep those variable names and the package stable.

Every command is a `spec.Command` run by the vipengele `cli/core` App built in `app.go`; nothing
here imports cobra. A verdict leaves as a `ui.ExitError` and the App turns it into the exit code
(fail 1, usage 2, incomplete 3, refer 4, interrupted 130), so a command never calls `os.Exit`.
