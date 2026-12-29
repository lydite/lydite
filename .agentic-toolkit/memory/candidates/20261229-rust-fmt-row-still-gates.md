---
about: "cargo fmt still fails a Rust component's row and is still not in FindingGates"
saw:
  - source/cli/internal/rust/rust.go
targets: rust-scan-fails-on-formatting
verdict: still-true
---

rust.Check runs cargo fmt --check as a row of its own; FindingGates (rust.go:60) omits GateFmt.
The scan test now lives at source/cli/internal/app/scan_test.go:850.
