---
about: "runner and scanner support are still separate per-language lists"
saw:
  - source/cli/internal/scanlang/scanlang.go
  - source/cli/internal/stages/scan/plan.go
targets: a-runner-and-a-scanner-are-independent-per-language
verdict: still-true
---

scanlang.Scanned enumerates Go, Rust, TypeScript, Shell; PlanComponents asks it before Enabled.
Kotlin has a runner (gradle-kotlin) and no scanner.
