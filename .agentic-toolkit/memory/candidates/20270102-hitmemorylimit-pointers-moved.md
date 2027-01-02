---
about: "HitMemoryLimit is still peak*3 >= limit over a 4x baseline with a 2GiB floor"
saw:
  - source/cli/internal/executil/executil.go
  - source/cli/internal/stages/mutation/budget.go
targets: hitmemorylimit-ratio-threshold
verdict: still-true
---

HitMemoryLimit is at executil.go:171-172; memoryBudget, memoryFactor and minimumMemory are at
budget.go:167-189. The measured ratios were not re-run.
