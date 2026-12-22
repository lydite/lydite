# Linters: Biome, and only Biome

> **The reference for `internal/typescript`** — Biome, and why it is the only TypeScript linter.

Biome backs the TypeScript check. `typescript.linter` accepts `biome` and nothing else; the
retired `eslint` value is **rejected** by `config.validateLinter` with an error naming the
removal, rather than accepted and quietly run under Biome. A repo that set that key stated
which rule set it gates on, and switching it silently would change what the scan measures
while every run still reported a pass — the same reason an unknown value is rejected rather
than defaulted. `LinterESLint` stays defined for no purpose but to be recognised and refused.

**Biome is not a replacement for `eslint-plugin-security` — Semgrep is, and it already ran.**
Biome's `security` group is six JSX/eval/secret rules (`noBlankTarget`,
`noDangerouslySetInnerHtml`, `noDangerouslySetInnerHtmlWithChildren`, `noGlobalEval`,
`noScriptUrl`, `noSecrets`), of which only `noGlobalEval` coincided with anything the plugin
had; lydite additionally gates on the **`correctness`** group, so the TypeScript check is not
"security findings only" the way the others are. Measured against a fixture carrying all four
classes, Semgrep at `config: auto` covers `detect-child-process` (with taint — it names the
tainted argument) and `detect-non-literal-fs-filename` (as a path-traversal finding), partly
covers `detect-unsafe-regex` (dynamic patterns via `detect-non-literal-regexp`, but no static
ReDoS analysis of a literal), and does not cover `detect-object-injection` at all. Several of
those Semgrep rules are ports of the ESLint ones and are stronger than the originals. The real
gap is `detect-object-injection` — the plugin's most commonly disabled rule — plus
literal-pattern ReDoS. Do not rebuild either as a Biome GritQL plugin: GritQL matches syntax
against the CST with no dataflow or taint, so it could only produce a weaker copy of what
Semgrep already does. See [ADR 0008](../../docs/adr/0008-biome-as-the-only-typescript-linter.md),
and [ADR 0005](../../docs/adr/0005-optional-biome-linter.md) for the opt-in it supersedes.

**Why it went.** ESLint's TypeScript support is a *compiler* dependency, not a linter one:
`@typescript-eslint/parser` declares `typescript` as a peer with an
upper bound (`>=4.8.4 <6.1.0`), so lydite's own pin manifest had to carry a `typescript`
inside that window, and the window moves only when upstream ships support for a new compiler.
`internal/typescript`'s package doc had recorded exactly this hazard — and a Dependabot PR
bumped `typescript` across the ceiling anyway and merged, after which `npm ci` on the
committed lockfile failed with `ERESOLVE` and every consumer with TypeScript got an install
error instead of a lint result. CI stayed green throughout, because at the time lydite's own
repository had no TypeScript to scan: its only `package.json` files were the pin manifests, which
are not components, so the self-scan could not reach that code path. `source/cloud-services/`
now can, which is why that workspace declares no `@cloudflare/workers-types` — wrangler puts a
peer range on it and the failure class would be identical. Biome parses TypeScript with its
own Rust parser and depends on no compiler package, so `biome-pin` has no peer range to cross
and the failure class does not exist for it.

**This is a claim about linting, and `internal/typescript/api-extractor-pin/` does not
complicate it.** That pin, beside `biome-pin` in the same package, carries its own locked
`typescript` dependency — but it backs the `api_surface` comparison
([ADR 0040](../../docs/adr/0040-an-undeclared-go-api-break-fails-and-a-declared-one-is-referred.md)'s
amendment), a different gate from the one this file governs, and its `typescript` version is
api-extractor's own, not one lydite chose or a repository's own version can cross. Biome's own
lint still needs no `typescript` package and still cannot be broken by one.

lydite writes its bundled `biome.json`, as `lydite-biome.json`, into a fresh
`<component>/.lydite-biome-*` directory for
each run, passes that file with `--config-path`, and removes the directory afterwards (`withBiomeConfig`).
The config sits inside the component because Biome applies its parser options,
`css.parser.tailwindDirectives` among them, only to files inside the project the config sits in:
from outside it, Tailwind stylesheets report `parse` errors. `files.includes` excludes no
`.lydite-biome-*` directory, so source a repository puts under that name is linted. A directory a
killed run leaves behind holds only the config, under a name Biome does not discover, and linting it
reports nothing.

A component that refuses the write (no permission, or a read-only filesystem) gets the directory in
the system temporary directory instead, so it is still linted. Lint rules and `files.includes` apply
from there and parser options do not, so a Tailwind stylesheet in such a component reports `parse`
and fails the row. Biome also reads no nested config from there: a `"root": false` exclusion does
not apply, so what it excludes is linted, and a nested root configuration does not abort the run.
Any other failure to create the directory is a crashed row.

Four things about the Biome integration are established against Biome directly rather than
from its docs, on the pinned **2.6.10**. `biome.json`'s `$schema` URL must be bumped with
the pin — `TestBiomePinMatchesConfigSchema` fails the build otherwise, the same mirror guard
`internal/golang/pins_test.go` provides for the Go constants.

- **`files.includes` negations work from the config's own subdirectory.** An `eval` inside `dist/`,
  at any depth, is not reported, because `**`-prefixed negations are depth-agnostic. They are doing
  real work: with them removed, Biome lints `dist/`. `TestBiomeConfigIgnoresMatchesDefaultSkipDirs`
  guards the list.
- **`--config-path` beats the scanned component's own root `biome.json`.** A project config setting
  `linter.enabled: false` or `"security": "off"` is ignored, so lydite's verdict doesn't vary with
  what the target repo declares there — the same stance `internal/typescript`'s doc comment takes
  generally.
- **A nested `biome.json` or `biome.jsonc` with no `root` key, or `"root": true`, aborts the
  run** with "Found a nested root configuration" and nothing linted. `--config-path` does not
  suppress this for a config inside the component. `lintDirBiome`'s `biomeNestedRootConfig` branch
  turns the message into a failing, crashed row that says to add `"root": false` and
  `"extends": "//"`. A leftover `.lydite-biome-*` directory does not trigger it, because its config
  is named `lydite-biome.json`.
- **A nested config declaring `"root": false` is *merged* into lydite's config** for the files
  under it. This is how a subdirectory states its own exclusions: `"files": {"includes": ["**",
  "!**"]}` leaves its subtree unlinted. Its rules fire in the run too, and `reportableBiome`'s
  category filter drops any outside `security` and `correctness`. The limitation in the other
  direction cannot be closed from here: a nested config can set `"security": "off"` and silently
  narrow what lydite checks. It also needs `"extends": "//"` to inherit lydite's parser options;
  under a bare `{"root": false}` a Tailwind stylesheet reports `parse` errors.

**A check whose findings never stream, or whose only stream is its own raw JSON, must set
`executil.Result.Detail`.** `executil.Run` streams every tool's stdout/stderr live, so for gosec
and Semgrep the findings are on the terminal and in the job log before anyone reads the `Result`.
Biome's report never streams at all: it goes to a file via `--reporter-file` so its own chatter
cannot corrupt the JSON, so nothing reaches the terminal and `Output` holds no findings. clippy,
cargo-audit and cargo-deny stream something, but it is the tool's own JSON rather than text a
developer could read, so `Detail` renders the claim and each finding's own `Finding.Detail`
instead of leaving a reader to parse the log by hand. `internal/app/scan.go`'s `report` prints
`Detail` under a failing check — without it a developer sees a bare `✗ biome(.)` row and has to
re-run the pinned toolchain by hand to learn why, and the PR comment carries nothing at all.
Detail lines are **indented**, and that is
load-bearing rather than cosmetic: a finding quotes source, which can contain anything the
source contains — including something shaped like a verdict — and indentation is what stops
it from beginning a line the way a status row does.

`recommended: false` in the bundled `biome.json` is not tidiness — without it Biome's default
preset enables `style` and `suspicious` too, and lydite would start failing PRs over opinions it
never agreed to enforce. The formatter and assist are explicitly disabled for the same reason:
lydite is not a formatter and must never report a formatting diff as a finding.

