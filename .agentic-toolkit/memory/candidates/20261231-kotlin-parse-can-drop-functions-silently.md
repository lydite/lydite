---
about: "gotreesitter's Kotlin tables can drop a function from the tree with no error node"
saw:
  - source/cli/internal/treesitter/treesitter.go
---

With gotreesitter v0.59.0, some valid Kotlin parses with no error or missing node and still loses a
function: a declaration read as a top-level expression or statement, or the function after a class
that delegates with `by` read as part of an infix expression. `misreadKotlin` in
`source/cli/internal/treesitter/treesitter.go` refuses the shapes seen; its cases are in
`source/cli/internal/treesitter/misread_kotlin_test.go` and `kotlin_test.go`. A grammar upgrade
needs these re-checked, and another shape would go unnoticed.
