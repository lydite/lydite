---
name: finding-detail-quotes-source-so-the-snapshot-drops-it
kind: invariant
description: A finding's Detail quotes source as well as Site does, so the open-findings snapshot copies neither; only the scan gates' Fix reaches it, and every Fix writer must stay source-free.
anchors:
  - path: source/cli/internal/contract/finding.go
    blob: f9f7425672cb
  - path: source/cli/internal/contract/ledger.go
    blob: 910dac86318a
  - path: source/cli/internal/stages/ledger/compose.go
    blob: 937f9b82dd6e
  - path: source/cli/internal/stages/record/reports.go
    blob: 6504b1ca9f30
  - path: source/cli/internal/golang/gosec.go
    blob: 762ebb52aa1a
confidence: verified
---

`contract.Finding.Detail` is "a call stack, a code excerpt, the lines a rule matched" (`internal/contract/finding.go:96-99`). gosec fills it with `excerpt(issue.Code)` (`internal/golang/gosec.go:109`), the source lines including a G101 hard-coded credential, so dropping only `Site` would not keep source out of a published file. `contract.OpenFinding` (`internal/contract/ledger.go:280`) has no Detail or Site field, and `openFindings` (`internal/stages/ledger/compose.go:231`) copies only path/line/end_line/rule/severity/message/ordinal/fix (`:257-260`), for that reason (ADR 0081). `internal/stages/ledger/write_test.go` (~`:122`) asserts a secret in Site or Detail never reaches the written snapshot.

**`Fix` reaches the snapshot only for scan gates.** `lydite test record` fills the snapshot from the scan document's findings (`internal/stages/record/reports.go:110`, `d.Scan.Findings`), so the `crap`, `patch` and `mutation` fixes exist on `Finding` but never become `OpenFinding.Fix`. Every `Fix` writer is source-free today: `internal/app/mutation.go:1107` names the operator, not `m.Original`/`m.Mutated`. Widening `record` to test or mutation findings must not find a source-bearing `Fix` waiting; mutation's own `Message` does quote the mutant, which is a separate decision.
