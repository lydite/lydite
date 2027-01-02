---
about: "an unparsed Kotlin file never appears in Kover's executed lines, only in Gaps.Unreadable"
saw:
  - source/cli/internal/coverage/kover.go
  - source/cli/internal/stages/mutation/generate.go
---

The Kover reader refuses a file through the same parse the generator uses and returns before
crediting a line (source/cli/internal/coverage/kover.go, `attribute`). A test of "did a changed
line of this unreadable file run" is therefore always false; whether a report lists it is read from
`Gaps.Unreadable` (source/cli/internal/stages/mutation/generate.go).
