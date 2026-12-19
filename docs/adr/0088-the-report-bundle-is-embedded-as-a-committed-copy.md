# The Report bundle is embedded as a committed copy

> **Superseded by [ADR 0089](0089-the-report-bundle-is-built-in-the-release-and-a-placeholder-is-committed.md).** The bundle is built in the release and a placeholder is committed.

`lydite report` writes a page built from the Report app in `source/web/report`, a Vite and React
project. The page is the built bundle with the run's data inlined, so the binary has to carry the
bundle. [ADR 0010](0010-repo-topology.md) fixes that `go build` needs no Node, and a binary built
from a fresh clone must contain a working page.

## Decision

The built `source/web/report/dist/index.html` is committed, and a byte-identical copy lives at
`source/cli/internal/reportbundle/index.html`, which that package embeds with `go:embed`.

Three guards keep the copy honest:

- `source/web/scripts/bundle-hash.sh --write` copies `dist/index.html` to the embed path and
  records the inputs and dist digests in `source/web/bundle.sha256`; `--check` and
  `--check-against` fail when the copy is missing or differs from `dist/index.html`.
- `reportbundle`'s Go test fails when the embedded bytes differ from `dist/index.html`, when
  they disagree with the recorded dist digest, or when they exceed the 1 MiB cap. This is the
  guard that blocks a merge: `ci-test.yml` runs it and `ci-gate` needs that workflow, whereas
  `web-bundle.yml` is outside `ci-gate`'s `needs` and so only reports.
- The reviewer owns the `dist/` diff whenever it moves, since nothing without a rebuild can
  verify that `dist/` is what the inputs produce (ADR 0010).

## Alternatives refused

- **Building the bundle in `go generate` or in CI only.** Either needs Node and a Vite build
  before the Go build, which ADR 0010 rules out, and a plain `go build` would embed a stale or
  absent page.
- **A gitignored embed.** A fresh clone has no file to embed, so `go build` fails until someone
  builds the web workspace first.
- **Fetching the bundle as a release asset.** The binary would depend on the network or on a
  prior release to build, and a commit between releases would embed the previous release's page.
