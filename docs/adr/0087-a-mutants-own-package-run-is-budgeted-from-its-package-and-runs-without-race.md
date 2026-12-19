# A Go mutant's own-package run is budgeted from its package's baseline, and runs without the race detector

[ADR 0027](0027-mutation-is-its-own-command.md) bounds a mutant's suite by a multiple of the
component's measured baseline, with a 60-second floor and `--timeout` overriding. On a Go component
that one number bounded every run a mutant made. That included the first phase, which runs only the
mutant's own package. Every mutant's suite also carried the component's declared `-race`.

On lydite's own cli component the baseline took about four and a half minutes, so the budget was
13m35s. A pull request touching one package of report-rendering code generated 218 mutants. Several
were loop mutants (`i++` removed, `<` flipped to `>=`), and each held one of four workers for up to
13m35s inside a package whose tests take seconds. Each kill in `internal/app` took about 1m42s under
the race detector. The run never finished inside its 50-minute deadline, and pull requests needed
their mutation job relaunched, through [ADR 0075](0075-a-mutation-run-resumes-and-stops-at-a-deadline.md)'s
resume, until it did. One took three hours.

## Decision

### The narrowed phase is held to its own package's measure

The baseline's gotestsum JUnit report records one `<testsuite>` per package, timed as that package's
test binary ran. Its times are recorded in the baseline. Each is keyed by the package's directory
relative to the component, the spelling the Go backend narrows a phase by, and joined to the
report's import paths through `go list`. The narrowed phase runs under

    min(max(3 × the package's baseline time, 60s), the whole-suite budget)

Everything else keeps the whole-suite budget:

- the build check;
- the module-wide phase;
- a package the report does not time (no tests, or a result read from the test cache, both of
  which gotestsum writes as `0`);
- every phase when the report is missing or unreadable. That case is one line in the component's
  log and never a failure, since the times only ever shorten a budget.

`--timeout` overrides both budgets.

This is ADR 0027's rule at the grain the phase runs: a multiple of something this run measured,
never a number nobody measured. The times are read only when a baseline is measured, before it is
saved, and a resumed run reads them back from the state. Re-deriving them from a report on disk
would let a resumed run judge its mutants under a budget other than the one its recorded verdicts
were decided under.

`lydite mutation merge` reads the cost-projection line back by its exact wording, so its format
does not move with the budgets. It states the whole-suite budget per mutant. Each command a mutant runs (the build and each
phase) has a timer of its own, so the figure is a projection, not a strict ceiling.

### A mutant's suite, build check and baseline run with `-race=false`, and the suite with `-failfast`

Mutation asks whether the tests notice a behaviour change, and it asks once per mutant. The race
detector multiplies a suite's time several-fold to find data races, which no mutation operator sets
out to introduce. `-failfast` stops a package at its first failing test, which is all a kill needs.
Every declared spelling of either flag is replaced, and the race detector is switched off with an
explicit `-race=false` because a component can also set it through `GOFLAGS`. The build check runs
with `-race=false` too, so it compiles what the phases then run and they reuse its cache. So does
mutation's baseline: it proves that the test selection a mutant runs passes unmutated, including a
file built only without the race detector (`//go:build !race`) that a race-enabled baseline would
never have run.

The change is mutation's alone. `lydite test`, its `--no-coverage` path (which runs the same plain
variant), the flaky gate and its reruns all run the suite as the component declared it.

## Consequences

- A mutant that loops in code its own package's tests reach costs about a minute instead of the
  whole-suite budget. A loop reached only by another package's tests still costs the whole budget,
  in the module-wide phase.
- A budget too tight inflates the score rather than hiding a survivor, because a narrowed phase
  that times out is a final `TimedOut` kill. The floor guards against that. Compiling and linking
  the mutated test binary, which the package's time leaves out, measured at 3 seconds for
  `internal/app`, the largest package here, against a warm cache. A timeout is reported as its own
  outcome, so a floor that proved too tight would be visible.
- A mutant that only a race report would have killed reads as a survivor. That is the cautious
  direction: the score can only go down for it.
- Changing the mutant's argv changes the state fingerprint, so state recorded before this change is
  measured again rather than reused.

## Alternatives refused

- **A per-component opt-in to keep `-race` for mutants.** It adds configuration for a case nobody
  has needed. A component that wants race-sensitive kills can still ask for them through
  `lydite test`.
- **A two-minute floor.** It doubles what every hang costs, against a compile-and-link time
  measured in seconds.
- **The 60-second floor for a package nothing timed.** A floor is a claim about a package somebody
  measured. Applying it to one nobody did risks a false `TimedOut` kill.
- **Letting a narrowed phase that times out fall through to the module-wide phase.** Every hang
  would then cost the unit budget plus the whole budget, which undoes the change.
- **Per-package figures in the cost-projection line.** It would change a format the fold parses,
  for a number nobody acts on.
