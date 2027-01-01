---
about: "scanlang still gates scan dispatch; Kotlin is scanned and has no licence gate"
saw:
  - source/cli/internal/scanlang/scanlang.go
  - source/cli/internal/stages/scan/licences.go
  - source/cli/internal/app/scan.go
targets: scanlang-gates-scan-dispatch
verdict: still-true
---

`scanlang.Scanned` (`scanlang.go:27`) includes Kotlin. `licenceGateFor` (`licences.go:127-140`)
maps Kotlin and Shell to `noLicenceGate`. `scannerGates` and `recordComponents` live in
`internal/app/scan.go` (`:529`, `:273`). A language gaining a licence gate also needs
`licenceGated` (`stages/record/findings.go:195`), which is false for every language it does not
name, and its package's `FindingGates`.
