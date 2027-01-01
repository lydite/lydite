---
about: "regenerating a Gradle fixture's dependency verification metadata"
saw:
  - .gt-repo.yaml
  - source/cli/testdata/gradle/android/settings.gradle.kts
---

The Gradle Plugin Portal and Maven Central serve different bytes for some artifacts (plugin marker
POMs), so `gradle/verification-metadata.xml` must be recorded with the repositories in the order
`settings.gradle.kts` declares them. Putting a Central mirror first records checksums CI rejects.
Generate from an empty `GRADLE_USER_HOME`: a cached resolution leaves files out. See
`source/cli/testdata/gradle/android/gradle/verification-metadata.xml` and the notes in `.gt-repo.yaml`.
