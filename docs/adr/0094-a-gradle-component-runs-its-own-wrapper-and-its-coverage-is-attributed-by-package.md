# A Gradle component runs its own wrapper, and its coverage is attributed by package

A Kotlin project's build tool is Gradle, a JVM project's and an Android app's alike.

**`runner: gradle-kotlin` runs the project's own `./gradlew`, with the daemon, the Kotlin daemon and
the build cache off and each test task rerun. A wrapper with no `distributionSha256Sum`, or older
than Gradle 7.6, is not run.**

**Coverage is read from Kover's XML. A report entry is the one tracked file with its name whose
`package` declaration matches, preferring the report's own module. Two candidates, or none, is
reported and never guessed.**

**A report pattern names a literal `build` directory, because lydite deletes what it matches before
a run.**

**Complexity is one, plus every `if`, `for`, `while` and `do`, every `when` entry that is not `else`,
every `catch`, and every `&&`, `||` and `?:`.**

The wrapper is what the project itself builds with, so its Gradle version is the one its build
scripts are written for. Deleting matched reports first means a report read after a run was written
by that run.

Kover's XML is JaCoCo-shaped and names a package and a file name, not a path. Kotlin does not tie a
package to a directory, so the path cannot be derived from the package.

The counting rule is the branches detekt's `CyclomaticComplexMethod` counts, less the ones no other
language's walk counts.

## Considered Options

- **A Gradle installed on the machine.** Its version is the machine's, not the project's.
- **A provisioned Gradle pinned by lydite.** A build script is written against a Gradle version, so
  one pin fails projects that build.
- **Derive a file's path from its package.** A Kotlin file may sit in any directory, so lines are
  dropped or credited to a file that does not declare that package.
- **Credit an ambiguous entry to the first candidate, or to every one.** Both report coverage on a
  file no test may have run.
- **Accept any report pattern inside the component.** `**/*.xml` deletes source files.
- **detekt's full count.** It counts `else`, `break`, `continue` and lambdas passed to scope
  functions, so a Kotlin function scores above the same function in another language.
- **Run detekt for complexity.** It is a tool to pin and install, for a number a walk of the tree
  already gives (ADR 0036).

## Consequences

- A build whose daemon JVM arguments differ from the client's forks a single-use daemon outside the
  process group lydite kills. On cancel it outlives lydite briefly and ends when it loses its client.
- A source file whose name and package two files share, with no module to choose by, is in no figure
  and is listed.
- A wrapper without a checksum runs nothing until its project adds one.
- The JDK and the Android SDK are the machine's to provide.
