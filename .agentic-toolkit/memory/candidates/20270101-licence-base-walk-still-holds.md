---
about: "the TypeScript base licence read is still bounded by the base worktree"
saw:
  - source/cli/internal/stages/scan/licences.go
targets: licence-base-read-bounds-its-walk-by-the-base-worktree
verdict: still-true
---

Current tree passes `tree.root` (`licences.go:222`), base passes `tree.dir` (`:303`). The row is
rendered by `recordLicence` in `internal/app/scan.go:370`, not `cmd/lydite/scan.go`.
