# Components: `.lydite/components.yml` and `lydite test`

> **The reference for `.lydite/components.yml`, `internal/component`, `internal/runner` and `internal/nodedeps`** — what a repository declares, and how a suite is run and captured.

A repository declares its **components**, and lydite builds, tests, measures and gates each one.
`internal/component` parses the declaration and `internal/runner` turns a runner name into
invocations; `lydite test` runs the suites. See
[ADR 0016](../../docs/adr/0016-components-and-lydite-run-tests.md).

```yaml
components:
  - name: cli                      # unique; names the matrix job and every report row
    dir: cli                       # component root, relative to the scan root
    runner: go-test                # implies the language
    args: ["-race", "./..."]
    watch: ["Makefile", "VERSION"] # paths outside dir that invalidate this component
    occupies: [packages/tokens]    # further trees this writes into, relative to the scan root
    depends_on: [sdk]              # declared, because the edge is not always derivable
    env:
      FOO: bar
    compose:
      file: ./docker/compose.yaml  # relative to the component root
      up: [db]                     # default: every service in the file
      wait: healthy                # healthy | started | none
    setup: ["make migrate"]
    setup_before_scan: true        # opt-in; runs setup before lydite scan's checks too
    teardown: ["rm -rf ./data"]
    mutation: false                # opt-out; the default is true
    api_surface: {}                # opt-in; the default is unmeasured
```

**A declared `env:` reaches the checks that scan the component, not only the suite that tests
it.** `lydite scan` composes it into the resolved toolchain's environment before a component's
language checks run, and names every variable it contributed — never a value — on stderr first.
See [Scanning](scanning.md) and
[ADR 0046](../../docs/adr/0046-a-components-declared-environment-is-named-in-the-scan.md).

**A component is the unit its build tool treats as a whole** — a Cargo workspace, a Go module, a
JavaScript workspace — not a deployable. Nothing enforces it, because it cannot be read off a
manifest; it is stated in the package doc because it is the rule most likely to be got wrong.
Eleven crates behind one `cargo --workspace` invocation are one component: declared as three, the
workspace compiles three times and provisions three copies of everything the suite needs.

**`lang` is derived from `runner` and stated at most once.** `cargo-nextest` can only be Rust, and
a second statement of the language could only disagree with the first, so `lang:` beside `runner:`
is refused.

[ADR 0056](../../docs/adr/0056-a-component-states-its-language-only-where-no-runner-implies-one.md)
lets a component declare `lang:` directly where no runner already implies one — optional beside
`command:`, and required alone to form a "scanned but not tested" component that declares no
invocation at all. `Component.Lang()` stays the runner-implied language, empty without a runner;
`Component.ScanLang()` is the runner's language when there is one and the declared `lang:`
otherwise, and is the one accessor the scan path (`lydite scan`, `internal/orphan`) reads — every
test-side reader keeps reading `Lang()`. See
[What a raw command component gets](#what-a-raw-command-component-gets) below.

**A component's name may hold only letters, digits, `.`, `_` and `-`.** It is not merely a label: it
is a `--component` value inside a comma-separated list, the name of a CI matrix job, and the suffix of
that job's artifact, so it has to survive all three round trips and the ones it cannot survive fail
late. A component called `a,b` declared beside `a` and `b` makes those two run twice and itself never
run, surfacing only at the fold as duplicated rows; one holding a `/` or a `:` is refused by the
artifact upload, failing a job the composite action promises never to fail. Refused at parse time
instead, where the author is the person who can act on it, and against a set narrower than any of the
three accepts — a floor stated once is worth more than three rules that agree until one changes. A
name is a path segment too, so `.` and `..` are refused: a component's log is written to a directory
named after it, and those two resolve outside the report directory entirely.

**The charset is the one check `LoadHistorical` does not apply.** Every other rule there says whether
a declaration can run at all, which a base tree must satisfy to be measured; this one says what a
*later* run can carry through a flag, a job name and an artifact name. Holding a historical tree to
it would fail the one change that fixes it — the base tree of the pull request renaming an offending
component still carries the old name — which is the migration hazard `LoadHistorical` exists to
refuse.

**Unknown keys are rejected**, the same stance `referral.Parse` and `config.validateLinter` take. A
dropped key means a component configured differently from what its author wrote — a suite running
without the environment it declared — while every run still reports a result.

`Load` also validates against the tree: unique names, a `dir` that exists and does not escape the
scan root, `depends_on` that resolves to declared components, and no cycles. A dangling edge is
rejected rather than dropped, because the edge exists to make a dependent run on a change to its
dependency and an edge naming nothing silently stops doing that while the dependent keeps passing.

**`occupies:` names the further directories a component writes into while it runs**, beyond its
own `dir` — a sibling package its `setup:` builds, a generated tree two components share. The
scheduler holds each one for the length of the run, so two components occupying one path never
run at once and `lydite test plan` puts them in one shard. It is declared rather than derived
because a `setup:` line is opaque shell handed to `sh -c`: two components running the identical
line are two writes to one tree lydite cannot recognise as the same work. It orders nothing —
the pair runs in sequence, in no declared order — and it is not `watch:`, which says "a change
here invalidates me" and is read only by `internal/affected`. See
[ADR 0050](../../docs/adr/0050-a-component-declares-the-paths-it-occupies.md) and
[Services and the scheduler](services-and-scheduling.md).

An extra install step beyond an otherwise-normal install — a browser download, a codegen
step — is a `setup:` line rather than a change to `typescript.install`: it runs after the
coalesced install, for the one component that needs it. Two components sharing such a step
point its cache at a directory under the scan root (a `PLAYWRIGHT_BROWSERS_PATH` set via the
component's own `env:`) and declare that directory in `occupies:`, so two writers into it are
the collision `occupies:` already serialises rather than a lock the step invents for itself.
See [ADR 0055](../../docs/adr/0055-an-install-step-is-a-setup-command-and-the-override-still-coalesces.md).

**`setup_before_scan: true` runs `setup:` before `lydite scan`'s checks too**, and `teardown:` after
them, for a component that does not compile without it: a Tauri shell needs its system libraries and
the files its build script embeds. It is refused without a `setup:`, and on a component that states no
language. Such a component is checked after those without the key, wherever it is declared, so one that
needs what another component's setup makes declares its own. What it does and does not change is in [Scanning](scanning.md) and
[ADR 0091](../../docs/adr/0091-a-component-opts-its-setup-into-the-scan.md).

Entries of `occupies:` are **relative to the scan root**, like `watch:` and unlike `compose.file:`, which is
relative to the component root: the scheduler compares one component's declaration against
another's, and two component-relative paths are not comparable without resolving both first.
(`Component.Dir`'s doc comment says every path the component declares is relative to it. That
is true of `compose.file`, `setup:`'s working directory and the runner's; it is not true of
`watch:` or `occupies:`.) Each entry is cleaned at parse time, so `./tokens`, `tokens/` and
`tokens` are one directory rather than three locks; an absolute path, a `~` prefix and a path
escaping the scan root are refused, and so is a path the same component declares twice. Unlike
`dir`, an occupied path **need not exist** — the tree a `setup:` builds is absent on the cold
checkout the collision actually happens on, and over-declaring costs a pair of components their
concurrency and nothing else.

**`api_surface` opts a component into a public-API diff against the merge-base, and is opt-in
rather than opt-out** — the reverse of `mutation` — because most components declared here are
binaries and services nobody imports, and a surface diff over one is pure noise. It is an object
rather than a boolean: presence alone (`api_surface: {}`) is the opt-in, and the empty shape
leaves room for a field a later language needs to arrive additively instead of as a breaking
change to this one's own shape. It carries nothing for Go, Rust or TypeScript, because none of
the three needs anything named: Go's `internal/` is already the language's own public/private
boundary, a Rust component's own `Cargo.toml` `[lib]` already names its public root the same way
`internal/rust`'s other checks already resolve the component from its `dir`, and a TypeScript
component's own `package.json` already names its entry points — `exports["."]`'s `types`
condition, then `types`, then `typings`, then `main` — the same resolution a consumer's own
`import` performs. Setting it on a component whose `Lang()` is none of the three is a load-time
error, not a row reported `unmeasured`: a load error is unmissable and correct on the day that
language lands, where a silent row is something a reader learns to scroll past — see
[ADR 0040](../../docs/adr/0040-an-undeclared-go-api-break-fails-and-a-declared-one-is-referred.md)
and its amendment.

## Runners: three invocations of one suite

`internal/runner` maps a runner name onto three variants of the same suite, because lydite needs
all three and they must not disagree about which tests they run:

| variant | why it exists |
|---|---|
| plain | the fast path — mutation runs the suite once per mutant |
| instrumented | the coverage gate, and mutation's baseline |
| build-only | tells an *unviable* mutant from a *killed* one; both exit non-zero |

Deriving them from one declaration is the point. **Instrumentation is not a flag that can be
spliced into an arbitrary command**: `go-test` appends `-coverprofile`, while `cargo-nextest`
replaces the runner outright with `cargo llvm-cov`. That is why a component either names a runner
or supplies a raw `command:`, which opts out of the derived variants entirely.

- `go-test` — plain `go test`; instrumented runs through the pinned **gotestsum**, which writes
  the JUnit report, and adds `-coverprofile` **and `-coverpkg=./...`** to the `go test` beyond
  the `--`; build-only is `go build`. Without `-coverpkg` Go instruments only the package under test, so code
  exercised solely through another package's tests reads as uncovered and a pull request whose new
  code is fully exercised from its caller fails the patch gate on correct work
  ([#36](https://github.com/lydite/lydite/issues/36)).

  `-coverpkg=./...` is a default, not a ceiling: a component can narrow the denominator its
  coverage is measured against by declaring its own `-coverpkg` in `args:`. lydite places the
  coverage flags before the declared args, and `go test` honours the last occurrence of a
  repeated flag, so the declared one wins — a component author never has to touch `internal/runner`
  to get there. A repository wants this when `./...` pulls in a package that skews the number
  lydite would otherwise report, such as a bare `func main()` with nothing left to exercise;
  filed as [#185](https://github.com/lydite/lydite/issues/185) by a repository wanting
  `-coverpkg=./internal/...`. **The narrowing is part of the producer**: `Runner.Producer` names
  the declared scope beside the Go toolchain, so a component that narrows is reported `new` for one
  change rather than having the smaller denominator scored as a regression or an improvement — see
  [`coverage.md`](coverage.md).

  **A declared coverage flag reaches only the instrumented variant.** `-coverpkg` on its own turns
  on instrumentation — `go test -coverpkg=X` needs no separate `-cover` — so an unfiltered `args:`
  would instrument plain and build-only too, and plain is what mutation runs once per mutant
  ([ADR 0027](../../docs/adr/0027-mutation-is-its-own-command.md)): paying for instrumentation
  there buys nothing, since neither variant produces or reads a coverage report. `dropFlags`
  strips `-cover`, `-coverpkg`, `-coverprofile`, `-covermode` and each one's separately-passed
  value out of a component's declared `args:` before they reach plain and build-only; instrumented
  is unchanged, still placing the declared flags after lydite's own so the declared one wins.

  A Go component raises its baseline's bound by declaring `-timeout` in `args:`, which plain and
  instrumented keep; build-only never receives a go-test-only flag, because `goBuildArgs` drops
  `-timeout`, `-run`, `-count` and every other flag `go build` rejects, along with its
  separately-passed value.
- `cargo-nextest` — instrumented is `cargo llvm-cov nextest --lcov`. Build-only is `cargo build
  --all-targets`, because `cargo build` alone never compiles the test targets and a test-only
  compilation error is exactly what separates an unviable mutant from a killed one.
- `cargo-llvm-cov-nextest` — the same, with the plain variant already instrumented, for a
  repository that has decided to pay for instrumentation once.
- `vitest` and `jest` — instrumented adds `--coverage` **and names the reporter and the report
  directory**: neither runner emits lcov by default, so a component whose own config says nothing
  would pay for the instrumentation and produce no report either gate can read. Build-only is `tsc
  --noEmit`, since a JavaScript test run has no compile step and a syntactically broken mutant
  would read as a test failure.
- `python-pytest` — plain is `python3 -m pytest`; instrumented adds pytest-cov's `--cov=.
  --cov-report=lcov:…` and `--junitxml=…`; build-only is `--collect-only -q`. The JUnit report is
  read as plain and a rerun names the exact node ids. Collection is the build-only floor, and it is
  a coarser one than `go build`, `cargo build` or `tsc --noEmit`: Python binds names late, so a
  mutant that breaks a call still collects, and an unviable mutant reads as killed by construction.
  `Prepare` installs the nearest single manifest at or above the component — `uv.lock` (`uv sync
  --frozen`), `poetry.lock` (`poetry install`), `Pipfile.lock` (`pipenv sync`), `requirements.txt`
  (`pip install -r`) — and installs nothing when there is none or more than one.

- `gradle-kotlin` — the project's own `./gradlew`; see [below](#what-a-gradle-kotlin-component-gets).

**What a Python component gets.** The runner reaches only part of lydite's pipeline:

| concern | Python |
|---|---|
| suite and JUnit report | yes |
| coverage | yes, through lcov |
| `[lydite:exclude_from_coverage]` | yes — `internal/treesitter` holds a Python grammar |
| CRAP | yes — `internal/treesitter` walks Python's function spans |
| mutation | unmeasured — no generator or backend for Python (issue #221, not an oversight) |
| scan | unmeasured — no scanner |
| toolchain | not pinned or provisioned (see [`toolchains.md`](toolchains.md)) |

The producer is read as `pytest X, coverage Y` by asking `python3 -I` for the installed versions
through `importlib.metadata`, under lydite's own environment: a `PATH` declared in `env:` is not
honoured, and the producer is empty when either package cannot be identified.

**Only `go-test` carries its declared scope into its producer.** The other runners take arguments
that move a denominator just as `-coverpkg` does — vitest's `--coverage.include` and
`--coverage.exclude`, jest's `--collectCoverageFrom`, cargo-llvm-cov's `-p` and its nextest filter
expressions, pytest-cov's own `--cov=<path>` beside the `--cov=.` the instrumented variant
carries — and declaring one of those in `args:` changes what the figure is a proportion of
without changing the producer the baseline compares, so the change reads as coverage movement.
See [`coverage.md`](coverage.md).

**Coverage is written under `.lydite-reports/coverage/`, never at `.lydite-reports/` itself**, and
vitest is additionally told `--coverage.clean=false`. Vitest empties its reports directory before a
run, and for a component rooted at the scan root that directory is where every component's log
lives — including the logs of components running concurrently beside it, whose failing rows then
name a file that no longer exists. Reproduced against vitest 3.2.7. The subdirectory alone fixes it
for every component name but `coverage`; the flag fixes it for all of them.

**A `go-test` component's `dir` must be its module root.** `go list -m` run inside a module answers
with the *enclosing* module, so a component declared at `services/api` in a repository with one
`go.mod` at its root would take the root module's path — and the profile's package-qualified names
would then be stripped of it and re-prefixed with `services/api`, keying every entry
`services/api/services/api/x.go`. Nothing downstream notices: the patch gate finds no overlap and
emits no row at all, indistinguishable from a comments-only diff, and the generated-file check stats
a path that does not exist. `internal/coverage` compares the module's own directory against the
component's and reports the component unmeasured with what is wrong, rather than measuring nonsense.

**A component's report path is cleared before its suite starts** — the directory created, anything
already at the path removed. A suite that passes without writing a report would otherwise be
measured from the previous run's file, which is a coverage number describing code that is no longer
there, supplied by lydite itself.

**One artefact per language, and both gates read it.** Go's profile, Rust's lcov, TypeScript's
lcov, Python's lcov. Rust exports the lcov alone: an lcov's summed `LF`/`LH` records give the same covered and
total counts cargo-llvm-cov's `--json` totals carry — verified at 30 of 57 both ways against the
proving ground's three-crate workspace — while the per-line hits the patch gate reads are not
derivable from the JSON, which has no line data at all. Only one of the two is load-bearing, and
asking for both is what produced an invocation naming two exports with one `--output-path`, which
cargo-llvm-cov refuses at argument parsing before anything executes.

The counts come from `LF`/`LH` and never from tallying the `DA` lines. On that same workspace the
two disagree — 57 lines by `LF`, 55 by a `DA` tally — because a line carrying more than one record
is one line to `LF` and two to a tally. A `DA` tally would report a denominator smaller than the
tool's own, against a baseline the same tool recorded.

**A JavaScript component must declare its own coverage provider.** `vitest --coverage`
needs `@vitest/coverage-v8` (or `-istanbul`) in the workspace's own dependencies, and
lydite does not add it: installing a dependency into the repository it is about to
gate would have lydite change what the repository resolves to. A workspace missing it
fails with `Cannot find dependency '@vitest/coverage-v8'`, in the tail under the
component's row.

**A component's runner is pinned and installed, exactly like a scanner.** A test
runner left to whatever a machine happens to carry decides which tests run and what
a failure looks like, so a verdict would vary by runner — and unlike a stale scanner
an absent one is not a degradation but a component that cannot run at all
(`error: no such command: nextest`). `internal/cargotool` holds the version parsing
and the version-keyed install `internal/rust` and `internal/runner` use, so the
rule exists once — and **`cargo-llvm-cov` is now one of them**, which closes the gap
that poisoned a baseline: it was assumed on PATH and never provisioned, so a runner
without it measured nothing, and an empty baseline cached as real makes every later
change a cache hit that gates on nothing. It has no prebuilt path, and that is a
property of the release rather than a choice: cargo-llvm-cov publishes archives but
no checksum beside them, and a digest is read out of band or not at all.

**What a runner installs is read off the built command, never off the variant that
named it.** `cargo-llvm-cov-nextest`'s *plain* variant runs through cargo-llvm-cov,
so a rule keyed on the variant answers "not instrumented" for the one invocation that
needs the instrumentation, and that component fails with `no such command: llvm-cov`
on a machine that has never had it. The invocation stays `cargo nextest run` rather than an absolute
path into the cache, because that is what a reader can re-run from a failure detail;
`Invocation.Env` prepends the pinned binary's directory to PATH, so an older one
already on the machine cannot win.

**The prebuilt release is taken first, and `cargo install` is the fallback.** Building
cargo-nextest from source is around seven minutes; the published archive is three
seconds, and a cold cache end to end is eleven. That is not a speed-up but the
difference between a first run someone waits through and one they abandon. The
digest comes from the release's own `.sha256` and is checked before a byte reaches
a caller — lydite is about to put this binary on PATH and execute it — and the
install stages into a sibling directory and is renamed into place, so an interrupted
download cannot leave a directory the next run reads as complete. A platform nextest
publishes nothing for, a blocked download, or a digest that does not match all fall
back to the source build, saying so on stderr rather than silently making a first run
seven minutes long. Linux takes the **musl** target: a musl-linked static binary runs
on a glibc distribution as well as on Alpine, and the reverse is not true.

`internal/download` holds the fetching, verifying and unpacking that
`internal/toolchain` already had, because the parts that must not vary between the two
callers are the security-relevant ones — a second copy of a path-traversal guard is a
second chance to get it wrong, and only one of the copies would be found. Its
`ExtractTarGz` takes the number of leading components to strip: a toolchain tarball
wraps everything in one directory, and a single-binary release tarball has no wrapper
at all, where stripping would discard the only entry.

Caching `~/.cache/lydite` still matters, and lydite's own `proving ground` job does it,
keyed on the pin manifests so a Dependabot bump misses and installs what it just
pinned.

**A JavaScript component is installed before it is run.** A fresh checkout has
no `node_modules` and every import fails before a single test is collected, so the
`vitest` and `jest` runners carry a `Prepare` step and the others carry none —
`go test` and `cargo` fetch what a build needs on the way past. The rule lives in
`internal/nodedeps` because it is a property of the tree rather than of one
command, and two copies would answer identically until one learned about a package
manager the other had not. The lockfile is the declaration (`package-lock.json` →
npm, `yarn.lock` → yarn, `pnpm-lock.yaml` → pnpm); every detected form is a
*frozen* install, since one that may rewrite the lockfile would have lydite change
what the repository resolves to and then gate the result. A root carrying two
lockfiles resolves to nothing rather than a guessed priority order, and
`typescript.install` is how such a repository says what it means. There is
deliberately **no key naming the package manager**: the lockfile already states it,
and a second statement could only drift.

**The install runs from the workspace root, not the component's own directory.**
`nodedeps.WorkspaceRoot` walks up from the component's `dir` to the nearest
ancestor holding a recognised lockfile, bounded by the scan root, and installs
there — a package of a workspace declares its dependencies nowhere; the lockfile
that resolves them sits at the root above it, and a component at `packages/ui`
in a repository whose only `pnpm-lock.yaml` is at the root installs from that
root rather than installing nothing. `typescript.install` replaces *what* runs, never
*where*: `Install` still attempts `WorkspaceRoot` first, and when a root resolves the
override runs there, coalesced with every sibling that resolves the same root and
sharing the same `lockRoot` and `installedUnder` guard a detected install shares. Only
when no root resolves — an ambiguous multi-lockfile root, or no lockfile at all — does
the override fall back to running in the component's own directory, sharing nothing
with any other component. See
[ADR 0055](../../docs/adr/0055-an-install-step-is-a-setup-command-and-the-override-still-coalesces.md).
Several components resolving
the same root share one install: the first to reach it runs the frozen install,
and every other one waits and then finds it already done, rather than each
mutating the same `node_modules` tree on its own schedule. That install runs
under one environment — the first component's — and a second component naming
a different one is an error: sharing one write of the tree silently under
whichever declaration got there first could write a token or a registry
neither component asked the other to see.

**A raw `command:` component joins the same install when it is itself a JS
package.** Opting out of the derived runner variants does not opt a component
out of the workspace it sits in: a `command:` component can still be one of a
shared `pnpm-lock.yaml`'s packages, and running its command against an
uninstalled workspace root hands the coordination away — the package manager
auto-installs the whole workspace on its own schedule, racing lydite's own
`nodedeps.Install` of that same root and producing exactly the lockfile-write
collision the coordination exists to prevent. The join criterion is narrow: a
`package.json` in the component's own directory, not merely a resolvable
workspace root above it. A workspace root resolves for any sibling under it,
Go or Rust included, and a component that never asked for a node install must
not be given one just for sharing an ancestor with components that did.
Meeting the criterion routes the component through the identical
`nodedeps.Install` call, coalesced on the same workspace root as every other
component there.

The same criterion decides the component's toolchain. `testrun.ComponentUnits` hands such a
component to `internal/toolchain` as a unit with `NodeCommand` set, and `Requirements` resolves
it exactly as a TypeScript unit — `engines.node`, the `packageManager` pin, the pnpm floor and the
`toolchain.node` override — so the install has a provisioned Node and package manager to run, and
the command itself runs with the toolchain's `PathDirs` ahead of its declared `PATH`. `Unit.Lang`
stays empty: it is the runner's language, and a `lang: bash` command beside a `package.json` must
not read as TypeScript to anything that decides by language. Only `lydite test` builds these
units; `review` and `scan` do not. If provisioning fails the run continues with what is on `PATH`
under a warning, so a machine with no ambient pnpm still fails the install with
`pnpm: not on PATH`, the warning above it. See
[ADR 0079](../../docs/adr/0079-a-raw-command-with-its-own-package-json-runs-under-the-provisioned-node.md).

A component's coverage or mutation producer — the runner and provider
`internal/runner.Producer` reads back out of `node_modules` — is read from the
same place `Install` wrote to: the workspace root when one resolved, the
component's own directory otherwise. A component nested in a workspace whose
dependencies hoist above it would otherwise find nothing there and report no
producer at all.

An install that fails stops the suite, with a row saying so. A JavaScript suite run
without its dependencies fails at import, naming the tests rather than what is
actually missing — the same misattribution a suite run without its database
produces. A component for which no workspace root resolves — no single lockfile
between its `dir` and the scan root, and no `typescript.install` override — gets
its own `install(<name>)` row instead: unmeasured, not a pass or a fail, because
no package manager ran and the run must say so rather than read like one that
installed the workspace it was pointed at. That row keys off the same join
criterion above, not off whether a runner matched, so a `command:` component
that meets it is exactly as visible when its install has no root to resolve
as a `vitest` or `jest` component is.

A `typescript.install` override also takes its own `install(<name>)` row, naming where
it is going to run: at a resolved workspace root, coalesced with every sibling
resolving that root, or in the component's own directory when no root resolves. The
override is the least standard install a report can name, and a row that is silently
absent for it would read the same as one lydite never bothered to say anything about.

Nothing in `internal/runner` executes anything, and its tests assert argv — the same stance
`internal/rust` and `internal/typescript` take, for the same reason: a unit test that shells out to
a foreign toolchain tests the machine it runs on. **Rust therefore has no repository here to run
against** — the only `Cargo.toml` files are pin manifests, deliberately not components.
`source/web/` (a pnpm workspace, each package its own component) and `source/cloud-services/` (npm) close that half for TypeScript: each is a
real workspace under a `vitest` component, so Biome, `internal/nodedeps` and Node toolchain
resolution all run here. `ci-end2end.yml`'s `proving ground` job closes the rest,
running `lydite test` against every component of
[`lydite/proving-ground`](https://github.com/lydite/proving-ground) on a bare checkout — no
`node_modules`, no services started, nothing prepared by the workflow, because a step doing either
would hide the case a consumer actually hits.

**Every runner that can be made to write JUnit is made to**, on the instrumented variant. The
quality-history ledger records test counts, which no coverage report carries and which nothing
can recompute once a commit has been squashed away — and a path named without asking any runner
to write to it is a claim about a file that does not exist. `go-test` and `vitest` write to
`.lydite-reports/junit.xml`; cargo-nextest writes where the profile it runs under puts it,
`target/nextest/default/junit.xml`, because the path is a profile setting rather than a flag.
`go-test` runs through the pinned **gotestsum**; `vitest` names
`--reporter=default --reporter=junit` (junit alone *replaces* the reporter set, and the
component's log would then be empty, so a failing row would have nothing to show); and
`cargo-nextest` gets a `--tool-config-file`, which turns its junit profile on *below* the
repository's own configuration in priority — the opposite of the `--config-path` stance
`internal/typescript` takes with Biome, because a linter's rule set is lydite's verdict to fix
and a repository's test configuration is the repository's. `jest` bundles no JUnit reporter and
lydite will not install `jest-junit` into a workspace it is about to gate, for the reason it
installs no coverage provider — so a jest component contributes no counts and says so. The plain
variant asks for none of it: that is what mutation runs once per mutant.

**`runner.GoJUnitPlain`, `runner.CargoNextestJUnitPlain` and `runner.VitestJUnitPlain` are a
fourth invocation per gated language, not a fourth `Variant`.** `--gate-flaky` reads a new
test's first outcome out of run 1's own JUnit report, and under `--no-coverage` the plain
variant is a bare `go test` / `cargo nextest run` / `vitest run`, which writes none — so asking
for the gate has to make the plain run write one whichever variant it ran. Each is a function of
its own rather than a widening of `Plain` itself, because the wrapper has to stay off `Plain`
everywhere else: mutation runs it once per mutant
([ADR 0027](../../docs/adr/0027-mutation-is-its-own-command.md)), and a JUnit report written and
discarded thousands of times is a process sitting in the way of the thing being timed. jest gets
none of the three: it has no JUnit reporter lydite will install, for the reason given above.
`gradle-kotlin` needs none: its plain variant's test tasks write JUnit XML as they are.

**`--gate-flaky` covers cargo-nextest and vitest components on the same terms as `go test`**
([ADR 0041](../../docs/adr/0041-a-new-test-is-rerun-in-rust-and-typescript-too.md)): one rerun
per component, filtered to the tests a change declares as new, reading both runs' JUnit reports.
A Rust or TypeScript test's identity in this gate is its report's `classname` and `name`
together (`internal/junit.ReadOutcomesByClass`), because neither `cargo nextest`'s test binaries
nor vitest's files share Go's scope — one process per package, one name per function inside
it — so a name alone collides across them where it cannot for Go. Run 2's nextest report goes
through a second, static reporting profile lydite's staged tool config declares
(`[profile.rerun.junit]`), so it lands at `target/nextest/rerun/junit-rerun.xml` beside run 1's
`target/nextest/default/junit.xml` rather than over it.


### What a raw command component gets

A component declaring `command:` names no language and no runner, so lydite derives no variants
from it. Each gate either measures it, renders it `unmeasured` with a reason, or does not apply.

| Gate | For a raw `command:` component |
|---|---|
| `lydite test` | measured: the command runs and its exit status is the row |
| orphan | measured: it claims the files under its directory like any component; an unclaimed `.py`, `.kt`, `.sh` or `.bash` file elsewhere is an orphan, cleared by an exclude |
| Semgrep, gitleaks | measured: root-scoped, so they cover the component's source |
| `scan(<name>)` | unmeasured: the component declares a raw command, which implies no language, so no linter, vulnerability or SAST check runs over it |
| `licence(<name>)` | unmeasured: same reason, so there is no dependency set to read licences from |
| `findings(<name>)` | unmeasured: same reason, so no gate reports a finding count for it |
| coverage | unmeasured: the component declares a raw command, which has no instrumented variant |
| complexity (CRAP) | unmeasured: the language is unstated, so there is no source to walk |
| mutation | unmeasured: lydite cannot derive the build-only and plain variants a mutant needs |
| flaky | unmeasured: a raw command opts out of the derived variants, so there is no invocation to filter to a set of test names and no report to read a first outcome from |

Every `unmeasured` row leaves the verdict `pass` and is never rendered as a gate that passed. A
language with a runner but no scanner gets the same three scan rows with a reason naming that
language.

[ADR 0056](../../docs/adr/0056-a-component-states-its-language-only-where-no-runner-implies-one.md)
lets a raw `command:` component additionally declare `lang:`, opting its `scan`, `licence` and
`findings` rows into that language's checks while the test-side table above stays unchanged — the
row still comes from the command, not the language.

### What a `lang:`-only component gets

A component declaring `lang:` and neither `runner:` nor `command:` declares no invocation at all —
`component.declaresNoSuite` — and is scanned, not tested. `validateSuiteKeys` refuses every key that
configures a suite on it (`args`, `watch`, `occupies`, `depends_on`, `compose`, `mutation`,
`api_surface`), and `setup` and `teardown` unless it sets `setup_before_scan: true`: each is a
declaration nothing would read. With that key the scan runs both lists. `env` stays allowed, because
it reaches the scan's checks.

| Gate | For a `lang:`-only component |
|---|---|
| orphan | measured, but only for its declared language: it claims the files of that language under its directory, not every file there — a `lang: shell` component at `dir: .` would otherwise clear the gate for the whole repository |
| `scan(<name>)`, `licence(<name>)`, `findings(<name>)` | as any scanned language: measured once lydite has a scanner for it, `unmeasured` with a reason naming the language until then (Python). For Kotlin, all three are measured |
| `lydite test`, coverage, complexity (CRAP), mutation, flaky | `unmeasured`, each with the reason that the component declares no suite — a different sentence from a raw command's, because the declaration an author would change differs |

It is not scheduled, sharded or locked: `test plan`'s `planItems` skips it, so it takes no
scheduler item and serialises nothing beside it. Its test-side rows are produced from the
declaration rather than a run — by `lydite test` directly when unsharded, and by `test merge`
(`suiteRows`, `mutationRows`) when folding shards, where its absence from every shard's report is
the plan working as declared rather than a shard that died.

### What a `gradle-kotlin` component gets

`runner: gradle-kotlin` implies `kotlin` and runs the project's own wrapper, `./gradlew`, in the
component's directory, for a JVM project or an Android app. See
[ADR 0094](../../docs/adr/0094-a-gradle-component-runs-its-own-wrapper-and-its-coverage-is-attributed-by-package.md).

```yaml
components:
  - name: app
    dir: android
    runner: gradle-kotlin
    gradle:                                   # every key is optional
      test_tasks: [testDebugUnitTest]         # default: test
      coverage_tasks: [koverXmlReportDebug]   # default: koverXmlReport
      build_tasks: [compileDebugUnitTestKotlin]  # default: testClasses
      junit_reports: ["**/build/test-results/*/TEST-*.xml"]     # the default
      coverage_reports: ["**/build/reports/kover/report*.xml"]  # the default
```

| Variant | Runs |
|---|---|
| plain | the test tasks |
| instrumented | the test tasks, then the coverage tasks; the project applies the Kover plugin |
| build-only | the build tasks |

Each invocation appends `--no-daemon`, `-Pkotlin.compiler.execution.strategy=in-process` and
`--no-build-cache` after the declared `args:`, and `--rerun` to each test task, so no result comes
from a cache. A wrapper whose `gradle-wrapper.properties` declares no `distributionSha256Sum`, or
that runs a Gradle older than 7.6 (no `--rerun`), is not run. The JDK and the Android SDK are the
machine's own, and a missing one fails the run with Gradle's message.

A report pattern is relative to the component, stays inside it and names a literal `build`
directory, because lydite deletes what the pattern matches before each run. A pattern that matches
nothing after the run leaves that figure unmeasured.

**The run is its own process group, and Gradle's daemon is not in it.** Where the daemon's JVM
arguments differ from the client's (`org.gradle.jvmargs`), `--no-daemon` forks a single-use daemon
that leads a session of its own, and its test workers belong to its group. Cancelling a run kills
lydite's group, the wrapper's JVM included; the daemon and workers are still alive when lydite
exits, and end by themselves once the daemon loses its client. The `gradle-fixtures` CI job holds
that they do.

| Gate | For a `gradle-kotlin` component |
|---|---|
| `lydite test` | measured: the test tasks |
| orphan | measured: `.kt` files are source |
| coverage, patch coverage | measured from Kover's XML (see [Coverage](coverage.md#kover-reports)) |
| complexity (CRAP) | measured (see [CRAP](crap.md)) |
| flaky | measured: new tests are rerun once (see [below](#the-flaky-gate-on-a-gradle-kotlin-component)) |
| mutation | measured: `.kt` files get mutants, run through the wrapper in copies of the tree (see [Mutation](mutation.md#a-failed-gradle-command-is-a-verdict-only-with-evidence)) |
| `scan(<name>)`, `findings(<name>)` | measured: locked dependencies are checked against OSV (see [Scanning](scanning.md#kotlins-locked-dependencies-are-checked-against-osv)) |
| `licence(<name>)` | measured: each locked dependency's POM is read under `licence.policy.allow` (see [Scanning](scanning.md#kotlin-reads-each-pins-licence-from-its-pom)) |
| Semgrep, gitleaks | root-scoped, so they cover its source |
| referral | a disabled or removed test, a file that becomes unreadable, and a change to the Gradle build or wrapper refer (see [Referral](referral-and-clearance.md)) |

### The flaky gate on a `gradle-kotlin` component

**A new test** is a function annotated `@Test`, `@ParameterizedTest`, `@RepeatedTest`,
`@TestFactory` or `@TestTemplate`, in a changed `.kt` file, whose class and method name that file
did not declare at the merge-base. A build script can name any directory as a test source set, so a
file outside the [test source sets](#what-a-kotlin-component-gets) is read too, when it holds the
word `Test` at HEAD.

Under every runner, a changed file below a deeper component of the same language is left to that
component, when the gate has a second run for it. An excluded file, and one below a component with a
raw command or only `lang:`, stays the outer one's.

**The second run** is the test tasks filtered with `--tests` to those tests, each test task with
`--rerun` and the run with `--no-build-cache` and `--continue`. lydite's init script lets a task
match no filter, and keeps every test task from being up to date or cached. It applies no plugin
and declares no dependency. The command a disagreement shows leaves that script out, since it sits in
the cache of the machine that ran lydite, so run by hand the command reports that no test matched in
each module holding none of them. The suite's JUnit and coverage reports are set aside for the rerun and
put back after it. Where one cannot be put back, the component's coverage and test counts are
unmeasured, with that reason.

Gradle filters and reports a test by its JVM name. For an `internal fun` that is the name, a `$` and
the module's name, which the source does not state, so its filter ends in `$*` and its cases are those
spelled that way.

A report names a case, not always its method: a display name, or text built from a parameterised
test's arguments. So the comparison starts from the rerun: the filter selected every case it
reports, and each is compared with the suite's case of the same report, class and name. A test's
verdict is the worst over the cases of the rerun attributed to it. No case of the suite is looked
for by a test's name, since another test's display name can begin with it. Tests of one class that
the suite recorded no case named for are rerun in separate invocations. Each invocation is a cold
build, so one scope takes at most three of them.

A report names a class and not the file or module declaring it. Whether two files declare one class
is therefore read from the sources: every `.kt` file git lists under the component that spells the
class's name is parsed, changed or not.

These make the row `unmeasured`, unless another test disagrees:

- a top-level test function;
- a changed file of a test source set declaring no `@Test` or other test annotation at HEAD, a helper file or a
  Kotest spec included;
- a file lydite cannot parse, at HEAD or at the merge-base. Outside the test source sets, only one
  holding the word `Test` at HEAD;
- a changed file outside the test source sets that lydite cannot read, being over 4 MiB or a
  symlink leaving the scan root;
- a test the rerun's report records no case known to be its own;
- a test of a rerun that failed before it reported any test, such as one whose build stopped;
- a test that would otherwise agree or skip in a rerun that failed though no case it reported did,
  as when one test task reports and another dies before writing;
- a test whose class another `.kt` file of the component declares too, in another module or source
  set, or may declare, where lydite cannot parse a file that spells the class's name. It is not rerun;
- a test beyond those three invocations: a class has more tests reported under other names than
  lydite reruns separately, which includes a class the suite recorded only `initializationError`
  for;
- a test with a case that does not carry its method name, when the suite's report records several
  cases of the class under that case's name with different outcomes, and those can account for every
  outcome the rerun gives that name. An outcome the suite recorded for none of them is a
  disagreement, whatever else the rerun recorded beside it. So is one the rerun recorded more often
  than the suite did, unless the rerun has more cases of that name.

**Known limits:** only the cases the rerun reports are compared, so a parameterised test with fewer
cases in the rerun is not noticed, and neither is a test task that dies beside a failing case. A class also declared in a Java file, or in a Kotlin file git
ignores, is not seen as declared twice. A test declared through any other annotation, such as a
project's own composed one, is not seen as new when its file also declares a recognised test
or is outside the test source sets, and the row can pass without examining it.

### What a Kotlin component gets

A component states Kotlin with `runner: gradle-kotlin`, or with `lang: kotlin` beside a `command:`
or alone. Only `.kt` files are Kotlin source. A `.kts` script is not. What follows holds for both,
and the table for the `lang: kotlin` form.

| Gate | For a `lang: kotlin` component |
|---|---|
| `lydite test` | with a `command:`, measured: the command runs and its exit status is the row; alone, `unmeasured` |
| orphan | measured: `.kt` files are source, so an unclaimed one is an orphan |
| coverage, complexity (CRAP), flaky, mutation | `unmeasured`: the component declares no runner |
| `scan(<name>)`, `findings(<name>)` | measured: locked dependencies are checked against OSV (see [Scanning](scanning.md#kotlins-locked-dependencies-are-checked-against-osv)) |
| `licence(<name>)` | measured: each locked dependency's POM is read under `licence.policy.allow` (see [Scanning](scanning.md#kotlin-reads-each-pins-licence-from-its-pom)) |
| Semgrep, gitleaks | root-scoped, so they cover its source |
| referral | a disabled or removed test, and a file that becomes unreadable, refer (see [Referral](referral-and-clearance.md)) |

**A file is read whole or not at all.** `treesitter.Grammar.Parse` answers `ErrUnparsed`, naming the
file, for a tree holding an error or missing node, and for a Kotlin tree with an expression, an
assignment or a loop statement among its top-level nodes. A `.kt` file holds only declarations there,
and the gotreesitter v0.59.0 tables read some valid declarations as expressions or assignments with
no error node, leaving every function inside them absent. Only top-level nodes are asked about those,
so such a misreading inside a lambda is not detected. An infix call named by the keyword `fun` is
refused at any depth: `class C : I by x { … }` followed by `fun f() { … }` is read as a class delegating
to `x { … } fun f() { … }`, and `f` is absent. See
[ADR 0093](../../docs/adr/0093-an-unreadable-kotlin-file-is-named-per-file-and-fails-no-gate.md).

**Test code is the Gradle test source sets**: a file under `src/<set>/` where the set's name, read as
words split at capitals, `-` and `_`, has the word `test` or `tests` in any case (`test`, `jvmTest`,
`androidTest`, `testDebug`, `androidUnitTestRelease`, `integrationTests`, `integration-test`).
`testFixtures` and its variants (`testFixturesDebug`, `test-fixtures`) are not. A custom set such as
`testUtils` is spelled as a variant of `test` is, so it counts as test code. The name
decides only that; what an annotation does to a test is read from the file's package, imports and
type aliases, in [Referral and clearance](referral-and-clearance.md).

**The one Kotlin unit in the function tables is a `function_declaration` with a body.** Getters,
setters, `init` blocks, secondary constructors, lambda literals and anonymous `fun`s are not units,
and neither is a declaration with no body.

## Output: captured, not streamed

**`.lydite-reports/` disowns itself**, by holding a `.gitignore` that ignores
everything under it — written when the directory is created, and never
overwriting one already there. lydite writes into the repository it is
measuring, and what it writes must never become part of what it measures: a
committed report directory lands in the diff, where it matches no component and
therefore widens affected selection to everything on every change. Observed on
a fixture whose `select` row named a coverage profile and a test log as the
reason a second component ran. Inside the directory rather than in the
repository's own `.gitignore`, because that file is the repository's to write
and lydite's output is lydite's to disown.

Every component's output goes to `.lydite-reports/<name>/test.log` under the scan
root — the suite, the install, the setup and teardown commands, and the container
lifecycle. A failing row carries the last 40 lines under it and names the log; a
passing row names the log in `--json` and says nothing in the terminal.

**This is the opposite of what the scanners do, and the difference is real.** A
scanner's findings *are* the result, so `executil.Run` streams them live. A test
suite's output is thousands of lines of passing tests, and a CI log carrying all
of it buries the one component that failed under the container lifecycle of the
ones that did not — which is exactly how a `no such command: nextest` ends up
fifty lines above the verdict that reports it. `executil.RunOutput` is the version
that writes to a caller-chosen writer, and the caller is the component's log.

The tail is under the row deliberately, duplicating what the log holds. A reader
looking at a red row should not have to scroll, and a reader who needs more than
40 lines has the path. `ui.Row.Log` carries that path into `--json` — it is not
rendered in the text grammar, since a failing row already names it where the
reader is looking and a passing one would put a path nobody wants on every line
of a clean run. A consumer cannot parse a path back out of prose, which is what
lets a PR comment link the output of the one component that failed.

`--stream` mirrors everything to stderr as well. It exists for the case a captured
file cannot serve: a suite that hangs prints nothing until it is killed. Stderr and
never stdout, because stdout carries the report and, under `--json`, a document a
suite's output would make unparseable.

Each mirrored line is prefixed with its component's name, padded so the separators
align, and whole lines are written under one process-wide lock — components run at
once, so an unlabelled line belongs to nobody and a prefix on half a line is worse
than none. The prefix is on the mirror only: the log stays a faithful copy of what
the suite printed, which is what a CI job uploads and a report links. A line that has not ended in a
newline is shown anyway after half a second, and flushed unconditionally on
close: a suite that prints `running 412 tests...` and then hangs has written no
newline, and watching a hang is the one thing `--stream` is for — so holding
that line until the process is killed withholds exactly the output somebody
turned the flag on to see.

