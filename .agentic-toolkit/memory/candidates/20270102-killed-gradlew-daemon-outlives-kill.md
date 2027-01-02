---
about: "killing gradlew's process group leaves its single-use daemon alive, but the daemon cancels the build"
saw:
  - source/cli/internal/mutation/executor.go
---

With `org.gradle.jvmargs` set, `--no-daemon` forks a daemon outside the killed group
(source/cli/internal/mutation/executor.go runs each phase through a grouped command). Measured with
Gradle 8.14.9: the daemon sees the client disconnect and stops in under a second for a plain loop,
and as long as a test JVM's shutdown hook otherwise; the cancelled build writes no TEST-*.xml, and
the next build in the same directory takes no lock error.
