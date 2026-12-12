---
name: cli-suite-outruns-gos-default-test-timeout
kind: gotcha
description: The cli component's cmd/lydite package can outrun go test's 10-minute default under -race; .lydite/components.yml now declares -timeout 30m for it, so a hand-run suite still needs -timeout 30m.
anchors:
  - path: .lydite/components.yml
    blob: fa6b5e824129
  - path: source/cli/internal/runner/runner.go
    blob: 496d74ec48bc
confidence: suspect
---

`.lydite/components.yml:31` declares `cli` with `args: ["-race", "-timeout", "30m", "./..."]`; the comment above it (`:28`) says `-timeout` raises the bound the baseline run is held to. Before that, no `-timeout` was declared and the `cmd/lydite` package measured 353-588s on a quiet machine and 602-796s or more on a loaded one under `-race` (2026-09-28, not reproduced since), so `go test`'s 10m default panicked with no `--- FAIL` line and the mutation baseline became `KindBaselineFailed`. That is the package being slow, not a regression to bisect.

Declaring `-timeout` is safe for mutation's build step because `goBuildArgs` (`internal/runner/runner.go:519`) drops it from `go build`; see [[go-buildonly-passes-go-test-only-flags-to-go-build]]. Hand-typed verification commands must still pass `-timeout 30m`. That the baseline now passes under the declared timeout was not re-run.

Still unverified from the earlier version of this note: a contended local mutation run over-reports kills, because a mutant whose suite runs past the per-mutant timeout counts as killed (`TestASuiteThatHangsTimesOutAndCountsAsKilled`, `internal/mutation/executor_test.go`). Part of local slowness is GPG-signed fixture commits: [[cmd-lydite-fixtures-inherit-global-git-signing]].
