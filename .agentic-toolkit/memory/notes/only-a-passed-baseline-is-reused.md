---
name: only-a-passed-baseline-is-reused
kind: invariant
description: A resumed mutation run reuses a recorded baseline only when it passed; a failed baseline is re-measured because only the suite can reprint its output.
anchors:
  - path: source/cli/internal/stages/mutation/run.go
    blob: e20eca4bd633
  - path: source/cli/internal/mutation/state.go
    blob: 58a4a3ae653c
confidence: verified
---

`componentState.baseline` (`internal/stages/mutation/run.go:748`) returns `b, ok && b.Passed` (`:759`). Its comment (`:745-747`) gives the reason: a failing baseline's output is what a report shows, and only the suite can print it again, so a failed baseline is never replayed from state and the next run measures it again. `Baseline.Passed` is `internal/mutation/state.go:86`; `Baseline.Executed` (`:96`) must be present on a hit, since `generate` selects mutant sites from it. A baseline hit still runs `Prepare`, `StartServices` and setup, because each mutant's suite needs them whether or not the baseline is measured. That last claim was carried from the candidate and not re-read.
