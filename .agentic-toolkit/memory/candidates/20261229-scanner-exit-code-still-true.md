---
about: "Crashed is still read from each tool's report, not the exit code"
saw:
  - source/cli/internal/golang/gosec.go
  - source/cli/internal/golang/govulncheck.go
  - source/cli/internal/typescript/biome.go
targets: scanner-exit-code-cannot-signal-crash
verdict: still-true
---

gosec.go:367 (report missing, unparsed, build errors); govulncheck.go:309 (both passes);
biome.go:281 (non-lint reportable diagnostic).
