---
about: "every per-component lint and advisory check in lydite scan fails on pre-existing findings; only Semgrep and the licence gate compare against the merge-base"
saw:
  - source/cli/internal/golang/gosec.go
  - source/cli/internal/typescript/biome.go
  - source/cli/internal/rust/clippy.go
  - source/cli/internal/semgrep/semgrep.go
  - source/cli/internal/app/scan.go
---

gosecResult (gosec.go:367) keeps gosec's exit status over ./...; lintDirBiome (biome.go:197)
sets Err for any finding; clippyArgv (clippy.go:164) passes -D warnings; resultRows
(app/scan.go:573) renders any non-Ok result as fail. --diff-base only anchors claims
(ADR 0032). buildArgs (semgrep.go:141) passes --baseline-commit. No ADR found that states
why the linters are absolute (grep of ADR 0008, 0020, 0028, 0031, 0032).
