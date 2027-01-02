# Scanning: the declaration names the units too

> **The reference for `lydite scan`** — which units each language's checks run over.

`lydite scan` runs each language's checks over each declared component, and nothing walks the tree
for manifests. A component names a runner, the runner implies a language, and its `dir` is where
that language's checks run. See [ADR 0020](../../docs/adr/0020-scan-on-components.md).

[ADR 0056](../../docs/adr/0056-a-component-states-its-language-only-where-no-runner-implies-one.md)
relaxes "the runner implies a language": a component may declare `lang:` directly where no runner
already implies one, and the scan path reads `Component.ScanLang()` — the runner's language when
there is one, the declared `lang:` otherwise — rather than `Component.Lang()`, which stays the
runner-implied language alone and unread on the scan path. `scannedLang` (`scan.go`) reads
`internal/scanlang`'s enumeration, the one list `internal/orphan` also reads, so the two cannot
disagree about which languages lydite has a scanner for.

**A repository that declares no components is an error, not a row.** `lydite: no components
declared in .lydite/components.yml`, exit 1. An `unmeasured` row would leave the job green over an
entirely unscanned repository — a security scan that silently stopped, which is the wardnet#957
failure applied to the scanner. `lydite test` is already loud in the same situation, because every
source file in such a repository is an orphan. The cost is accepted and real: Semgrep is
root-scoped and would have run.

**A Cargo workspace is scanned once, at the component root**, and a JavaScript workspace is linted
once rather than once per nested `package.json`. That is what the build tool treats as a whole,
which is what a component is. The workspace-member resolution detection needed — a nested
`Cargo.toml` whose ancestor declares `[workspace]` is not a second unit — has no equivalent here,
because the declaration already states which directories are units.

**Rows are labelled by component name**, unconditionally: `gosec(cli)`, `cargo clippy(api)`,
`biome(web)`. `component.validate` enforces unique names and not unique directories, so the name is
the only one of the two unique by construction — and it is the token `lydite test`'s rows already
carry, so a scan row and a test row about one component are greppable together. The labelling lives
at the command and not in each language package, so one rule covers all three rather than three
that agree until one is changed.

**A component whose language has no scanner, or that states none, gets three `unmeasured` rows**, one per
gate that has nothing to run: `scan(<name>)`, `licence(<name>)` and `findings(<name>)`, each with its
own reason (no linter, vulnerability or SAST check; no dependency set to read licences from; no
finding count). A raw `command:` implies no language, so it is the usual case; Python is a language
with no scanner. Skipping it silently
would read as a component that was scanned and found clean. Semgrep and gitleaks are root-scoped, so
they still cover the component's source. See
[Components](components.md#what-a-raw-command-component-gets).

[ADR 0056](../../docs/adr/0056-a-component-states-its-language-only-where-no-runner-implies-one.md)
lets a `command:` component declare `lang:` to opt out of this treatment, and lets a component
declare `lang:` alone, naming no invocation at all — scanned and not tested. Its test-side rows
(`test`, coverage, CRAP, mutation, flaky) are `unmeasured` with a reason naming that the component
declares no suite, produced from the declaration rather than a run: `lydite test` emits them
directly when unsharded, `test merge` when folding shards, and neither schedules, shards nor locks
the component. See [Components](components.md#what-a-raw-command-component-gets).

This is
deliberately not the treatment a **disabled** language gets: `rust.enabled: false` produces no rows
at all, because that is an opt-out the repository stated rather than a check that could not run,
and a row per opted-out component trains readers to ignore the tag that exists to be noticed.

## Go is linted with golangci-lint

A Go component's `golangci-lint` row runs beside `gosec` and `govulncheck`, and fails on any
finding. The config is the nearest golangci config from the component's directory up to the scan
root, used as written; with none, `--no-config` gives golangci's `standard` set. The flags
lydite adds keep the row true to that config: every finding is reported and fails the run, no
source is rewritten and no `new` filter applies. The build tags the component's tests run with
are passed as `--build-tags`: those of its test args, or else those of the last `-tags` in
`GOFLAGS`. Test args stating an empty `-tags` build with none, and the lint's `GOFLAGS` says so
too. A report that is missing or unreadable, that
states an error, or that holds a package that did not compile is `Crashed`, and fails the row
even on a clean exit. See
[ADR 0092](../../docs/adr/0092-go-is-linted-with-golangci-lint-under-the-repositorys-own-config.md).

## Kotlin's locked dependencies are checked against OSV

A Kotlin component has one check, `osv` (`internal/kotlin`), beside the [licence gate](#kotlin-reads-each-pins-licence-from-its-pom). It reads Gradle's lockfiles and asks
`api.osv.dev` about what they pin. It installs no scanner and runs no Gradle, so a full scan and a
`--dependencies-only` one run the same check. There is no Kotlin linter or SAST check, and each
`osv` row says so. See [ADR 0095](../../docs/adr/0095-kotlin-advisories-are-asked-of-osv-directly.md).

**Modules** are the directories under the component holding a `build.gradle`, `build.gradle.kts` or
`gradle.lockfile`, and those owning a `src/` tree with a `.kt`, `.kts` or `.java` file git lists. A
build may name its script anything, so the lockfile alone marks its module. `buildSrc/`,
`build-logic/` and `node_modules/` are skipped, and so is a `build/` directory with neither a build
script nor a lockfile. Each module's `gradle.lockfile` is read, and every module needs one, the root
of a multi-module build included.

A `.kt` or `.java` file git lists below a module but under no `src/` may be that module's source, a
sample, or the source of a subproject another script configures. Only running Gradle would show
which, and lydite does not guess from a script's text. So the directory next below the module counts
as a module too, and needs a lockfile of its own.

**A directory with no dependencies of its own states it in a lockfile**: a `gradle.lockfile` holding
`empty=compileClasspath,runtimeClasspath`. Gradle writes none for a project with no classpath, such
as a root that only configures its subprojects, and leaves one written by hand in place. In a
directory with no build script, other than the component's own, it also answers for the source
below it that is under no `src/`, so one file covers a samples folder or a custom source directory.

**What is checked** is every pin in `compileClasspath`, `runtimeClasspath` or a configuration ending
in `CompileClasspath` or `RuntimeClasspath`. `buildscript-gradle.lockfile` and
`settings-gradle.lockfile` are not read by this check.

**The row fails on every advisory that is neither withdrawn nor ignored**, whether or not the change
introduced it. A module with no lockfile naming a checked configuration makes the
row `unmeasured`, naming the directory, and so does a component with no Gradle module. Advisories
found in the other modules still fail the row, and its detail names the gap. An OSV answer that is
missing or incomplete, or a lockfile that does not parse, is `Crashed` and fails the row.
Every Kotlin component of one scan shares one OSV session (`kotlin.Session`, which `RunChecks`
creates). It asks for each advisory once, however many components it is against, and one that could
not be read crashes the row of each. It also holds a 5-minute budget that only time spent on OSV
requests consumes. A slow OSV ends the row that spends it, and every later
Kotlin row that sends a request, `Crashed`, naming the budget, and does not hold the scan until its
job times out and loses the whole report.

**`kotlin.advisories.ignore`** accepts an advisory for one package (see
[Configuration](configuration.md)). The row notes each accepted advisory with its reason, and each
entry that matched none.

Five limits. A module folder outside the component's directory is not seen. A lockfile under a name
of the build's own choosing is not read, so its module reads as unlocked. A lockfile that names one
checked configuration reads as locked, whatever other classpaths the module resolves unlocked.
A module with no `build.gradle(.kts)`, no lockfile and no Kotlin or Java source is not seen.
A file under a `src/` directory counts as source of the directory holding that `src/`, so an unlocked
subproject kept under `src/` itself, with no `build.gradle(.kts)` and no `src/` of its own, is not seen.

**Shell is scanned, and is the one language off by default rather than on.** A `lang: shell`
component runs `internal/shell`'s ShellCheck over the scripts git tracks under it, failing on
every diagnostic it reports — style included — so `shell.enabled` (see
[Configuration](configuration.md)) defaults to `false` rather than joining Go, Rust and
TypeScript's default-on: a repository is entitled to declare `lang: shell` purely so the orphan
gate stops treating its scripts as unclaimed, without that declaration alone failing its build.
`offByDefaultRows` (`internal/app/scan.go`) is what tells the two apart from an ordinary opt-out: a
disabled Go/Rust/TypeScript component produces no rows at all, but an unopted-in `lang: shell`
component still renders `scan`, `licence` and `findings` as `unmeasured`, each naming
`shell.enabled` as the key that would run it — silence there would read exactly like a script
that was checked and found clean, the same failure a per-language disable is built not to produce
for a *declared* language.

`shell.go`'s `argv` passes `--norc`: ShellCheck otherwise reads a `.shellcheckrc` from each
script's own directory, every directory above it, and the user's own config, and a
`disable=all` in any of them empties the report on the machine carrying it while the committed
tree shows nothing — a developer's run and CI's would disagree with no diff to explain why. A
directive inside a script itself still applies, and vetoing it is `internal/referral`'s job, not
this one — see [Referral and clearance](referral-and-clearance.md).

**Source no component's checks reach is named on stderr**, by `internal/orphan`'s `Unscanned`.
The orphan gate is what normally makes a declared list safe to rely on and it cannot answer this:
it asks whether any component *contains* a file, because a component tests what is under it
whatever it is written in, while a scanner is per language. So a component rooted at `.` covers
every path and leaves a TypeScript directory beside it orphaning nothing while no TypeScript check
runs — and the gate belongs to `lydite test`, which a consumer can run scan without.

**For Go it asks one thing more**, and the exception is exact rather than heuristic: a nested
`go.mod` starts a separate module the enclosing module's package graph excludes, so `./...` at an
ancestor never compiles it and none of golangci-lint, gosec or govulncheck sees it. Verified against the tools —
the same G306 in a root module and in a nested one is reported once. A `go.mod` under
`testdata/` or a `.`/`_`-prefixed directory is not a boundary, for the same reason: the go
command ignores those directories, so a fixture module is not scanned by its parent either. **Rust gets no equivalent
rule**, because a `Cargo.toml` between the component root and a file may be a workspace member
cargo already covers or an unrelated crate it does not, and telling those apart means reading the
manifest; a path-shaped rule would warn about crates that are perfectly well scanned. TypeScript
needs none, since Biome walks the tree from where it is pointed.

**A `.js`, `.jsx`, `.mjs` or `.cjs` file is never a gap on its own.** That family is the extension
of build output, configuration and tooling glue in every ecosystem, so a Go repository with a
`docs/theme.js` is an ordinary Go repository rather than one carrying unscanned TypeScript. The
orphan gate keeps the full extension set because it asks whether a component *claims* a file,
which a component rooted at `.` does; this asks whether a body of source is checked by nothing,
and one `.js` cannot answer it. The cost is a JavaScript-only package going unmentioned, which is
the direction that keeps the diagnostic worth reading.

It reads git's file list, file extensions and the presence of a `go.mod`, and opens no manifest —
the orphan gate's own kind of question rather than detection under a new name: it decides nothing
about what runs, and its answer is a sentence. Excludes narrow it, because an exclude is already
the reviewable statement that a path is claimed by no component; a language switched off in
`.lydite/config.yml` is silent, because that is an answer rather than an oversight.

**A check and an install do not share an environment.** `executil.Env` carries both: `Check` is the
component's resolved toolchain plus the environment its declaration asks for, because a
repository's own build needs `SQLX_OFFLINE` or `CGO_ENABLED` to compile at all; `Install` is the
toolchain alone. `go install`, `cargo install` and `npm ci` read `GOPROXY`, `GOSUMDB`,
`CARGO_REGISTRIES_*` and `npm_config_registry`, so a declaration reaching them would choose where
lydite fetches the scanner it is about to run — without touching `PATH` — and the cache key names
the tool's version, not where it came from, so one poisoned build would outlive the run and cross
repositories on a shared `~/.cache/lydite`. A repository may say how its own code builds; it may
not say where lydite's scanners come from.

**The composed environment is named on stderr, per component, before its checks run.**
`warnDeclaredEnv` in `internal/stages/scan/checks.go` prints every variable name a component's declared
`env:` contributed to `Check`'s composed environment — never a value — in the same shape the
`.semgrepignore` warning already has (see [Semgrep](semgrep.md)): one line, on
`cmd.ErrOrStderr()`, before the tool runs, gating nothing. A declared `PATH` is named as the
path extension it is, appended after lydite's own, because that is what it becomes rather than
a plain variable; a declared key the resolved toolchain also sets is named as overridden, since
the toolchain's variables compose last and the declared value never reaches the check. A name
`steeringEnv` recognises as changing what a check does — `GOFLAGS`, `GOVULNDB`, `GOPRIVATE`,
`RUSTFLAGS`, `RUSTC_WRAPPER`, `CARGO_BUILD_TARGET`, `NODE_OPTIONS` — carries an additional mark;
the list is best-effort and not a security boundary, and nothing reads it to decide anything. It
is scoped to the per-component language checks, which is the whole of the exposure: Semgrep and
the secret scan are root-scoped and run with no declared environment at all, so there is nothing
to name for them. Nothing is refused — editing `.lydite/components.yml` is already a referral
disqualifier, so a repository steering a check through its declaration cannot merge that change
unattended. See
[ADR 0046](../../docs/adr/0046-a-components-declared-environment-is-named-in-the-scan.md).

**A component's `setup:` runs before its checks only where it declares `setup_before_scan: true`.**
`checkComponent` runs the list in the component's directory, and `teardown:` after the checks whatever
they answered. The scan starts none of the component's `compose:` services and installs none of its
dependencies, so a setup that needs either brings it itself. Two components over one directory are one
scan only when their setup before it is the same too. Two Go components that differ only in their test
build tags are two lints and one of everything else: the later one runs `golangci-lint` alone, has no
licence gate, names the covering component on an `unmeasured` `scan(<name>)` row, and lists its other
gates as crashed so a recording resolves nothing in them. `--dependencies-only` runs neither list, and no
setup tells two components apart there: its answer is evidence a change is exempted on, and a setup is
code the change controls. The reasons are in
[ADR 0091](../../docs/adr/0091-a-component-opts-its-setup-into-the-scan.md).

**Every scanner that needs no setup, the licence gate aside, is finished before the first setup
starts:** Semgrep, gitleaks, and then the checks of every component whose setup does not run, wherever each is declared. `RunChecks`
walks the plan twice for that, and each answer keeps its plan index. A component that relies on what an
earlier component's setup makes has to declare its own. What runs after a setup has no protection from
it: the opted-in component's own checks, those of later opted-in components, and every licence gate. A
scanner planted in a tool cache or `PATH` directory kept between runs is run by later scans. A process a
setup leaves running can rewrite the saved report, though not the scan's exit status.

**Setup and teardown run the change's own code, so neither inherits lydite's environment** as
`lydite test`'s setup does.

- They get `Check` and the ambient variables `setupAmbientVars` in `internal/app/scan.go` names. One
  that needs another variable declares it in `env:`.
- A proxy variable whose value contains `@` can hold a user and password, so it is dropped, and a
  warning names it. A setup that downloads behind such a proxy fails with its own network error, and
  needs a proxy whose URL holds no credential.
- This is no boundary. A same-user process can read lydite's `/proc/<pid>/environ`,
  `SEMGREP_APP_TOKEN` included, and clippy's build scripts inherit the job's environment. Give
  the job no credential it can do without, a write token above all.

**`executil.RunForegroundIsolatedEnv` decides who stops what a command starts by whether lydite has a
controlling terminal.** With none, the command leads its own process group and an interrupted scan kills
that group whole, so teardown never runs beside what is left of a setup. With one, the command shares
the terminal's group, so `sudo` can prompt and Ctrl-C is sent to everything. A command the setup started
with `&` ignores it, and a signal sent to lydite alone stops only the command, so teardown has to stop
what is left. An interrupted scan starts no further setup, and still runs the teardown of a
component whose setup had started.

**A setup can leave a server running for the checks, and `teardown:` stops it.** It has to redirect that
process's output (`./mock-registry > registry.log 2>&1 &`). A process still holding the command's output
is waited on for five seconds, then the output is closed and the scan warns and goes on. The process is
left running, but its next write to that output fails.

**A command that fails adds a failing `setup(<name>)` or `teardown(<name>)` row** carrying its last 40
lines. One that succeeds adds no row, since it checked nothing. After a failed setup the checks still
run and keep their rows, and every one is named in `crashed`, because a tool that runs cleanly over an
unprepared tree would otherwise have `lydite record` resolve findings that are still open. A failed
teardown marks nothing.

**Setup prepares the language checks only.** Teardown runs before the licence gate, whose merge-base
worktree no setup runs in, so under a stated licence policy a Go component whose packages do not load
without its setup gets an unmeasured licence row naming `go list`'s error, as it does without the key.

**The same split runs through `lydite test`'s `Prepare`,** where the distinction is whose software
is being fetched. `installNodeDeps` installs the *repository's* dependencies and gets the declared
environment — a workspace whose install needs a registry or a token said so in its own
declaration. `installCargoTools` installs *lydite's* pinned runners and gets the toolchain alone,
because `cargo install` reads `CARGO_HOME`, `CARGO_REGISTRIES_*`, `CARGO_NET_*` and
`RUSTC_WRAPPER`.

**Every check reports its findings as data, through a side channel.** The tool keeps printing
exactly what it printed before and lydite reads a structured copy purely to populate
`Result.Findings` — so `Result.Detail` stays empty for golangci-lint's, gosec's, Semgrep's,
gitleaks's and govulncheck's own findings, and what a reader needs beyond the one-line claim travels per finding
in `Finding.Detail`. Biome, clippy, cargo-audit and cargo-deny are exceptions, for two different
reasons: Biome's report goes to a file so its own chatter cannot corrupt the JSON, so nothing
streams and `Detail` is the only place its findings exist; clippy, cargo-audit and cargo-deny run
once, in JSON mode, with no second, richer terminal rendering left to duplicate, so `Detail`
renders the claim line and each finding's own `Finding.Detail` instead of sitting empty. See
[ADR 0032](../../docs/adr/0032-every-scanner-reports-its-findings-as-data.md).

**Only `govulncheck` still runs its tool twice**, because it has no output-file flag and needs a
second invocation to buy back the **verdict**: under `-format json` it exits 0 whether or not it
found anything, while the text run exits 3, so a single JSON run would report every advisory and
pass the check. `cargo clippy`, `cargo-audit` and `cargo-deny` run once, under `--message-format
json`, `--json` and `--format json`, and render `Result.Detail` from their own `Findings` instead
of buying back a second terminal rendering — clippy's diagnostic already carries `rendered`,
cargo's exact text, and audit's and deny's `Finding.Detail` was already the text beyond the
one-line claim, so there was nothing left to lose. `gosec` and Semgrep need one pass each —
`-fmt json -out <file> -stdout -verbose text` and `--json-output=<file>` both write a copy rather
than a replacement.

**The tool's own exit status decides the row**, with four exceptions. Three are tools that
under-report: gosec states a package that did not compile in the report rather than in its
status, golangci-lint's report can state an unfinished run beside a clean exit, and Semgrep
exits zero for a run whose rules would not load. The fourth is gitleaks, whose
status is accurate about what it walked and answers the wrong question once lydite scopes the
claims to the files git would carry — its row follows the claims that survive that scoping, and
the status is read only for whether gitleaks walked at all. A scan that read nothing must not
render as a clean pass, which is the failure `reportableBiome`'s `parse` and `internalError/io`
categories exist to catch. All four carry their reason in `Result.Detail`, which is the only
place a verdict lydite invented can explain itself. Every parser keeps that same stance: an
unrecognised category, level or code is reported rather than dropped, and a report that will not
parse falls back to the exit status — except gitleaks', where the claims are the authority, so an
unreadable report is a gate that could not run and fails the row saying so. A parser that
silently drops what it does not recognise is how a gate stops gating.

**`Result.Crashed` is a second, narrower answer, read from the same reports and never from the
exit code.** A row's status already tolerates "failed because it found something" and "failed
because it broke" being the same signal; `Crashed` is `lydite test record`'s way of asking the
second question alone, for a consumer that diffs one run's findings against another's rather than
just rendering a row — see [quality-history.md](quality-history.md) for `findingScope`, the
reader. Every wrapper (golangci-lint, gosec, govulncheck, Biome, cargo-audit, cargo-deny, clippy, Semgrep,
gitleaks, shellcheck, `osv` and the licence gate) sets it from what its own report says it could not
finish — a package that would not compile, a file it could not read, an install that never ran —
never from `Err`/`Ok`, for the same reason those two do not decide the row: a tool here exits
non-zero when it finds something, so a failing exit means "crashed or found something" and cannot
tell the two apart.

**A clippy run that could not build says what cargo said.** A build script that dies, for a system
library that is not installed, puts no diagnostic in the JSON stream; the cause is on cargo's stderr
alone. That text is free-form, so lydite keeps all of it and judges none of its lines: a failing run's
stderr is printed whole to lydite's own stderr, and the row's log holds it after the JSON. The failing
row's `Detail` quotes it as it stands, uncoloured, from cargo's first error where the stream states
nothing (`cargoReport`). A report too long for a row keeps `executil.TailLines` lines at each end
around a line saying how many are left out. Another crate of the workspace can report a diagnostic in
the same run: the report then starts at `error: failed to run custom build command` and follows the
diagnostics, and the row is incomplete (`Crashed`), because not every crate was linted. A comment on
the pull request lists that row's claims in place of its `Detail`, and names the log.

**A scan anchors what it found, against the lines the change touched.**
`coverage.ChangedLines` is asked once and `record` anchors each check's claims —
after `labelled` has rebased them onto the scan root, because the map is keyed
from there. Without it every claim keeps the zero anchor and the review surface
takes none of them, which is what `scan` did before: `threads.Located` reads the
anchor, and a scan that set none gave it nothing. A scan with no `--diff-base`
anchors nothing, which is correct rather than missing — it reaches no change.

**The diff base is resolved whenever `--diff-base` is given**, including when
`SEMGREP_APP_TOKEN` is set and when Semgrep is switched off. Skipping it was
right while Semgrep was its only reader; the anchor is a second one, and a
token says nothing about where gosec's claims belong. A token-bearing consumer
passing `--diff-base auto` therefore now needs `fetch-depth: 0`.

**`--dependencies-only` runs the licence gate and the advisory checks alone** (`govulncheck`,
`cargo-audit`, `osv`), with neither root-scoped scanner. It exists for the evidence a `versions:`
exemption reads: `lydite/actions` runs it in a job that restores no cache, because a cache is
writable by the jobs running the change's own code, and gosec, which type-checks by compiling
every dependency, is what needs one. It adds an `unmeasured` `scan` row naming the flag, and names
every gate it left out in the document's `crashed`, so `lydite record` never reads their absent
findings as resolved. Given `--diff-base`, it runs nothing and writes no document when the change
touches no manifest `depdelta.Detect` recognises: there is no version bump to give evidence for.

**`cargo fmt` gets no parser.** lydite is not a formatter and must never report a formatting diff
as a finding (see [Linters](linters.md)). That its row still fails a Rust component contradicts
that, and is a separate open question.

**Semgrep is unchanged** in what it runs over: it is root-scoped and component-independent, so it
runs once over the scan root whatever the declaration says. Its findings therefore carry no
component, which is what `Finding.Component` being empty already means.

**gitleaks is the second root-scoped gate**, for the same reason Semgrep is one: a secret scanner
reads bytes, not a build graph, and the files most likely to carry a credential —
`.github/workflows/`, a `docker-compose.yml`, an `.env` — belong to no component at all. It runs
once over the scan root's working tree, never over history, and its findings carry no component,
so `findingCounts` puts the count in `root_findings` beside Semgrep's. It is not diff-scoped: the
row fails on every secret in the tree it reports on, as gosec's does, and the anchor decides
which claims reach the diff and which land in the standing comment as pre-existing debt. See
[ADR 0035](../../docs/adr/0035-secret-scanning-is-root-scoped-over-the-working-tree.md).

**That working tree is the part of it git would carry**, which is tracked files plus untracked
ones `.gitignore` does not cover. `gitleaks dir` takes one path and has no flag that scopes its
walk, so it reads a warm `target/` and an installed `node_modules/` as source and reports their
compiled-in test vectors as leaks; the claims are scoped instead, against `gitdiff.Tracked` — the
same question `internal/orphan` and the mutation worktree already ask, and deliberately not a
suppression, which would leave every repository with a `target/` permanently referred. A file git
will not carry cannot be committed by accident, which is the leak this gate exists to catch; a
file that is untracked but not ignored is one `git add .` from being published, so it stays in
scope. What it gives up is a real credential sitting in ignored output, and gitleaks still walks
that output, so the filter buys correctness and no scan time at all.

**Two answers from git are not a filter.** `git ls-files` stops at a nested repository in both of
its shapes — a submodule is one index entry naming the gitlink path, and an embedded repository is
listed as its directory and not descended into — while gitleaks walks each as ordinary source, so
comparing the two answers as text would drop every leak underneath one in silence. The gitlink
paths come from `git ls-files --stage`'s mode `160000` entries and the embedded directories from
the trailing slash git already writes, and anything beneath one of those prefixes is kept. And a
root git lists no file at all under — a `--dir` inside a gitignored subtree, a vendored checkout —
is a scope lydite never established rather than a tree with nothing in it: `tracked` reports it as
its own error, the answer `internal/orphan` gives as `ErrNoFiles`, and it fails the row beside a
report naming a leak instead of filtering every one of them away. Beside a report naming none it
costs nothing, because a repository with no file in it and a gitleaks that found nothing agree.

**The row follows the claims that survive**, because gitleaks exits 1 for a leak in the ignored
output no claim survives, and a gate whose every claim was filtered away must not still fail.
Four outcomes are the gate failing rather than the gate's finding, each with its reason in
`Result.Detail`: a report lydite could not read, an exit its report does not account for, a leak
naming no line inside the scan root, and a scope git could not be asked for — the last reporting
every claim unscoped as well, since a pass there is indistinguishable from a tree that was scoped
and clean. Each renders as a failing row rather than the amber `unmeasured` the grammar has for a
gate that could not run, because `executil.Result` carries a verdict as an error or nothing. One
gap is named in ADR 0035 rather than closed: a walk that stopped early after finding something
exits 1 with a non-empty report and is indistinguishable from one that finished.

**`scan` has no `--component` or `--affected`.** Selection is `lydite test`'s surface today; a scan
that narrowed itself would need the same widening-on-ignorance argument made again, and nothing
asks for it yet.

## The licence gate compares a non-conforming set against the merge-base

`internal/licence` is the language-neutral core — `licence.Dependency`, `licence.Set`,
`licence.Policy`, `licence.Compare` — and it runs no tool and reads no manifest itself. What
checks a dependency's licence against `licence.policy.allow` (see
[Configuration](configuration.md)) is each language's own scanner, and the gate is the set of
`(package, licence)` pairs the current tree carries that fail the policy and the merge-base did
not: a pair present at the merge-base is grandfathered, and only an introduced one fails the row.
See [ADR 0038](../../docs/adr/0038-a-licence-policy-gates-the-licences-a-change-introduces.md) for
why a count, a version-keyed pair, and a stored `test record` baseline were all rejected in favour
of this shape.

**Go, Rust, TypeScript and Kotlin run it.** `goLicence`, `rustLicence`, `typescriptLicence` and
`kotlinLicence` in `internal/stages/scan/licences.go` each compute the comparison a `licence(<component>)` row
renders, gating pass or fail against the merge-base. TypeScript's own source is `internal/typescript/licence.go`'s
`LicenceSet` (see [ADR 0042](../../docs/adr/0042-a-typescript-components-licences-are-read-from-its-lockfile.md)):
npm's `package-lock.json` states every dependency's licence outright and is read directly, no
install ever run to produce it; yarn and pnpm state no licence in their lockfile at all, so their
only source is a `node_modules` an earlier step already installed, read opportunistically, and a
component whose tree is not there answers `unmeasured` naming that no licence source exists
without an install this scan does not perform. What is read is read at the workspace root that
*declares* the component, not in the component's own directory, and scoped back to the one
component there. All four render `not configured`, `pass`, `fail`,
`unmeasured` and `context` the same way — TypeScript is a full participant in the gate, not a
permanently-`context` row the way `crapRow` renders `context` for a language it has no complexity
source for at all
([ADR 0028](../../docs/adr/0028-crap-gates-the-delta-above-the-threshold.md)).

**A claim is located at the manifest line naming the package** — `go.mod`'s require line, read by
`readGoMod`; the `Cargo.lock` stanza, read by `readCargoLock`; or `package.json`'s own
`dependencies`/`devDependencies` line, read by `internal/typescript/licence.go`'s own
`readPackageJSON`, a raw-text scan mirroring `readGoMod`'s; for Kotlin, the line of each
`gradle.lockfile` that pins it — and identified by the package and
licence rather than by that line's text, `Pair.Site()`'s `licence␟<package> <licence>`. The
version takes no part in the key: a bump whose licence is unchanged is the pair that was already
there, and a bump that changes it is a pair nothing grandfathered. A package reached only
transitively is named by no line of a Go, Rust or TypeScript manifest and gets `Line: 0` — never
guessed, for any of those three — because a guessed line is a review thread on code that has nothing to do
with the claim. This is the same departure ADR 0032 makes for a dependency advisory, and for the
same reason — see [Findings](findings.md).

**Go classifies in-process, over `go list -deps -json ./...`.** `internal/golang/licence.go`'s
`classifyModule` reads each dependency module's `LICENSE*`/`LICENCE*`/`COPYING*` files at its root
through `github.com/google/licensecheck`, and `Expression` folds several classified files into one
SPDX `OR` expression — `gopkg.in/yaml.v2` carries Apache-2.0 in `LICENSE` and MIT in
`LICENSE.libyaml`, and either allowed conforms. `-deps` rather than `-m all` scopes it to modules
the build actually compiles; a `replace` is followed to its right side, and a vendored module is
read through the package's own `Dir` rather than `Module.Dir`, which `go list` leaves empty under
`vendor/`. Nothing classified is `licence.Unknown` — a pair like any other, which grandfathers the
same way a known licence does, so adopting the gate never fails a repository over a dependency
whose licence nobody could already read.

**Rust reads cargo-deny's own rejections, under one of three policy sources.**
`internal/rust/deny.go`'s `PolicyFor` decides which document gates a component: `PolicyFromLydite`
generates cargo-deny's `[licenses]` table from `licence.policy.allow` into a temporary file and
runs `cargo deny check licenses --config <generated>` as its own invocation, split out of the
`check bans` row `denyArgv` still runs under the consumer's own config; `PolicyFromConsumer` is a
component's own `deny.toml` when lydite states no policy, and it gates **absolutely** rather than
by delta — cargo-deny already evaluates that file whole on every run, and grandfathering it would
weaken a check a consumer opted into deliberately; `PolicyFromNone` is neither, and the row is
`context` naming that nothing ran, because cargo-deny's unconfigured default rejects every licence
and inventing an implicit gate out of that default is the failure this design exists not to repeat.
**Only `PolicyFromLydite` is delta-gated** — a policy this repository states and applies absolutely
would fail every adopting repository on the licences it already ships, the same argument that
chose the delta everywhere else.

**TypeScript reads the lockfile that declares the component, which for a workspace member is the
root's.** A member declares a `package.json` and no lockfile of its own, so `LicenceSet` resolves
the directory to read through `nodedeps.WorkspaceRoot(dir, scanRoot)` — the nearest ancestor
naming exactly one manager, the walk bounded by the scan root, because lydite was never asked to
look above what it was pointed at — and `nodedeps.Manager` then names the manager at *that*
directory. A component whose own directory holds the lockfile resolves to itself. A component
under no resolvable root is an error and an `unmeasured` row, never an empty set. The merge-base
side resolves against the scan root *inside* the base worktree (`licenceBaseTree`'s own `dir`):
the working tree's root bounds nothing there, and a walk bounded by it would climb out of the
tree being measured.

**What is read at that root is scoped back to the one component**, because the root's lockfile
resolves every member's dependencies into one tree. Under npm the lockfile holds the structure
that separates them: `memberClosure` walks from the member's importer entry — keyed by its
directory relative to the root in slash form, `packages/ui` — following each entry's
`dependencies`, `devDependencies`, `optionalDependencies` and `peerDependencies` edges under
node's own resolution, `P/node_modules/<name>` first and then each ancestor directory's, so a
nested duplicate resolves to the copy that entry actually loads. A `link: true` entry resolves on
to the member it points at, whose dependencies a package depending on that member does require;
an edge the lockfile resolved nowhere — an optional dependency skipped on this platform — drops
out of the walk. A member the lockfile names no importer entry for is an error and an
`unmeasured` row, not an empty closure. A component that owns the lockfile is the empty member
and is read whole.

An installed `node_modules` records no importer, so yarn and pnpm members are scoped by other
means. `pnpmMemberDependencies` follows the links pnpm writes from the member's own
`node_modules` into the root's `.pnpm` store.

**A nested Yarn Berry member's licence set is its dependency closure.** `yarnMemberClosure` walks
`yarn.lock` from the member's `workspace:` entry, with the root `package.json`'s `resolutions`
applied, and `yarnMemberDependencies` locates each package the way Node does, from the depending
package's `node_modules` outward. A sibling member is walked through, not reported. An installed peer
dependency is a dependency: `yarn.lock` does not say which package provides it, so every entry of its
name is a candidate, and the one read is the entry whose `resolution` is the locator
`node_modules/.yarn-state.yml` records for the copy Node loads. An installed copy no candidate matches is
an error, and a peer that is not installed drops out.
`yarn.lock` formats 4 to 8 and 10 are read, and any other `__metadata.version` is refused. A package that
cannot be read, or a registry package installed only at another version, is an error, except one
absent by design: its lockfile entry states `conditions:` the host's `os` and `cpu` do not certainly
meet (a `libc` or unrecognised term is never certain), or the depending package's
`dependenciesMeta` marks it `optional: true`. See
[ADR 0090](../../docs/adr/0090-a-yarn-members-closure-is-walked-from-its-workspace-entry-in-the-lockfile.md).

A Yarn 1 member, a Plug'n'Play install and a tree with no readable `node_modules/.yarn-state.yml` are each
an error and an `unmeasured` row, never a set carrying every sibling's dependencies. Yarn catalogs
are not followed, and fail loudly the same way. Per ADR 0042's consequences, a gate that never
passes also holds the lockfile-bump exemption in `internal/referral` shut for such a member.

**TypeScript's source depends on the package manager, and neither one runs an install.**
Under npm, `lockfileDependencies` reads
`package-lock.json` as schema version 3's flat `packages` map, keyed by the path an entry was
installed at — `node_modules/wrangler/node_modules/esbuild` names `esbuild`, the segment after the
last `node_modules/`, because that is how a duplicate is nested. Each entry's licence is
`license`, a bare string in the current format, or the older `licenses` array of `{type, url}`
objects composed through `licence.Expression` the way Go's `classifyModule` composes several
classified files into one SPDX `OR` — a package offering either of two licences conforms if either
is allowed. An entry marked `link: true` is a workspace's own local package pointing back into the
repository rather than at a downloaded tarball, and is skipped the way Go skips its own main
module: a repository's own licence is not a dependency's, and is not this gate's to judge. Neither
yarn's nor pnpm's lockfile states a licence at all, so where the component is the root itself
`installedDependencies` reads whatever `node_modules` an earlier step already installed there. A
symlink there is not, by itself, a
workspace member: pnpm's default layout symlinks every registry package into its own `.pnpm`
store, not only a workspace member the way yarn does, so `workspaceLocal` tells the two apart by
resolving where the link actually points — inside `node_modules` (itself resolved first, so a
symlinked ancestor like darwin's `/var` can't read every entry as escaping it) is an installed
package read like any other; outside it and back into the repository is the workspace member
`link: true` skips. A package whose own manifest cannot be read or parsed still yields the
dependency under `licence.Unknown` rather than being dropped, because a dependency dropped over an
unreadable manifest is one the gate silently allowed. A `node_modules` that is not there is the
caller's error, never an empty answer: `LicenceSet` reports it as a read that failed, not a set
that came back empty.

**The base set is recomputed at the merge-base, not read from a stored baseline.** The same
throwaway-worktree shape `measureBaseTree` uses for CRAP: check the merge-base out, run the same
licence read there, remove the worktree — cheap here because a licence set costs one manifest read
and one tool invocation, no suite, no compose service, no instrumented build. Unlike
`measureBaseTree`, the checkout is **one worktree for the whole scan**, not one per component:
`newLicenceBaseTree` in `internal/stages/scan/licences.go` opens it lazily, the first time any component's
licence gate asks for a set, and every component's base read shares it — a
repository with N components pays one checkout of the merge-base commit, not N of the identical
commit. A worktree that will not check out, a module download that will not resolve, or a
cargo-deny that will not run reports `licence.Unmeasured` on the row, naming what failed; it is
never folded into a passing verdict with an empty base set — a gate that could not run must never
render as one that ran and found nothing. TypeScript's own base, `typescriptLicenceBase`, gates the
checkout on `package.json`'s presence rather than on a lockfile: a component declares one manifest
whichever package manager it uses, but the lockfile that states a licence is npm's alone, and
gating on it would make every yarn or pnpm component's base read as "not there yet" on a merge-base
that plainly has one, reporting its whole existing dependency set as newly introduced. A component
with no `package.json` at the base is one this change adds, so `licenceBaseTree.set` answers it a
measured empty base — every pair it carries at the current tree is one the change introduces, and
that is a measurement that found nothing there rather than a failure — while a base with the
manifest but no readable lockfile is the opposite: a set that could not be read, `unmeasured`,
never folded into the empty base that would grandfather nothing.
A run with no diff base at all — `lydite scan` on `main` — is `context`, reporting the full
non-conforming set and gating nothing, the shape every other diffless scan already has.

### Kotlin reads each pin's licence from its POM

`internal/kotlin`'s `LicenceCheck` takes the pins the advisory check takes, every compile and
runtime classpath of every `gradle.lockfile`, tests included, and asks `internal/maven` for the
licence each one's POM declares. It runs no Gradle. See
[ADR 0096](../../docs/adr/0096-kotlin-licences-are-read-from-poms-and-an-unreadable-one-is-not-grandfathered-into-a-pass.md).
Without a `licence.policy.allow` nothing is read or sent.

**A POM is read from Maven Central or Google's repository**, the latter first for `com.android*`,
`androidx.*` and `com.google.android*` groups, and the other on a 404. Parents are followed only
while no POM has named a licence. One `maven.Client` serves every Kotlin component of a scan: it
asks for each POM once and holds a 5-minute budget for all its requests. A request that fails in
transport, or is answered 429 or a server error, is sent up to four times.

**The answer is one of three.** *Declared* is the licences the POM names. *Unreadable* is an
answer that asking again does not change: a coordinate refused, no POM published, a POM declaring
an encoding other than UTF-8, ISO-8859-1 or US-ASCII, no licence anywhere in the parent chain, an
entry with no name or URL, or with one that is repeated or has an element inside it, or an entry
`maven/spdx.go` cannot read or whose name and URL are two licences. An entry is read from
its name, by the table there or as an exact SPDX identifier, and from its URL alone only where the
name is blank. *Failed* is a fetch that got no usable answer, an oversized or malformed POM and a
refused redirect included. Several `<license>` entries are read as `OR`.

**A `<license>` entry's `<comments>` is not evaluated, and its text is not shown.** It can add terms
to the licence the entry names, and most add none, so it changes no verdict. One note names every
HEAD dependency whose POM has a comment that is not blank and says to read it there, also where the
licence is unreadable and a declared entry stands in for it. `maven` answers only whether there is
one: a quoted part of publisher text can read as the whole.

**A declared licence is read where the POM's is unreadable, and only there.** The first
`kotlin.licences.declared` entry naming the package gives it (see
[Configuration](configuration.md#kotlin-licences)). The row notes each entry with its reason, or as
not used.

**The verdict** compares the non-conforming pairs as every language does, and differs on what
cannot be read:

- a pair the change introduces, an unreadable licence among them, **fails** the row;
- otherwise the row is **`unmeasured`** when a fetch failed, at HEAD or at the merge-base, when a
  licence is unreadable there and at the merge-base alike, when a pair the merge-base set lacks is
  pinned only by modules in a repository nested below the component, when a module has no lock
  state, or when the base could not be read;
- otherwise it passes, or is `context` on a scan with no diff base.

The merge-base asks only for the POMs of packages the HEAD set does not pass. A module locked
for the first time has nothing at the merge-base, so its dependencies count as introduced. A
submodule's or other nested repository's module does not: the merge-base checkout leaves that
directory empty and is never populated, so its pins cannot be told from ones already there. A pair
the component's own modules pin as well is introduced.
