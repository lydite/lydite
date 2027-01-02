---
about: "mutation still bounds memory with RLIMIT_DATA set by Prlimit after Start"
saw:
  - source/cli/internal/executil/executil_linux.go
targets: mutation-memory-bound-is-rlimit-data
verdict: still-true
---

executil_linux.go limitMemory uses unix.Prlimit RLIMIT_DATA; executil.go runTo applies it after
cmd.Start. The CI measurements and the Darwin claim were not re-run.
