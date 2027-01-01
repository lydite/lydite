---
about: "three properties of the licence gate's machinery that a Kotlin licence gate cannot inherit unchanged"
saw:
  - source/cli/internal/licence/delta.go
  - source/cli/internal/stages/scan/licences.go
  - source/cli/internal/gradle/lockfile.go
---

1. An unreadable licence is the pair (package, unknown), which grandfathers like any other
   (`licence.Policy.Reject`, `licence.Compare`, ADR 0038), so a row over it reads `pass`.
2. `licenceBaseTree.set` takes one manifest name and answers a measured empty set when it is
   absent at the base; a Gradle component has one `gradle.lockfile` per module and possibly none
   at its root. `LicenceVerdict`/`Comparison` also carry no partial-gap or notes field, unlike
   `executil.Result.Unmeasured`/`Notes`.
3. `gradle.Lockfile.Checked` includes `*CompileClasspath`/`*RuntimeClasspath`, test ones too,
   while the Go gate excludes test-only dependencies (ADR 0038). The jvm fixture locks JUnit in
   its test classpaths.
