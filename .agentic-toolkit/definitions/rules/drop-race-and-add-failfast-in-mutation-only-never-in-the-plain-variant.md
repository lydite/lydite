---
description: "A Go mutant's suite, build check and baseline switch -race off (and the suite enforces -failfast) only through runner's GoMutation* rewrites in the mutation stage; the Plain and Instrumented variants stay as the component declared them."
---

# Drop `-race` and add `-failfast` for a Go mutant only through `GoMutationSuite`, never in the Plain variant

The race detector multiplies a suite's time several-fold, and no mutation operator sets out to
introduce a data race, so a mutant's phases run without it. They also stop at the first failing
test (`-failfast`), because that is all a kill needs. Mutation makes that trade for itself alone.
The Plain variant is also `lydite test --no-coverage`, the flaky gate and its reruns run it too,
and the Instrumented variant is the coverage gate's, so in all of those the suite must run exactly
as the component declared it.

Apply the change at the one place mutation prepares its target (`prepareTarget` in
`internal/stages/mutation/run.go`):

- `runner.GoMutationSuite` for the suite;
- `runner.GoMutationBuild` for the build check, so it compiles what the phases run;
- `runner.GoMutationBaseline` for the baseline, so a passing baseline vouches for the test
  selection the mutants run.

Each switches the race detector off with an explicit `-race=false`, because `GOFLAGS` can turn it
on too.

## Applies to

`source/cli/internal/runner/runner.go`'s `buildGoTest` and `GoMutationSuite`/`GoMutationBuild`/
`GoMutationBaseline`, and any new Go argv mutation runs.

## Example

```go
// wrong: Plain drops -race for everyone, so `lydite test --no-coverage` stops checking races
case Plain:
    return Invocation{Name: "go", Args: dropRace(goTestUninstrumented(pkgs))}, true

// right: Plain stays as declared; mutation's own target preparation adapts it
t.inv = runner.GoMutationBaseline(t.inv)
t.suite, t.build = runner.GoMutationSuite(t.suite), runner.GoMutationBuild(t.build)
```

Reasoning: [ADR 0087](../../docs/adr/0087-a-mutants-own-package-run-is-budgeted-from-its-package-and-runs-without-race.md)
and [`agentic/references/mutation.md`](../references/mutation.md).
