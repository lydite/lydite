# `source/web` — the front-end workspace

A pnpm 12 workspace (`packageManager` and `engines.node` in the root `package.json`) holding
lydite's front-end packages. `pnpm-workspace.yaml` names its members: `report` and `packages/*`.

- `report/` — `@lydite/report`, the Report app: React 19 + Vite + TypeScript. It mounts through
  `<Vipengele>` from `@vipengele/react` (wrapper `report/src/theme/LyditeRoot.tsx`), builds on
  `@vipengele/react-ui`, and takes its dark-only tokens from `docs/design/tokens.md`
  (`report/src/theme/tokens.ts`, `theme.ts`). Geist and JetBrains Mono are self-hosted through
  `@fontsource-variable/*`. `report/src/ledger/` and `report/src/auth/` are reserved for the
  browser ledger reader. It is private and never published; its build is `report/dist/`.
- `packages/` — libraries the Report renders through, one directory per package, each with its own
  `package.json`, `src/` and suite. A package added there joins the
  workspace and the bundle guard's inputs without any list being edited. `sdk/` is
  `@lydite/sdk` (private): the TypeScript types of the documents lydite publishes, generated from
  the JSON Schema in `source/cli/schema/v0`, with their derivations. It is lydite-specific because it
  models lydite's own wire documents; its Result/failure shape is a candidate for
  `vipengele/typescript`. Whether a package is
  published is its own `private` flag: a package that is not `private` is published, and one that
  is stays internal to the workspace.

Every member is declared as its own `component` in `.lydite/components.yml` (vitest with
`coverage-v8`; `report` and `sdk` today), and installs once because they all resolve this workspace root
through `nodedeps`.

Read, before changing:

- [`design.md`](../../agentic/references/design.md) — the brand and tokens the UI follows.
- [`components.md`](../../agentic/references/components.md) — how the workspace's components are declared,
  installed (through `nodedeps`) and gated.
- [`quality-history.md`](../../agentic/references/quality-history.md) — the ledger the dashboard
  reads.
- [`toolchains.md`](../../agentic/references/toolchains.md) — the Node and pnpm runtimes lydite
  provisions.
- [`ci.md`](../../agentic/references/ci.md) — `web-bundle.yml`, which checks the committed bundle.

The Report's built bundle is committed at `report/dist/` and guarded by `scripts/bundle-hash.sh`
and `bundle.sha256` ([ADR 0010](../../docs/adr/0010-repo-topology.md)), which records two digests,
`inputs <hex>` and `dist <hex>`. The inputs digest covers `pnpm-workspace.yaml`, the root
`package.json` and `pnpm-lock.yaml`, plus, for every package `pnpm-workspace.yaml`'s `packages:` globs name (read from the file, never by running pnpm), its
`package.json`, `src/**`, `index.html` and `vite.config.ts` where present — so an edit under any
package's `src/`, a test included, needs a rebuild and a re-record. The dist digest covers every
file under `report/dist/`, so `dist/` changes only by rebuilding: a hand edit not re-recorded fails
`--check`, and CI's `--check-against` also rejects a recorded dist digest that moved while the
inputs digest did not. When the inputs changed too, nothing verifies that `dist/` is what they
produce (that needs a rebuild, which ADR 0010 rules out), so the reviewer owns the `dist/` diff
whenever it moves.

```sh
pnpm install --frozen-lockfile  # from source/web: one install for every package
pnpm -r test                    # vitest run in each package
pnpm -r typecheck               # tsc --noEmit in each package
pnpm --filter @lydite/report build  # writes report/dist/
scripts/bundle-hash.sh --write  # re-record both digests in bundle.sha256 after a build
scripts/bundle-hash.sh --check  # fail unless both recorded digests match; CI on main
scripts/bundle-hash.sh --check-against origin/main  # --check, then fail if dist moved alone; CI on a PR
```

Front-end and library code reuses the vipengele platform; see
[the rule](../../agentic/rules/reuse-vipengele-before-building-ui-or-library-code.md). Only a
component specific to lydite's domain lives here.
