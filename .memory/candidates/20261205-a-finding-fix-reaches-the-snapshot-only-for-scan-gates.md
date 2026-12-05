---
about: "Finding.Fix is carried into the open-findings snapshot only for scan-document findings (govulncheck, cargo-audit); crap, patch and mutation fixes travel in test.json/mutation.json and never enter the snapshot, and every Fix writer must stay source-free"
saw:
  - source/cli/internal/stages/ledger/compose.go
  - source/cli/internal/stages/record/reports.go
  - source/cli/internal/app/mutation.go
  - source/cli/internal/ledger/open.go
---

`lydite test record` fills the snapshot from the scan document's findings only
(`internal/stages/record/reports.go` reads `d.Scan.Findings`), so `openFindings` in
`internal/stages/ledger/compose.go` copies `Fix` only for scan gates. The `crap`, `patch` and
`mutation` fixes exist on `finding.Finding` but never reach `ledger.OpenFinding`.

ADR 0081 keeps source out of the snapshot, so every `Fix` writer is source-free:
`app/mutation.go` names the operator and never `m.Original`/`m.Mutated`. Widening `record` to
test or mutation findings must not find a source-bearing `Fix` already waiting; mutation's own
`Message` does quote the mutant, which is a separate decision.
