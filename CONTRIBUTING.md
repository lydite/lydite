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

## Build and test

### CLI (`source/cli`)

You need the Go version that `source/cli/go.mod` names. Run these from `source/cli`:

```sh
tags='grammar_subset grammar_subset_rust grammar_subset_typescript grammar_subset_tsx grammar_subset_python'
go build -tags "$tags" ./...
go test -race -tags "$tags" ./...
golangci-lint run
```

Keep the build tags on `go test`. A bare `go test` embeds every grammar, so it cannot catch a
missing tag.

The binary is built with `CGO_ENABLED=0`, so a change must not need cgo.

### Web packages (`source/web`)

You need the Node and pnpm versions that `source/web/package.json` names.

```sh
pnpm install --frozen-lockfile
pnpm -r test
pnpm -r typecheck
```

### Workers (`source/cloud-services`)

You need the Node version that `source/cloud-services/package.json` names.

```sh
npm ci
npx vitest run
```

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
