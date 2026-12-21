# `source/web` — the front-end workspace

A pnpm 12 workspace (`packageManager` and `engines.node` in the root `package.json`) holding
lydite's front-end packages. `pnpm-workspace.yaml` names its members: `report` and `packages/*`.

- `report/` — `@lydite/report`, the Report app: React 19 + Vite + TypeScript. It mounts through
  `<Vipengele>` from `@vipengele/react` (wrapper `report/src/theme/LyditeRoot.tsx`), builds on
  `@vipengele/react-ui`, and takes its dark-only tokens from `docs/design/tokens.md`
  (`report/src/theme/tokens.ts`, `theme.ts`). Geist and JetBrains Mono are self-hosted through
  `@fontsource-variable/*`. It is private and never published; its build is `report/dist/`, which is not committed.
- `packages/` — libraries the Report renders through, one directory per package, each with its own
  `package.json`, `src/` and suite. A package added there joins the
  workspace without any list being edited. `sdk/` is
  `@lydite/sdk`: the TypeScript types of the documents lydite publishes, generated from
  the JSON Schema in `source/cli/schema/v0`, with their derivations. It is lydite-specific because it
  models lydite's own wire documents; its Result/failure shape is a candidate for
  `vipengele/typescript`. `react/` is `@lydite/react`: a provider and hooks that read lydite's data
  through a `DataSource`, and the widgets the Report and the console share (the Overview's trend
  chart, tiles and what-changed feed among them, charted through `@vipengele/react-charts`, a peer
  dependency; the sdk's `derive/` computes what they show). The Findings tab's severity table, rule
  links, filters and their URL-fragment codec live in the sdk's `findings/`, and fingerprints are
  hashed by a synchronous SHA-256 in `derive/` because `crypto.subtle` is absent in an insecure
  context. The Components tab's per-component derivations (trends, mutation outcomes, CRAP
  functions) are the sdk's `derive/components.ts`, shown by `ComponentPanel`. The Report's tabs are selected from the
  URL fragment (`#/<id>`) through `useFragmentTab`, and the Components tab's component from
  the same fragment (`#/components?c=<name>`). Whether a package is
  published is its own `private` flag: a package that is not `private` is published, and one that
  is stays internal to the workspace. `@lydite/sdk` and `@lydite/react` are not `private`: the
  workspace resolves their source (`main`/`exports` point at `src/`), and `publishConfig` points at
  the built `dist/` (`tsc -p tsconfig.build.json`). No workflow in this repository publishes either.

Every member is declared as its own `component` in `.lydite/components.yml` (vitest with
`coverage-v8`; `report`, `react` and `sdk`), and installs once because they all resolve this workspace
root through `nodedeps`. `react` is invalidated by `sdk`, and `report` by both, through `depends_on`.

Read, before changing:

- [`design.md`](../../agentic/references/design.md) — the brand and tokens the UI follows.
- [`components.md`](../../agentic/references/components.md) — how the workspace's components are declared,
  installed (through `nodedeps`) and gated.
- [`quality-history.md`](../../agentic/references/quality-history.md) — the ledger the Report
  shows.
- [`toolchains.md`](../../agentic/references/toolchains.md) — the Node and pnpm runtimes lydite
  provisions.
- [`ci.md`](../../agentic/references/ci.md) — `toleo-build.yml`, which builds the bundle into the release binaries.

The Report builds to one `report/dist/index.html`, its script, styles and data inlined. It is not
committed. `source/cli/internal/reportbundle` embeds a placeholder page, and the release build
(`toleo-build.yml`) copies the built file over it before compiling, so a release binary carries the
real dashboard and any other build carries the placeholder
([ADR 0089](../../docs/adr/0089-the-report-bundle-is-built-in-the-release-and-a-placeholder-is-committed.md)).
To see the real dashboard from a local build, build the workspace and copy `report/dist/index.html`
to `source/cli/internal/reportbundle/index.html`; do not commit that copy.

```sh
pnpm install --frozen-lockfile  # from source/web: one install for every package
pnpm -r test                    # vitest run in each package
pnpm -r typecheck               # tsc --noEmit in each package
pnpm --filter @lydite/report build  # writes report/dist/, which is not committed
```

Front-end and library code reuses the vipengele platform; see
[the rule](../../agentic/rules/reuse-vipengele-before-building-ui-or-library-code.md). Only a
component specific to lydite's domain lives here.
