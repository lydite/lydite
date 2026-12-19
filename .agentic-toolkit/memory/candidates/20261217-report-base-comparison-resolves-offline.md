---
about: "lydite report resolves the base commit offline because gitstate.ResolveBaseSHA fetches; report.json in .lydite-reports must be skipped by publish's document reader"
saw:
  - source/cli/internal/gitstate/gitstate.go
  - source/cli/internal/stages/report/history.go
  - source/cli/internal/app/reports.go
---

`gitstate.ResolveBaseSHA` calls `BaseSHA`, which runs `git fetch <remote> <branch>`, and `BaseBranch`
can fall back to `git ls-remote` (`gitstate.go`). `lydite report` promises to work offline with no
credential, so its `locate` stage resolves the base from local refs only: `refs/remotes/origin/HEAD`,
else exactly one of main or master, then `git merge-base HEAD` against the remote-tracking ref, else
the local branch (`stages/report`). `ResolveRevision` does not fetch either, but takes a revision
the caller already names.

`lydite report` writes `report.json` into `.lydite-reports/` beside the run documents, and
`readDocuments` (`app/reports.go`, the `reportstages.ReportName` skip) reads every top-level `*.json`
there as a command's report. Without that skip, `ui.ReadDocument` rejects `report.json` ("no command
or verdict") and takes down `lydite publish`'s comment for the directory.
