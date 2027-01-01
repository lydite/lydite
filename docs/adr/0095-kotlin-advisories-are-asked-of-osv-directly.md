# Kotlin advisories are asked of OSV directly

Gradle pins a Kotlin project's dependencies in lockfiles, and no build has to run to read them.

**`lydite scan` reads each module's `gradle.lockfile` itself and asks `api.osv.dev` about the Maven
coordinates its compile and runtime classpaths pin. It installs no scanner and runs no Gradle.**

**A module with no lock state is `unmeasured`, never clean. A root with no Kotlin or Java source under
its own `src/` beside other modules is the exception: it needs no lockfile, and the row passes with a
note that the root's dependencies are not checked. A missing or partial answer fails the row.**

**`kotlin.advisories.ignore` accepts an advisory by its id or an alias, for one `group:artifact`,
with a reason. An entry has no version scope: it accepts the advisory for that package at every
version the component pins, a later one included.**

The check reads the compile and runtime classpaths alone, which is what the component is built
against and ships with. The other configurations hold the tools of the build.

An entry states a judgement about a package and an advisory. The versions an advisory affects are the
advisory's to state, so a pin that moves out of its range stops matching by itself, and an entry that
matches nothing is named on the row.

## Considered Options

- **A pinned `osv-scanner`.** It asks the same database. It reads every configuration of a lockfile,
  so lydite would have to hand it filtered copies. It reads its own ignore file from the scanned
  tree, which would need a referral veto. It is also a tool to pin, download and verify.
- **An ignore entry scoped to a version.** Every bump of the package would ask for the same judgement
  again while the advisory's range still covers it.
- **Resolve the dependencies by running Gradle.** That runs the change's own build inside the scan,
  for a set the lockfiles already state.

## Consequences

- The name and version of every checked dependency, private ones included, is sent to `api.osv.dev`.
- lydite cannot tell a complete answer that names nothing from a true one: OSV is trusted for that.
- A scan with a locked Kotlin component fails when OSV does not answer.
- A version that moves within an advisory's range stays accepted under an existing entry, and the
  row's note is where that shows.
- A module outside the component's directory is not seen, and a lockfile under a name of the build's
  own choosing is not read, so its module is `unmeasured`.
