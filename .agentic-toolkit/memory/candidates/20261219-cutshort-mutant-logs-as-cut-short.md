---
about: "a mutant the run's deadline cancels logs 'cut short after <t>', carries Result.CutShort, records no verdict, and merge counts it as in flight"
saw:
  - source/cli/internal/mutation/executor.go
  - source/cli/internal/stages/mutation/run.go
  - source/cli/internal/stages/mutation/merge.go
  - docs/adr/0075-a-mutation-run-resumes-and-stops-at-a-deadline.md
---

executor.go: `execute()` maps a cancelled run context to the `cutShort` verdict, and both the build step and each phase return `Result{Outcome: Unviable, CutShort: true}`. `log()` checks `r.CutShort` first and writes `<mutant>: cut short after <d>`, so the headline never reads as an unviable verdict. The distinction from a budget overrun is which context expired: the per-command timeout context gives `exceeded` (a `TimedOut` kill), the run's own gives `cutShort`.

run.go: `withVerdicts` drops CutShort results, so a cut-short mutant is neither a verdict nor recorded in the state, and a resume measures it again (ADR 0075).

merge.go: `finishLine` deliberately does not match "cut short after", so a shard's progress counts that mutant as still in flight.

Also: `runner.Plain` is shared with `lydite test --no-coverage` (internal/test/run/run.go), so mutation-only argv changes go through `runner.GoMutationSuite`/`GoMutationBuild`/`GoMutationBaseline` in `prepareTarget`, never through Plain itself.
