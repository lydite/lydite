# The commands run on vipengele cli/core in `internal/app`, and a referral exits 4

lydite's commands are `spec.Command`s from vipengele's `cli/spec`, run by the `cli/core` App, and
no lydite package imports cobra. They live in `internal/app`, a package `cmd/lydite/main.go`
calls with its version, commit and date; `main.go` is nothing else. `lydite update` is vipengele's
own `update` command, wired in `internal/selfupdate`.

## Exit codes

`cli/core` reserves exit 2 for a command line it refuses and will not register a verdict under it
(vipengele ADR-0015). lydite's referral exited 2, so a referral moves:

| Code | Meaning |
|---|---|
| 0 | pass |
| 1 | fail, or an error no verdict explains |
| 2 | usage: an unknown flag, a value a flag's type rejects, a flag missing its value, an argument a command takes none of |
| 3 | incomplete |
| 4 | refer |
| 130 | interrupted |

A usage error exits 2 where any non-`ExitError` exited 1 before. A verdict leaves a command as a
`ui.ExitError`, which `internal/app` marks as already reported so the App exits on its code and
prints nothing further: a referral asserts nothing is wrong with the tool, and `lydite: exit
status 4` would say it did.

## Why the commands sit in `internal/app`

The commands were `package main`, which no stage could import. In `internal/app` they are an
ordinary package, and what stops a stage importing a command's type is an import cycle: `internal/app`
imports every stage. The rule is unchanged in effect, and the stage-owned boundary types still hold
for their other reason, which is that a stage typed on its owner's document would change whenever
the owner does.

## Update verification

`lydite update` is delegated to vipengele's `update`, configured in `internal/selfupdate`. The
release's `checksums.txt` must carry a minisign signature that verifies under the release key
embedded from `internal/selfupdate/minisign.pub`; `AllowUnsigned` is off, so a release without a
signature is refused and never taken on its checksum alone. Rotating the key goes through the
`WithTrustedKeys` option, which replaces the embedded key with the keys it names. The asset names
`{name}_{version}_{os}_{arch}` (a raw binary, no archive) and `checksums.txt` are unchanged.

The background update check never prints after an error or a referral: `afterSuccess` hands the
update library's post-run hook an already cancelled context, which abandons the check, so a notice
cannot bury the verdict on a run's last line. `LYDITE_NO_UPDATE_CHECK` opts out. Its state moves
to the XDG state directory as `update-state.json`; the old `os.UserCacheDir()/lydite/update-check.json`
is not read and is left orphaned.

## What changes for a consumer

- A referral exits 4, and the `exit` field of `review.json` reads 4. A workflow that treats 2 as a
  referral treats a usage error as one and a referral as a failure.
- `--json` and `--no-color` are app-wide. Before, `threads` hard-coded both to false and `clearance`
  wrote with `asJSON=false`; every command now accepts both.
- Colour follows `spec.ColorAllowed`: off under `NO_COLOR` or `LYDITE_NO_COLOR` and when the output
  is not a terminal.
- cobra's automatic `completion` and `help` commands are gone. `--help` remains.
- The removed `coverage` command declares its five old flags (`--source`, `--tests`, `--go-report`,
  `--rust-report`, `--rust-lcov-report`) so it can refuse each by name. A flag outside those five is
  a usage error.
- `--base-branch` and `--base-sha` are exclusive, enforced by the spec as a usage error (exit 2)
  before the command runs.
- The root `--help` loses its one-line description. `lydite version` prints the version and commit
  as text; the date is in `--json` only.
- An interrupt cancels the App's context: the first SIGINT or SIGTERM cancels it and a second exits
  130. `test` no longer installs a handler of its own, and `scan` has none.

## Considered options

- **A throwaway cobra to `cli/core` bridge.** It would let each command move one at a time, and it
  would leave the middle of the migration red: two parsers answering for one command line, with
  exit codes and flag errors differing by which side a command was on.
- **Keep the commands in `cmd/lydite`.** `package main` is not importable, so every test that
  drives a command from outside, and the surface golden that captures every command's flags and
  exit codes, would have to live in the one package that cannot be a dependency.
- **Keep a referral at exit 2 and register it anyway.** `cli/core` refuses to register 2; it is
  the code every other tool on the framework gives a bad command line, and a CI step cannot tell a
  mistyped flag from a referral.

## Consequences

The dependencies are `cli/core` v0.4.0 and `cli/spec` v0.3.0. `cli/spec` v0.2.0 has no string-slice
or duration flags, which `--component`, `--timeout` and `--deadline` need. `cli/core` requires
cobra itself, so it stays in `go.mod` as an indirect dependency.

`lydite/actions` (`review/action.yml`, `lydite-referral-publish.yml`) and `reusable-lydite*.yml`
in `gt` read the referral exit code and must treat 4 as a referral. Historical ADRs that name
`cmd/lydite` or a referral's exit 2 stay as the record of what was decided then;
[ADR 0072](0072-a-reviews-verdict-is-decided-once-in-reviewdecision-and-the-report-renders-it.md)
and [ADR 0076](0076-business-logic-runs-as-a-flow-and-the-cli-keeps-its-own-concerns.md) point here.
