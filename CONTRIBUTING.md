# Contributing to lydite

## Pull request titles

Pull request titles follow [Conventional Commits](https://www.conventionalcommits.org/):

```
type(scope): subject
```

- `type` says what kind of change it is: `feat`, `fix`, `docs`, `refactor`, `test`, `perf`,
  `build`, `ci` or `chore`.
- `scope` is optional and names the part that changes, such as `cli`, `report` or `typescript`.
- `subject` says what the change does, in lower case, with no full stop at the end.
- A breaking change has `!` before the colon: `feat(cli)!: …`.

| Instead of | Write |
|---|---|
| `Report an interrupted mutation baseline as interrupted, not failed` | `fix(cli): report an interrupted mutation baseline as interrupted` |

Pull requests are squash-merged, so the title becomes the commit subject on `main`. CI checks it,
and editing the title runs the check again. Use the same format for your commits.

## Test your change with lydite

This repository tests itself with lydite. You need [pipx](https://pipx.pypa.io), which lydite uses to
install Semgrep and ShellCheck. Then install lydite:

```sh
curl -fsSL https://github.com/lydite/lydite/releases/latest/download/install.sh | sh
```

Then run these from the repository root before you open a pull request:

```sh
lydite test --dir . --affected   # the suites your change could have broken, with coverage
lydite scan --dir .              # code-quality and security checks
```

`.lydite/components.yml` declares what runs and with which arguments. Drop `--affected` to run every
suite, or name one with `--component`, such as `--component cli`.

CI also lints the CLI, which lydite does not. Run this from `source/cli`:

```sh
golangci-lint run ./...
```

A bare `go test` or `vitest` is fine while you work, but it does not replace these two commands.

The CLI is built with `CGO_ENABLED=0`, so a change must not need cgo.

## Pull requests

- Say in the description what the change does and why, and link the issue it closes.
- Add a test for new behaviour. For a bug fix, add a test that fails without the fix.
- Write comments that describe the code as it is, not how it changed. Leave pull request numbers
  and change history to the description and `git log`.
- The `lydite/referral` status can stay pending on a change that needs a person to read it. A
  maintainer clears it.

## Design documents

Read the one that covers your change:

- [Architecture](docs/ARCHITECTURE.md): module boundaries and dependencies
- [Threat model](docs/THREAT_MODEL.md): secrets, untrusted input and network access
- [Design](DESIGN.md): anything a user sees
- [Decision records](docs/adr/): why things are the way they are

## Security

Do not report a vulnerability in a public issue or pull request. Follow [SECURITY.md](SECURITY.md).
