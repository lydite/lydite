---
about: "gotestsum's JUnit report times each package by import path, and writes time 0 for a package with no tests or a cached result"
saw:
  - source/cli/internal/junit/junit.go
  - source/cli/internal/junit/testdata/gotestsum-cached.xml
  - source/cli/internal/stages/mutation/packages.go
---

junit.go `ReadSuiteTimes`: each `<testsuite name=... time=...>` is one package, named by its import path, not its directory. A package with no test files, and one whose result came from the test cache, is written with `time="0"` (testdata/gotestsum-cached.xml was captured from real gotestsum v1.13.0), so a zero time is no measurement and is omitted rather than read as "takes no time".

packages.go: nothing about a mutant carries an import path, so mutation joins the report to directories through a `go list -e` of exactly the timed import paths, under the suite's `-tags`/module flags (`runner.GoListFlags`) and `GOPROXY=off`. The component directory must be made absolute (and symlink-resolved) before `filepath.Rel` against go list's absolute `.Dir`: under `--dir .` it arrives relative, and the join then silently matches nothing, which is why an empty join is reported as an error.
