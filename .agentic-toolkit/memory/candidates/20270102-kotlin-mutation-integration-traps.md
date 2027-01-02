---
about: "adding a Kotlin mutation backend needs more than a backend and an operator table: Java files are in scope, reports are patterns, and an unreadable file would sink the component"
saw:
  - source/cli/internal/stages/mutation/run.go
  - source/cli/internal/stages/mutation/generate.go
  - source/cli/internal/runner/runner.go
  - source/cli/internal/runner/gradle.go
  - source/cli/internal/test/measure/measure.go
---

Read from the code, nothing executed.

- `ReportExtsFor(Kotlin)` adds `.java` (runner.go:163) and `ScopeToComponent` uses it
  (test/measure/rows.go:649), so mutation's scope holds Java files; `generate`
  (generate.go:69) returns any generator error and run.go:592 turns it into
  KindGenerateFailed for the whole component.
- The same path applies to ErrUnparsed on a Kotlin file the tables refuse.
- gradle-kotlin sets `CoverageReports`, not `CoverageReport` (gradle.go buildGradle), so
  run.go:413 stops it at KindNoCoverageReport; run.go:491 ClearReport and :562
  coverage.Measure are single-path. measure.go readReport is the multi-report form.
- `stateFingerprint`'s invocation() hashes CoverageReport only (run.go:722).
