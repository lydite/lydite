# A component opts its setup into the scan

clippy, gosec and govulncheck compile what they check. Some code does not compile from a checkout
alone: a Tauri shell needs system libraries, and its build script refuses to run until the files it
embeds exist. `lydite test` runs the component's `setup:` before the suite, so the suite passes, while
`lydite scan` runs nothing before its checks, so clippy fails on code with nothing wrong in it.
[#564](https://github.com/lydite/lydite/issues/564) asks for a way out.

**A component declares `setup_before_scan: true`, and `lydite scan` runs its `setup:` before its
checks and its `teardown:` after them. Without the key nothing changes. A `--dependencies-only` scan
runs neither.**

## The existing commands, not a list of packages

A `system_packages:` key naming apt packages was the issue's own proposal. It covers one of the two
things the motivating component lacks: with every library installed, the build script still stops on a
binary and a page that other parts of the repository build. The component already states both steps in
`setup:`, and a second key would restate one of them, tied to one package manager, with a name
validator to maintain. A separate list of scan setup commands was rejected for the same restating.

## Opt-in

Running `setup:` before every scan was rejected. Most setups are migrations and fixtures that no
check needs, some need a service the scan does not start, and every repository would pay for them on
every scan. The component that cannot compile without its setup is the one that knows.

## What a failure says

A setup command that fails is a failing `setup(<name>)` row with the end of its output, so the scan
cannot pass. The component's checks still run: an advisory check reads a lockfile and has a whole
answer, and one that cannot compile states its own failure. A setup that succeeds adds no row, because
a passing row reads as a check that looked at the code.

A clippy row that failed before rustc said anything quotes cargo's stderr, which is the only place a
missing library or a dead build script is named.

## Not in the scan that is evidence

`lydite scan --dependencies-only` is what a `versions:` exemption rests on, and it runs in a job kept
away from anything the change's own code could write. A setup is such code, and so is the install
script of a dependency it installs, which is the very thing a version bump changes. Running it there
would let a change write its own evidence. A component whose advisory check cannot answer without its
setup therefore gives no evidence, and its change goes to a person.

## Consequences

- A setup before the scan runs wherever `lydite scan` runs, on a developer's machine as in CI, as
  `lydite test` already does. One that installs packages installs them there.
- The scan job runs more of the repository's own commands. It already compiles and runs the
  repository's build scripts in the same environment, and it holds no write credential.
- The setup starts none of the component's `compose:` services.
- A repository whose scan job reads this key needs a lydite that knows it: an older one refuses an
  unknown key.
