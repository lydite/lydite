---
name: go-buildonly-passes-go-test-only-flags-to-go-build
kind: gotcha
description: BuildOnly strips go-test-only flags via an explicit goBuildRejected list; a flag a new Go release adds and the list lacks reaches go build and makes every mutant unviable.
anchors:
  - path: source/cli/internal/runner/runner.go
    blob: 496d74ec48bc
  - path: source/cli/internal/runner/runner_test.go
    blob: 33b6bcdf38a2
  - path: .lydite/components.yml
    blob: fa6b5e824129
confidence: verified
---

`buildGoTest`'s `BuildOnly` case (`internal/runner/runner.go:400`) returns `go build` + `goBuildArgs(pkgs)` (`:519`), which is `dropFlags(args, true, goBuildRejected)`. `goBuildRejected` (`:573`) holds the coverage flags plus every `go help testflag` flag `go build` does not define (`-timeout`, `-run`, `-skip`, `-count`, `-failfast`, `-short`, `-parallel`, `-cpu`, `-shuffle`, `-list`, benchmark, fuzz, profiling and trace flags, `-c`, `-exec`, `-vet`, `-fullpath`, `-artifacts`, `-gocoverdir`). `TestBuildOnlyDropsTheFlagsGoBuildRejects` and `TestBuildOnlyDropFilterKeepsWhatGoBuildAccepts` (`runner_test.go`) pin it. Plain and Instrumented drop only the coverage flags, so a declared `-timeout` reaches them (this is why `.lydite/components.yml:31` can declare one; see [[cli-suite-outruns-gos-default-test-timeout]]).

What still bites: a go-test-only flag missing from `goBuildRejected` (one a new Go release adds) reaches `go build`, fails with `flag provided but not defined`, and every mutant is classed as not compiling, reporting `not measured` with exit 0. Also, `GOFLAGS=-timeout=…` as a workaround leaks into `internal/mutation`'s nested `go test` and breaks `TestASuiteThatHangsTimesOutAndCountsAsKilled`.

Related: [[gotestflags-drops-the-package-pattern]].
