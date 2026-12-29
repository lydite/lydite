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
cannot pass. The component's checks still run, because what they find is worth reading, and one that
cannot compile states its own failure. None of them counts as a whole answer: gosec runs cleanly over a
package that was never generated, and recording that would resolve findings that are still open. The
document's `crashed` list names each of them, and their rows keep the status they answered. A failed
teardown marks nothing, since the checks have answered by then. A setup that succeeds adds no row,
because a passing row reads as a check that looked at the code.

A clippy row that failed before rustc said anything quotes cargo's stderr, which is the only place a
missing library or a dead build script is named.

## After every check that needs no setup

Semgrep, gitleaks and the language checks of every component whose setup does not run are finished
before the first setup starts. They need nothing a setup makes, and a setup is the change's own code:
run first, it could rewrite the files they read, or replace the `semgrep` on `PATH` and the scanners in
lydite's tool cache. A component is checked in that first part wherever it is declared, so one that
relies on what an earlier component's setup makes has to declare its own.

That leaves this open, and the owner accepts it:

- An opted-in component's own language checks, those of the opted-in components after it, and every
  component's licence gate run after a setup. It can change the tree they read and the tools they use,
  their cached binaries included, and so forge what they answer. Setup exists to change what its own
  component's checks read, so no order closes this.
- Where `~/.cache/lydite`, or a directory on `PATH` the scan's user can write, is kept between runs, a
  scanner planted there is run by later scans. That holds for every kind of scanner, Semgrep and
  gitleaks included, and for the scans of other repositories that share the directory.
- The report document is saved after every setup, in the tree. A process a setup leaves running can
  rewrite it, Semgrep's and gitleaks's rows included, before it is published or recorded. The scan's
  exit status and the report it prints come from memory, so the scan still fails.

## Who stops what a setup starts

`make gen` is a tree of processes. When a scan is cancelled, teardown must not run beside what is left
of that tree, or it removes files that are then written again. Whether lydite has a controlling
terminal decides who stops the tree:

- **With none,** as in CI, each command leads its own process group. Cancelling the scan kills that
  whole group before the next command starts, teardown included.
- **With one,** the command shares the terminal's foreground group. A `sudo` in it can ask for a
  password, which the kernel stops in any other group, and Ctrl-C is sent to everything it started.

Either way, what a command leaves running once it has exited is not killed, since a setup may start a
server for the checks.

Three cases stay open. With a terminal, a signal sent to lydite's process alone (`kill <pid>`) stops the
command and not what it started. With a terminal too, a command the setup starts with `&` ignores
Ctrl-C, because `sh` starts it that way, unless the program handles the signal itself. In both, teardown
waits at most five seconds for a process that holds the command's output, and not at all for one that
does not, so it can run beside that process and has to stop it. And a process that moves itself to
another group or session is not killed with the first.

Giving the command its own group and making that the terminal's foreground one, as a shell does, was
rejected. Ctrl-C would then stop the setup without reaching lydite, and Ctrl-Z would stop the setup
and leave lydite waiting for it.

## Not in the scan that is evidence

`lydite scan --dependencies-only` is what a `versions:` exemption rests on, and it runs in a job kept
away from anything the change's own code could write. A setup is such code, and so is the install
script of a dependency it installs, which is the very thing a version bump changes. Running it there
would let a change write its own evidence. A component whose advisory check cannot answer without its
setup therefore gives no evidence, and its change goes to a person.

## Consequences

- A setup before the scan runs wherever `lydite scan` runs, on a developer's machine as in CI, as
  `lydite test` already does. One that installs packages installs them there.
- The scan job runs more of the repository's own commands. Setup and teardown get the component's
  environment and a fixed list of ambient variables (a home, caches, proxies and certificates), not the
  job's, so `SEMGREP_APP_TOKEN` is not in it. A setup that needs another variable declares it in `env:`,
  even where `lydite test` passes it through.
- A proxy's URL can carry a user and password, so `HTTP_PROXY`, `HTTPS_PROXY` and their lower-case
  spellings are dropped when the value contains `@`, and a warning names each one dropped. A setup that
  downloads through such a proxy then fails with its own network error. It needs a proxy whose URL holds
  no credential.
- A setup may leave a process running for the checks, and `teardown:` stops it. One that still holds the
  command's output is waited on for five seconds, then its output is closed and a warning says to
  redirect it. Until it is redirected, that process's next write fails, which ends most programs.
- That list is not a boundary, and the owner accepts what passes it. The build scripts clippy compiles
  still inherit the job's environment, and a process of the same user, a setup's included, can read
  lydite's own from `/proc`, `SEMGREP_APP_TOKEN` with it, and whatever
  token a checkout left in the tree. A job that scans a component with a setup should hold no credential
  it can do without, a write token above all.
- What a setup or teardown printed is in the log, whether or not it failed, and so is what a build script
  printed as the build failed. A failing one's output is in the report and the pull request comment too.
  Either can hold a credential of the job's, if the command printed one. The owner accepts that too.
- Setup prepares the language checks only. `teardown:` runs before the licence gate, and that gate
  compares against a merge-base worktree where no setup runs. Under a stated licence policy, a Go
  component whose packages do not load without its setup gets an unmeasured licence row naming
  `go list`'s error, as it does without the key.
- The setup starts none of the component's `compose:` services.
- A repository whose scan job reads this key needs a lydite that knows it: an older one refuses an
  unknown key.
