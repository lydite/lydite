---
about: "the mutation state fingerprint still hashes the baseline and suite environments whole"
saw:
  - source/cli/internal/stages/mutation/run.go
targets: mutation-state-fingerprint-includes-the-inherited-path
verdict: still-true
---

stateFingerprint is at run.go:757, envDigest of both environments at :787-788, envDigest at
:796. The toolchain.go pointer for the inherited PATH was not re-checked.
