---
description: "A failed build tool command decides a mutant only when a test report or its output shows the mutant failed it."
---

# Count a failed build tool command as a mutant verdict only with evidence

A tool such as Gradle exits alike for a failed test, a compiler error and a process or download
that failed on the machine. Counting the last as a kill raises the score with nothing tested, and
nobody looks at a killed mutant again.

## Applies to

Any mutation backend in `source/cli` whose commands run the compiler or tests in processes of their
own, through `mutation.Tree.Inconclusive`. A command with no evidence stops the component,
which is incomplete: the run exits 3, or 1 when a mutant already survived and the run gates. The evidence Gradle gives is listed in
[`mutation.md`](../references/mutation.md).

## Example

```go
// wrong: every failure of the command is a kill
tree := mutation.Tree{Build: build, Suite: suite}

// right: the failure has to be shown to be the mutant's
tree.Inconclusive = gradleInconclusive
```
