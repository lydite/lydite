---
name: mutation-state-fingerprint-includes-the-inherited-path
kind: gotcha
description: The mutation state fingerprint hashes the child environment including the inherited PATH, so local runs from shells with different PATHs never share resumable state.
anchors:
  - path: source/cli/internal/stages/mutation/run.go
    blob: e20eca4bd633
  - path: source/cli/internal/toolchain/toolchain.go
    blob: 24a6b0db3fcc
confidence: verified
---

`stateFingerprint` (`internal/stages/mutation/run.go:651`) folds in `envDigest(baselineEnv)` and `envDigest(suiteEnv)` (`:672-673`). The toolchain composes the child environment by appending every element of `os.Getenv("PATH")` (`internal/toolchain/toolchain.go:166`), so two local runs from shells with different PATHs open different fingerprints and each re-measures everything. `envDigest` (`run.go:683`) keeps the last occurrence of each key, sorts, and hashes each entry with a length prefix; it is never printed or written.
