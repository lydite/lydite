---
name: acknowledged-mutants-are-never-reused-or-recorded
kind: invariant
description: A resumed mutation run checks Acknowledged before Options.Known because MutantID omits the declaration's Reason; acknowledged mutants never count as reused.
anchors:
  - path: source/cli/internal/mutation/executor.go
    blob: 0fbb9a391770
  - path: source/cli/internal/stages/mutation/run.go
    blob: e20eca4bd633
confidence: verified
---

`MutantID` leaves `Reason` out (`internal/mutation/executor.go:116-122` comment on `Options.Known`), so a recorded survivor for the same site must not outrank a declaration added since. `Execute` therefore tests `m.Acknowledged()` (`executor.go:217`) before looking up `opts.Known[MutantID(m)]` (`:221`), and `Record` is only called for results that are not `CutShort` (`:268`). `reusedCount` (`internal/stages/mutation/run.go:619`) mirrors that: an acknowledged mutant is skipped (`:622`) and never counts as reused. A declaration edit changes the file, so the tree digest changes too.

A resumed run that reordered these two checks would replay a stale survivor over a fresh acknowledgement.
