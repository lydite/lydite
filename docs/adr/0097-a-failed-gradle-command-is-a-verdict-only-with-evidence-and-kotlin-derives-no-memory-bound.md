# A failed Gradle command is a verdict only with evidence, and Kotlin derives no memory bound

Gradle exits 1 for a failed test, a compiler error, a JVM that would not start and a dependency it
could not fetch alike. Its compiler and its tests also run on a JVM that commits the heap its build
declares, which the baseline's peak memory does not show.

**A failed Gradle command decides a mutant only when something shows the mutant failed it. Its suite
kills it with a failed test in JUnit reports cleared just before the run, or a test JVM that exits
with a status outside 129 to 159. Its build makes it unviable with a Kotlin `e: ` diagnostic that
names a source location, or -Werror. A JVM that could not start or could not have the memory it asked for is no evidence. Any other failure stops
the component, and the verdicts already decided stand and stay recorded. A survivor among them fails
the component's row, and without one the row is unmeasured. Either way the component is incomplete, so
a run nothing fails exits 3.**

**Kotlin derives no memory bound from its baseline. `--memory` sets one.**

A mutant counted as killed raises the score and is never looked at again, so a failure that was the
machine's or the network's must not count as one. A status from 129 to 159 is a signal's, which the
code under test does not send. A test that calls `exitProcess` ends the JVM with the status it
passes, which is read the same way.

A JVM bounds its own heap, so a mutant that allocates without stopping usually fails its test. Where
the test JVM dies before it writes a report, on a heap that stays full or under
`-XX:+ExitOnOutOfMemoryError`, the component stops there. A bound derived from the baseline's peak
stops a daemon that commits more than it uses: measured, a JVM started with `-Xms3g` does not start
under a 2GiB `RLIMIT_DATA`, the floor of the derived bound.

A survivor needs no further evidence: its suite passed with the code changed, and no rerun takes that
back. Leaving it out of an unmeasured row, which does not vote, lets one failed command turn a run
that proved a gap in the tests green.

A component stopped this way has mutants nobody measured, exactly as one a deadline stopped does, so
it is reported the same way: "N of M measured, rerun to resume", under `incomplete_components` in
`mutants.json`, and exit 3, under `--no-gate` too. That holds with no survivor, where the row is
unmeasured and does not vote, and for a worker that fails to open when some mutants already have
verdicts. A worker that fails to open when none has leaves the component unmeasured, and the run is
not incomplete for it.

## Considered Options

- **Count every failed command as a kill.** An outage of a Maven repository, or a daemon that did not
  start, scores as tests that noticed.
- **Leave the one mutant without a verdict and carry on.** What stopped one command most likely stops
  the next, and the run pays for every remaining mutant to learn nothing.
- **Derive the bound from the baseline's peak, as for the other languages.** The peak does not show
  what the JVM commits up front, so a component with a large `-Xms` has every mutant die of the bound.
- **Derive the bound from the JVM arguments the build declares.** `gradle.properties`, environment
  variables and build scripts all set them, so a figure read from any of them is a guess.

## Consequences

- One flaky network fetch under a mutant leaves its component unmeasured, or failing on a survivor
  already found, until a rerun, which resumes from the recorded verdicts. A mutant that stops every rerun
  the same way needs a `[lydite:exclude_from_mutation]` declaration to get past, which the error names. The run exits 3, or 1 on the
  survivor, where a workflow that reads only zero as success stops.
- A compiler or test failure Gradle words in a way none of this reads stops the component the same
  way rather than being scored.
- A mutant that exhausts memory outside a test JVM's heap is bounded only by the machine, unless
  `--memory` is set. A suite that dies at that bound leaving no failed test stops the component rather
  than counting as killed, since the bound can stop the daemon as well as the mutant.
