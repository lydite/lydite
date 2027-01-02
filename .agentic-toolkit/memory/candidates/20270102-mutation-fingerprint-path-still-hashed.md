---
about: "the mutation state fingerprint still hashes the baseline and suite environments whole"
saw:
  - source/cli/internal/stages/mutation/run.go
targets: mutation-state-fingerprint-includes-the-inherited-path
verdict: still-true
---

stateFingerprint is at run.go:717, envDigest of both environments at :740-741, envDigest at
:749. The toolchain.go pointer for the inherited PATH was not re-checked.
