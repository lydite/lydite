---
about: "giving Kotlin a dependency advisory check touches versions: evidence and finding-count seeding, not only scanlang and depdelta"
saw:
  - source/cli/internal/reviewdecision/evidence.go
  - source/cli/internal/stages/record/findings.go
  - source/cli/internal/app/scan.go
---

ScanEvidence (evidence.go) requires a passing licence row from every declared component. A Kotlin
component gets an unmeasured licence row (unscannedRows, app/scan.go), so by this reading no
repository declaring one can satisfy `versions:`, with or without a gradle.lockfile reader.

FindingCounts (stages/record/findings.go) seeds 0 for every gate of an enabled language, and
findingScope (history.go) drops only buckets the scan names as crashed. A gate that is unmeasured
for a missing input must be left unseeded or named crashed, else open findings record as resolved.

config has no Kotlin section, so scanlang.Enabled answers false for a newly Scanned Kotlin and
PlanComponents marks it Disabled, which renders no rows.
