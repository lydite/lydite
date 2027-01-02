---
about: "gradle test --tests selects nothing for a nested class spelled Outer.Inner"
saw:
  - source/cli/internal/runner/gradle.go
---

`gradle test --tests p.Outer.Inner.m` selects nothing and does not fail under
`failOnNoMatchingTests = false`; the filter and the JUnit XML both spell a nested class
`Outer$Inner`. See `source/cli/internal/flaky/newtests.go` (declaredKotlin).
