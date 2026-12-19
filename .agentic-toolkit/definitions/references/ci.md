# CI

> **The reference for `.github/workflows/`** — which stages exist, what blocks a merge, and the failures CI has actually had.

gt renders `ci-orchestration.yml`, which calls one workflow per stage: `ci-preflight`,
`ci-build` (golangci-lint), `ci-test` (`go build`, `go test -race`) and `ci-end2end` (the
proving ground). `ci-gate` is the single check branch protection requires, and it waits on all
of them — so **what runs in a gt stage is what blocks a merge.**

**`gt CI` carries the lydite stage.** `ci-orchestration.yml`'s `lydite` job calls
`lydite/actions`' reusable workflow through `pedromvgomes/gt`, and `lydite-clearance.yml`
answers a `/lydite clear` comment through gt's reusable clearance. Both are rendered from
`.gt-repo.yaml` by `gt repo sync`, so neither is edited here. The referral, the scan, the
gated suites and the standing comment are one run of that reusable workflow, and this
repository is a plain consumer of it (ADR 0051).

`ci-test.yml` keeps the plain `go build` and `go test -race`, which is what `ci-gate` blocks a
merge on.

**`web-bundle.yml` guards the committed dashboard bundle, outside the gt pipeline.**
`source/web/bundle.sha256` records two digests, one per line as `inputs <hex>` and `dist <hex>`:
one over every workspace package's `package.json`, `src/**`, `index.html`, `vite.config.ts`,
`tsconfig.json` and `tsconfig.build.json` plus the lockfile, and one over every file under `dist/`, the bytes that
ship. Every mode refuses a `dist/` holding another file than `index.html`, an `index.html` over
1 MiB, or a `<script src>`, `<link href>` or `<img src>` outside inline script, style, title and
textarea bodies that points at another file or a URL, reading each tag's attributes one
name-value pair at a time and only the first of a duplicated name, as HTML does (a quote opens a
value only after a name and `=`). Each of those bodies ends at the first close tag of its own name
followed by whitespace, `/` or `>`, as HTML ends it. It refuses any HTML comment outside those
bodies and quoted attribute values rather than parse where the comment ends, and likewise any
`xmp`, `iframe`, `noembed`, `noframes`, `noscript` or `plaintext` element, any end tag carrying
attributes, and any tag it cannot read the way HTML does (a quote in an attribute name, an
unterminated quoted value). It refuses any `<base href>`, because a base
redirects every in-page and relative reference on the page. `--write` refuses a symlinked
`bundle.sha256` and replaces the file with a `rename(2)` of a temp file rather than writing into
it. It does not read CSS `url()` or `@import`, `style`
attributes, or the `src` or `srcset` of any other element, so the reviewer owns those in the
`dist/` diff. `scripts/bundle-hash.test.sh` exercises each refusal and the workflow runs
it first. `source/web/scripts/bundle-hash.sh --check` recomputes both
and fails when either differs from its recorded one — an input changed without a rebuild, or
`dist/` changed without a re-record — and requires `dist/index.html` to exist. A hand edit to the
bundle followed by `--write` agrees with itself, so on `pull_request` the workflow runs
`--check-against` the merge-base of `github.event.pull_request.base.sha` and the head instead
(checked out with `fetch-depth: 0`, the base sha passed through `env:`): that also reads
`bundle.sha256` as recorded at the merge-base and fails when the recorded `dist` digest moved
while the recorded `inputs` digest did not, since a legitimate rebuild always follows a change to
something the bundle is built from. When the inputs changed too, nothing verifies that `dist/` is
what they produce — that needs a rebuild, which ADR 0010 rules out — so the reviewer owns the
`dist/` diff whenever it moves. A merge-base with no `bundle.sha256`, or one recording no
`dist` digest, has nothing to compare against, and that comparison is skipped with a message
saying so. On `push` to `main` it runs `--check`. None of it needs Node, since `dist/` is
committed so `go build` never does, nor rebuilds the bundle, so nothing depends on Vite being
byte-reproducible (ADR 0010). It triggers on `pull_request` and on
`push` to `main`, both path-filtered to `source/web/**` and the workflow itself. It is not a gt
stage, so it reports a check of its own and is not in `ci-gate`'s `needs`: a red result is
visible on the pull request but does not block a merge. That is also why the path filter is
safe — a filtered workflow that branch protection required would leave every pull request
not touching `source/web` waiting on a check that never reports.

**`web-bundle-rebuild.yml` and `web-bundle-commit.yml` give a Dependabot bump of `source/web` the bundle that guard checks.**
The first builds the pull request's own head, never the synthetic merge commit, with a read-only token and no secret, which is the only place the bumped dependencies' code runs, and uploads `index.html` as `web-bundle-dist`. Every head is built, the App's own rebuild commits included: nothing on a branch proves who wrote a commit, and a skipped build would leave a hand-edited bundle in place. The second runs from the default branch on `workflow_run` in the `gt-bot` environment, grouped per head commit. It reads the artifact's archive itself, refusing anything but one regular, stored or deflated `index.html` within 1 MiB before it reaches the disk, and refuses a branch that differs from its merge base (renames read as a deletion and an addition) in anything beyond manifests, the lockfile, `bundle.sha256` and `dist/index.html`. It installs the file by renaming a temporary file into a destination checked for links, and runs the default branch's `bundle-hash.sh --write` between `::stop-commands::` markers, so nothing the branch carries is executed. It pushes only when the generated HTML or the recorded digests differ from the committed ones, with an App token minted for that push alone (`contents: write`) and an exact lease on the validated head. When `main` changed `source/web` since the branch left it, nothing is pushed: the branch is brought up to date the usual way and its next build comes back. The commit is the App's, so `dependabot-auto-merge`'s referral bypass does not merge it: the `dist/` diff stays the reviewer's.

The rest of this section describes what `lydite-pr.yml` and `lydite-baseline.yml` did — neither
exists in this repository any more, both superseded by the lydite stage above — kept for
whatever replaces them to be checked against.

**Everything lydite once said about a pull request was `lydite-pr.yml`, and it was not a gt
stage.** The referral, the scan and the gated suites ran in parallel and a `publish` job
rendered one standing comment from all three (see [surface.md](surface.md)). It could not be a
stage: `gt repo config` accepts exactly `preflight, build, test, end2end`, so there was no stage
a publish could be, and `statuses: write` could not be granted to a called stage. The
consequence was stated rather than hidden — lydite's own coverage gate did not block a merge,
which is the state `lydite/referral` is already in and for the same reason
([#34](https://github.com/lydite/lydite/issues/34)). A coverage regression and a scan finding
were advisory here for the same reason; what that costs and what closes it is
[#75](https://github.com/lydite/lydite/issues/75).

**`referral` only compares and holds no credential; `referral-publish` decides and publishes,
and runs a binary the change under review could not have written.** A component that opts a
Rust crate into `api_surface` has its public API compared via a real `cargo semver-checks`
build, which compiles and runs that crate's own `build.rs` and proc-macros — code the pull
request controls. The job that posts `lydite/referral` carries `statuses: write`, so it must
never itself run that code, and the `lydite` binary it runs must not be one the pull request
could have edited either — `setup`'s own `lydite-binary` artifact is built from the pull
request's checkout, so `referral-publish` checks out the base commit into `base/` and builds
its own binary there, and reads its one local action (`lydite-reports`) from that same trusted
tree rather than from the head checkout it also holds for reading exemptions and the diff.

**`referral` writes `.lydite-reports` under `head/`, because it runs `lydite review --dir head
--publish` against the pull request's own checkout rather than the job's own working
directory** — so the `lydite-reports` step that uploads it needs `path: head`, not the
composite's `.`-relative default. lydite/lydite#194 shipped this mismatch: no artifact ever
uploaded, so `publish` had nothing missing to report and no way to distinguish that from a run
that legitimately produced no referral verdict. `--expect` on `lydite publish` is what closes
the second half — a concern named there and found in none of `publish`'s `--reports` directories
now renders as its own unmeasured section, rather than being indistinguishable from a concern
the run never asked for. See
[`point-lydite-reports-path-at-the-checkout-lydite-used.md`](../rules/point-lydite-reports-path-at-the-checkout-lydite-used.md).

What this split protects is the credential and the binary, not the api-surface result itself.
`referral` writes the raw per-component comparison to an artifact via
`lydite review compare --write-surfaces`, and `referral-publish` (never re-running the
comparison) checks that document's base against the one it resolves itself and requires a
result named for every component this tree's own `components.yml` says opted in —
`reconcileSurfaces` refers rather than trusts a base or a component list the document only
claims. It does **not** verify a claimed-clean result's own content: a process a malicious
`build.rs` leaves running past its own subprocess call could still overwrite the artifact
with a well-formed document naming the right base and every opted-in component, each with an
empty finding list, before the upload step captures it — and `referral-publish` has no way to
tell that apart from a real clean comparison without re-running it, which would put the
credential back in the same process as the untrusted code. This residual gap is open and
tracked, not closed by this split.

Anything that runs a scanned repository's own code and reaches a job holding a write credential
needs the same environment and binary separation; see
[`give-untrusted-build-scripts-no-inherited-environment.md`](../rules/give-untrusted-build-scripts-no-inherited-environment.md).
`lydite review --publish` also refuses to run a Rust comparison in its own process when invoked
without `--surfaces`, referring it as uncomputable instead — the same credential-in-process risk
`RunQuietIsolatedEnv` cannot close on its own applies to any caller of the single-invocation
form, not only to this workflow.

**A mutant is bounded in time and not in memory, and that is a real limit.** `--timeout` (and the
derived three-times-baseline default) says how long a mutant's suite may run; nothing says how much
it may allocate. A mutant that turns a bounded loop into an unbounded one takes the machine down
before its deadline arrives — measured on a hosted runner, 14GB in eighty seconds against a timeout
that fired correctly at 1m46s and was already too late. The engine cannot fix that for a consumer's
code ([#109](https://github.com/lydite/lydite/issues/109)); what lydite can do in its own is write
loops whose bound belongs to the loop rather than to a counter its body advances.

**The failure has a signature worth recognising**, because it does not look like a failing gate: the
step reports exit 143, and every `if: always()` step and post-step after it is `skipped`. Those run
on a failure and on a cancellation alike, so a run where they do not is a runner that went away
rather than a job that failed — and on a hosted runner that is the OOM killer taking the agent. A
job timeout, a cancelled workflow and a superseded `concurrency` group all leave the post-steps
intact.

**The mutation job streams, and the test matrix does not.** A mutation run prints nothing for as
long as it takes — every mutant's line goes to the component's log, and that log reaches a reader
through an artifact the job uploads on its way out. A job that is killed never gets there, so the
whole run is lost and nothing says how far it had come, which is exactly the case `--stream` exists
for. The test matrix keeps its output captured for the reason `internal/executil` gives, where `Run` and
`RunOutput` are told apart: a suite's log is thousands of passing lines, and a CI log carrying all
of them buries the one component that failed.

**Both workflows cache the Go build graph, and not only `~/.cache/lydite`.** `~/.cache/go-build`
and `~/go/pkg/mod` hold the toolchain `go.mod` names, the modules and the compiled dependencies;
without them every job downloads and compiles the whole graph from cold on every run, and mutation
pays that before its first mutant — the one job whose budget is a suite run repeated a hundred
times. The key is `go.sum` and never the commit: a per-commit key writes a multi-gigabyte entry on
every push and evicts the rest of the repository's cache to hold copies of one graph. The entry the
pull-request jobs read is filled by `lydite-baseline.yml`, since a cache written on the default
branch is visible to every branch and one written on a branch is not.

**Both lydite workflows shard.** `lydite-pr.yml` is `setup` → `plan` → `test` (a matrix, each job
running `--affected --component <slice> --gate-coverage --gate-flaky` under `contents: read`) → `merge` →
`publish`. `plan`'s output feeds a second matrix beside it — `mutation` → `mutation-merge`, each
job running `--affected --component <slice>` under the same read-only token — because a shard is
the same conflict closure whichever command consumes it, and mutation shares a checkout with the
coverage gate and not a compilation. `lydite-baseline.yml` is `plan` → `measure` (the same matrix without `--affected`, since
ADR 0016 requires the default-branch run to be complete) → one `record` job, which is the only job
in either workflow granted `contents: write` and runs nothing from the repository. A `scan` job runs
beside the matrix and feeds the same `record`: a finding count is one of the history's scalars and
nothing else in that workflow produces one. It passes **no** `--diff-base`, because on the default
branch there is no change to scope to — so it covers the whole repository, every claim lands
unanchorable, and the count is the standing total rather than what one change introduced. That is
also why it is the one lydite job needing no `fetch-depth: 0`: since ADR 0032 a base is resolved
whenever `--diff-base` is given, and this job gives none. A `mutate` matrix job runs beside
`measure` too, `contents: read`, scoped with `--base-sha HEAD~1` rather than a merge-base —
the merge commit is its own merge-base against the default branch, which is why `measure`'s
unconditional, unaffected run has no equivalent scoping need and `mutate`'s explicit one does —
and `record` folds its `mutants.json` documents into the ledger alongside `measure`'s
measurements and `scan`'s findings. It invokes `lydite mutation --no-gate`: a survivor on the merge
commit is recorded, not gated, so it no longer turns `lydite-baseline` red — the branch is gone by
the time anyone could act on it, and the remedy belongs to the pull request the survivor came from.
`lydite-pr.yml`'s own `mutation` matrix is unchanged and still gates; the gate belongs before the
merge, not after it. See
[ADR 0048](../../docs/adr/0048-a-post-merge-mutation-run-records-its-survivors.md).

Each shard uploads its report directory under `lydite-shard-<name>`, not `lydite-reports-<name>`:
`publish` reads the latter, and a shard's document rendered as a `test` section of its own would put
one section per shard under one heading, each answering about part of the repository. The baseline
scan uploads under `lydite-scan-repository` for the mirror-image reason — it is not a shard, and
`record` downloads both patterns into one directory so the fold walks them together.

`ci-end2end.yml`'s `proving ground — coverage gate` job is what holds all of that to a real
repository: the plan, a baseline miss measured in a throwaway worktree, the recording, the shards
that must then *hit* the cache, and the fold. It is the only job whose failure to record is
caught: `lydite-baseline.yml` runs `lydite test record` too, but on pushes to the default branch
alone, where a baseline nothing writes costs a slower run rather than a red one.

**It runs those steps twice, over a declaration of four components and over one narrowed to one.**
A cargo or npm workspace is one component by lydite's model, so a single-service repository plans
exactly one shard — and `actions/download-artifact` gives a lone match no subdirectory of its own,
extracting it straight into `path`. This repository declares two components and its own matrix
therefore always nests, so the flat layout every fold has to read is reached from no run here
unless a leg goes looking for it. The count is a matrix parameter and not a second job, because
between two jobs the narrow one is the one that stops being maintained. The one-component
declaration is derived from the proving ground's own — the kept component is named by the matrix
and each dropped component's directory becomes an exclude — so a rename over there moves the leg
with it instead of leaving orphans behind.

The legs differ in two places and nowhere else. The one-shard leg sends its shard through a real
`upload-artifact`/`download-artifact` round trip, which is what produces the flat layout its fold
then reads; the other folds the report directories the runner already holds. Every download in the
one-shard leg is of an artifact that job itself just uploaded, and goes through
`.github/actions/download-own-artifact`: an artifact is not downloadable the instant its upload
finalizes — a listing that misses it downloads nothing without failing, one that holds only some
of several downloads those and succeeds, and one that holds it can still fail the fetch by ID — so
the composite retries a failed, empty or short download twice before failing the step or leaving
the fold's own emptiness check to fail. A caller that knows how many artifacts its pattern names
passes `expected`, and a download of two or more holding fewer subdirectories than that counts as
short; the nested-layout download is the one that does. Each retry empties `path` first, because a
lone artifact extracts flat and several nest, so what a partial attempt left would otherwise sit
beside the next attempt's layout and count as one more artifact. And the fold with one
shard's directory omitted — how a dead runner is exercised without one dying — belongs to the
four-component leg: omitting the only shard is a fold of nothing, which the other leg's own
emptiness check already covers. The assertions in `.github/assert-proving-ground.py` name the four
components the proving ground declares, so the one-component leg asserts inline what it can: one
shard planned, one baseline entry with counts and a producer, and one row each of `test(api)`,
`coverage(api)`, `coverage(repo)` and `patch(repo)` out of the fold.

That fold discovers its report directories the way `lydite-pr.yml`'s `merge` job discovers them,
and the two move together. Nothing calls one workflow's steps from another, so what the proving
ground holds is the shape of the discovery rather than the code performing it — a fold changed
there and not here leaves this leg failing against a layout the pull-request workflow has already
learnt to read.

The one-shard leg repeats this for `mutation-merge` and for `publish`, because each discovers its
report directories with its own independent check — `mutation-merge` by the document
(`mutation.json`) it finds, `publish` by whether a `lydite-reports-*`-named subdirectory exists at
all — and a change proven correct for `merge`'s discovery says nothing about the other two. The
mutation leg runs `lydite mutation` on the one declared component through the same
`upload-artifact`/`download-artifact` round trip and asserts the fold holds that component's row.
The publish leg goes further and builds both layouts on purpose: two real report artifacts
downloaded together, which nests, and a directory holding only a log and no document, uploaded
alone, which flattens — the exact shape of the regression this leg exists to catch, where a job
wrote logs and died before its document. `lydite publish` must still render that directory, as
"holds no report document", rather than drop the section, which is asserted directly on the
rendered comment rather than inferred from an exit code.

`ci-end2end.yml`'s `proving ground — mutation` job is the equivalent for the mutation engine, and it
needs one thing the others do not. A green `lydite mutation` says "nothing survived", which is what
an engine generating nothing reports too — so the probe plants two identical functions per
component, calls one from a test that asserts nothing and asserts every case of the other, and
requires every survivor to be in the first file and none in the second. The fixture is synthesised
onto a branch rather than committed to the proving ground: mutants come only from lines in the
change, so a survivor sitting on the default branch is in no later run's diff and the assertion
would pass forever having checked nothing. Rust and TypeScript run there or nowhere — Go needs no
worker directory, and this repository declares no Rust component.

`lydite scan --dir .` there is dogfooding rather than a formality: it is the only job that
exercises the scan/report path end to end against a real repository, and it caught a real bug
once (see the git history around the `go-version: "1.26.5"` pin below).

**Pin the exact Go patch version in workflows (currently `"1.27.5"`), never a bare minor (`"1.27"`).**
`actions/setup-go`'s `go-version: "1.27"` resolves to whatever `1.27.x` patch it has
cached/available, which is not necessarily the version this repo's `go.mod` `go`/`toolchain` line
pins — and critically, `go install`-ing an *external* tool (gosec, govulncheck) does **not** consult
the current module's `go.mod` toolchain directive the way building the module itself does. This bit
us for real: the self-scan's `govulncheck` step passed locally (toolchain directive respected) but
failed in CI (setup-go had installed an older, vulnerable patch) until `go-version` was pinned to the
exact `1.26.5`. If `go.mod`'s `go`/`toolchain` line is ever bumped, update every `go-version-file:` reference
and any literal `go-version:` to match in the same change.

`internal/toolchain` (see [toolchains.md](toolchains.md)) now also sets `GOTOOLCHAIN` from the scanned repo's own
`go.mod` before running any Go tooling, which fixes this class of drift for **consumers** — they no
longer need to pin `go-version` on lydite's account. Keep the pins here regardless: this repo's
`ci-build` and `ci-test` jobs invoke `go` directly rather than through lydite, so nothing in that
mechanism covers them, and the self-scan benefits from the pin holding independently of the feature
it is dogfooding.

**The release pipeline is toleo's, and shares no machinery with `lydite-pr.yml`/`lydite-baseline.yml`
above.** `.toleo.yaml` declares one module, `source/cli`, tagged `vX.Y.Z` with no prefix; the four
`*-pin` modules are `exclude`d because they are Dependabot pins, not releases. `toleo repo sync`
renders `toleo.yml` and `.github/actions/toleo/` (managed: never edit them) and scaffolds
`toleo-build.yml`, `toleo-ship.yml` and `toleo-validate.yml` once, which this repository owns. The
pipeline starts only when `.toleo/release.yaml` changes: on the release pull request `toleo release`
opens, and on its merge, which builds, tags, ships and publishes the Release.

- `toleo-validate.yml` builds and tests (`go test -race`) the planned modules on the release pull request.
- `toleo-build.yml` first runs `lydite release check` against the release tag (a local tag at the
  release commit stands in for a pending one), so a declared break on a bump that does not admit one
  (ADR 0045) stops the release before any tag is public. It then builds the four `CGO_ENABLED=0`
  binaries (linux/darwin × amd64/arm64) at the release commit, named `lydite_<version>_<os>_<arch>`
  with the version unprefixed, stages `install.sh` beside them and writes `checksums.txt` over all of
  them. The
  `grammar_subset*` tags are the same list `ci-test.yml` runs the suite under, so a grammar named in
  neither fails at its first parse.
- `toleo-ship.yml` checks out the release commit and refuses to continue unless it is on the default
  branch, since that commit supplies the minisign build and the public key that handle the secret key.
  It replaces the draft Release's assets with the built ones, fails unless the draft's asset set is
  exactly the built set and every asset matches `checksums.txt`, then signs the build's own
  `checksums.txt` and uploads the `.minisig`. `toleo.yml` then makes the Release public. A draft stays
  writable by any token holding `contents: write`, so an asset replaced between ship's check and the
  announce job's publish goes out unchecked; only assets `checksums.txt` lists are vouched for by the
  signature, and `install.sh` run through `curl | sh` is not verified against it.

**The release is signed.** One minisign signature over `checksums.txt`, which lists the SHA-256 of every
other asset, `install.sh` included, vouches for each of them. The ship job runs in the `release` environment, which holds the
`MINISIGN_KEY` secret, an unencrypted minisign secret key. minisign is installed from the pin module
(`go install tool`, see [tool-pins.md](tool-pins.md)), the key is written to `RUNNER_TEMP` with mode
0600 and deleted when the step ends, and the signature is verified against the committed public key
`source/cli/internal/selfupdate/minisign.pub` before anything is uploaded. A secret that does not match
that key fails the job and publishes nothing. `install.sh` and `lydite/actions`' `setup` keep
SHA-256-only verification.

A release is cut with the `bump-version` skill. A failed run is finished by running `toleo.yml` from
`main` with `workflow_dispatch`.


