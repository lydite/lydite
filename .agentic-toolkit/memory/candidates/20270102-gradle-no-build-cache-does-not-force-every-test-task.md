---
about: "--no-build-cache and --rerun do not force every Gradle test task to execute"
saw:
  - source/cli/internal/runner/gradle.go
---

A build script can turn the build cache back on, and `--rerun` covers only the task it follows,
so a test task the named one depends on can replay an earlier result. The rerun's init script
disables caching and up-to-date checks on every test task: `source/cli/internal/runner/gradle.go`
(gradleRerunScript).
