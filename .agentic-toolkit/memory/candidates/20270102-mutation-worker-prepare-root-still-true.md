---
about: "a mutation worker still calls Prepare with an empty root"
saw:
  - source/cli/internal/stages/mutation/run.go
  - source/cli/internal/mutation/worktree.go
targets: mutation-worker-prepare-gets-no-scan-root
verdict: still-true
---

run.go:411 passes "" in the worker closure, run.go:533 passes in.Dir for the baseline, and
worktree.go:109 calls it inside the copy. The installNodeDeps/prepareCommand fallback half of
the note was not re-checked.
