# `source/web` — the front-end workspace

A pnpm 12 workspace (`packageManager` and `engines.node` in the root `package.json`) holding
lydite's front-end packages. `pnpm-workspace.yaml` names its members: `report` and `packages/*`.

- `report/` — `@lydite/report`, the Report app: React 19 + Vite + TypeScript. It mounts through
  `<Vipengele>` from `@vipengele/react` (wrapper `report/src/theme/LyditeRoot.tsx`), builds on
  `@vipengele/react-ui`, and takes its dark-only tokens from `docs/design/tokens.md`
  (`report/src/theme/tokens.ts`, `theme.ts`). Geist and JetBrains Mono are self-hosted through
  `@fontsource-variable/*`. It is private and never published; its build is `report/dist/`.
- `packages/` — libraries the Report renders through, one directory per package, each with its own
  `package.json`, `src/` and suite. A package added there joins the
  workspace and the bundle guard's inputs without any list being edited. `sdk/` is
  `@lydite/sdk`: the TypeScript types of the documents lydite publishes, generated from
  the JSON Schema in `source/cli/schema/v0`, with their derivations. It is lydite-specific because it
  models lydite's own wire documents; its Result/failure shape is a candidate for
  `vipengele/typescript`. `react/` is `@lydite/react`: a provider and hooks that read lydite's data
  through a `DataSource`, and the widgets the Report and the console share. Whether a package is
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
- [`ci.md`](../../agentic/references/ci.md) — `web-bundle.yml`, which checks the committed bundle.

The Report builds to one `report/dist/index.html`, its script, styles and data
inlined, and that bundle is committed, embedded in the binary by `lydite report` through
`source/cli/internal/reportbundle` ([ADR 0088](../../docs/adr/0088-the-report-bundle-is-embedded-as-a-committed-copy.md)), and guarded by `scripts/bundle-hash.sh`
and `bundle.sha256` ([ADR 0010](../../docs/adr/0010-repo-topology.md)), which records two digests,
`inputs <hex>` and `dist <hex>`. The inputs digest covers `pnpm-workspace.yaml`, the root
`package.json` and `pnpm-lock.yaml`, plus, for every package `pnpm-workspace.yaml`'s `packages:` globs name (read from the file, never by running pnpm), its
`package.json`, `src/**`, `index.html`, `vite.config.ts`, `tsconfig.json` and `tsconfig.build.json` where present — so an edit under any
package's `src/`, a test included, needs a rebuild and a re-record. Every mode also refuses a `dist/`
holding a file other than `index.html`, an `index.html` over 1 MiB, or a `<script src>`,
`<link href>` or `<img src>` outside inline script, style, title and textarea bodies that points
at another file or a URL, reading each tag's attributes one name-value pair at a time and only the
first of a duplicated name, as HTML does (a quote opens a value only after a name and `=`). Each of
those bodies ends at the first close tag of its own name followed by whitespace, `/` or `>`, as
HTML ends it. It refuses any HTML comment outside those bodies and quoted attribute values rather
than parse where the comment ends, and likewise any `xmp`, `iframe`, `noembed`, `noframes`,
`noscript` or `plaintext` element, any end tag carrying attributes, and any tag it cannot read the
way HTML does (a quote in an attribute name, an unterminated quoted value). It refuses any `<base href>`, because a base redirects every in-page and relative
reference on the page. `--write` refuses a symlinked `bundle.sha256` and replaces the file with a
`rename(2)` of a temp file rather than writing into it. It does not read CSS `url()` or `@import`, `style` attributes, or the `src` or `srcset` of
any other element, so the reviewer owns those in the `dist/` diff. `scripts/bundle-hash.test.sh`
exercises each refusal and `web-bundle.yml` runs it. The dist digest covers every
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
scripts/bundle-hash.sh --write  # re-record both digests in bundle.sha256 and refresh the embedded copy after a build
scripts/bundle-hash.sh --check  # fail unless both recorded digests match; CI on main
scripts/bundle-hash.sh --check-against origin/main  # --check, then fail if dist moved alone; CI on a PR
```

Front-end and library code reuses the vipengele platform; see
[the rule](../../agentic/rules/reuse-vipengele-before-building-ui-or-library-code.md). Only a
component specific to lydite's domain lives here.
