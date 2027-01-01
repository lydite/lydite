---
description: "Veto the build files that decide what a new runner's test and coverage commands do, in the same change that adds the runner."
---

# Veto a new runner's build files in the same change that adds it

A build script or wrapper decides what a test or coverage task runs, so an edit to one can turn a
gate off in a way no single line can be checked for.

## Applies to

Any runner added to `source/cli/internal/runner` that runs a build the repository scripts, and
`source/cli/internal/referral/disqualify.go`. A build file left off the list is named in
[`referral-and-clearance.md`](../references/referral-and-clearance.md).

## Example

`gradle-kotlin` brings `isGradleBuild`: `*.gradle`, `*.gradle.kts`, `gradlew`, the wrapper and the
dependency checksums.
