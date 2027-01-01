---
about: "PolicyFor still answers PolicyFromLydite exactly when the policy is configured"
saw:
  - source/cli/internal/rust/deny.go
targets: rust-policyfor-lydite-is-exactly-policy-configured
verdict: still-true
---

`rust/deny.go:305-313`; `rustLicence` guards the base read on it (`stages/scan/licences.go:184`).
