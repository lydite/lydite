---
name: fold-helpers-do-not-know-about-no-suite-components
kind: gotcha
description: componentRows and componentRowsNoting flag a component absent from every shard, but a no-suite component is deliberately in none, so each fold command needs its own no-suite wrapper (suiteRows, mutationRows).
anchors:
  - path: source/cli/internal/app/fold.go
    blob: 694b3d2b015b
  - path: source/cli/internal/app/merge.go
    blob: 1d28adaee0dc
  - path: source/cli/internal/app/mutation_merge.go
    blob: f01edb21af88
confidence: verified
---

`componentRows` (`source/cli/internal/app/fold.go:276`) and `componentRowsNoting` (`:289`) iterate every component in the declaration and report "<name> has no row in any shard's report" for one no shard mentions. They do not know a component can legitimately take no row: a no-suite component (ADR 0056, `declaresNoSuite` at `internal/app/test.go:169`) is deliberately placed in no shard by the test plan, so its absence is the plan working, not a dead shard.

Every fold command calling these helpers must special-case `declaresNoSuite` before handing the rest of the declaration to the shared helper — the helper should not learn the rule, since a stray shard row for a no-suite component (e.g. from `--component`) must still not be silently trusted. `suiteRows` (`merge.go:292`) does this for the test/flaky fold; `mutationRows` (`mutation_merge.go:299`) mirrors it. When `mergeMutationShards` first gained no-suite support (lydite/lydite#252) it called `componentRowsNoting` directly and broke `lydite mutation merge` for any repo declaring a no-suite component — caught only by manually testing the merge path. A third fold command reading `decl.Components` through these helpers must write its own wrapper; nothing enforces it and tests without a no-suite fixture pass.
