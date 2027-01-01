# Tool version pins

> **The reference for every pinned tool version, `internal/pins` and `tools/pinsync`.**

lydite pins every tool it runs, which is the whole premise — and for a long time every one of
those pins was a Go string constant, invisible to Dependabot. A pinned security toolchain that
nothing ever ages out is a scanner that quietly goes stale while still reporting a pass, which
is the worst available failure. Every pin now lives in a real package-manager manifest that
Dependabot watches, colocated with the package that uses it:

| Tool(s) | Manifest | Runtime source |
|---|---|---|
| @biomejs/biome | `internal/typescript/biome-pin/package.json` + lock | the manifest itself (`npm ci`) |
| @microsoft/api-extractor | `internal/typescript/api-extractor-pin/package.json` + lock | the manifest itself (`npm ci`) |
| cargo-audit | `internal/rust/cargo-audit-pin/Cargo.toml` | parsed by `internal/rust/pins.go` |
| cargo-nextest | `internal/runner/cargo-nextest-pin/Cargo.toml` | parsed by `internal/runner/pins.go` |
| gotestsum | `internal/runner/gotestsum-pin/go.mod` | **a Go constant** in `internal/runner/pins.go` — see below |
| cargo-deny | `internal/rust/cargo-deny-pin/Cargo.toml` | parsed by `internal/rust/pins.go` |
| cargo-semver-checks | `internal/rust/cargo-semver-checks-pin/Cargo.toml` | parsed by `internal/rust/pins.go`, exported as `rust.CargoSemverChecksVersion` |
| semgrep | `internal/semgrep/requirements.txt` | parsed by `internal/semgrep/pins.go` |
| shellcheck (via shellcheck-py) | `internal/shell/shellcheck-pin/requirements.txt` | parsed by `internal/shell/pins.go`, installed via pipx the way semgrep is |
| gosec, govulncheck | `internal/golang/go-pin/go.mod` | **still Go constants** — see below |
| golangci-lint | `internal/golang/golangci-lint-pin/go.mod` | **a Go constant** in `internal/golang/golang.go` — see below |
| gitleaks | `internal/secrets/gitleaks-pin/go.mod` | **still a Go constant** — see below |
| minisign | `internal/selfupdate/minisign-pin/go.mod` | `toleo-ship.yml` installs it with `go install tool` from the pin module, so no version is restated anywhere else |

The npm toolchains install with `npm ci` from a committed lockfile into a cache directory keyed
by a **hash of that lockfile**. The old key was a hand-maintained string of concatenated version
numbers, so adding a dependency meant remembering to extend the key, and forgetting meant reusing
a cache directory that predated it — precisely how "every .ts file is silently skipped" would have
come back when the TypeScript parser was added. A lockfile hash cannot be forgotten.

golangci-lint has a pin module of its own, so that its large dependency graph and the
scanners' do not select versions for each other. It is built as released, with no
`golang.org/x/tools` chosen by lydite.

**Go tool pins are the exception, deliberately.** gotestsum's version is a constant in
`internal/runner/pins.go` for exactly the reason gosec's and govulncheck's are constants in
`internal/golang`, and its manifest is a module of its own rather than an entry in `go-pin`
because a pin is colocated with the package that uses it — and because the two are installed
under different rules: `go-pin`'s tools analyse source, so they are keyed by the Go toolchain
that will build them, and a wrapper that reads another command's output is not.

gitleaks follows gotestsum's pattern rather than `go-pin`'s: its version is a constant in
`internal/secrets/pins.go`, and `internal/secrets/gitleaks-pin/go.mod` is a module of its own
rather than an entry in `go-pin`, because gitleaks analyses no Go source and is keyed by its own
version alone. It carries one caveat `go-pin`'s tools do not: a `go install`ed gitleaks is built
without the release ldflags, so `gitleaks version` reports `version is set by build process`
rather than the pinned version — there is no "is the pinned version already installed" probe to
run, unlike `internal/semgrep`'s pipx pattern, and the version-keyed install directory is the
whole of the guarantee.

**Go is the one exception, deliberately.** `gosecPkg`/`govulncheckPkg` are const expressions that
concatenate the version at compile time, and `go:embed` cannot read files inside a nested module,
so the versions can't be read from `go-pin/go.mod` at runtime. The constants stay, and
`internal/pins` is what keeps them true. `go-pin` is a **separate module** rather than `tool` directives in lydite's own `go.mod`:
declaring them in the main module works, but drags gosec's entire dependency graph (grpc, protobuf,
`google.golang.org/api`, …) into code lydite never links — measured at go.mod 17→69 lines and
go.sum 17→114 — which would then generate a stream of irrelevant Dependabot PRs.

**gosec and govulncheck are built against a `golang.org/x/tools` lydite chooses.** Both read
the compiler's export data through that library, and `go install pkg@version` builds with
whatever it was released against — so a Go release that writes a newer export-data format than
the pinned library reads makes every import fail ("export data version 5 is greater than
maximum supported version 4"), and gosec reports having scanned nothing. Go 1.27 did exactly
that to gosec v2.29.0 (`x/tools` v0.49.0) and govulncheck v1.8.0 (v0.50.0); v0.51.0 reads it.
`gotool.EnsureWith` builds them in a throwaway module that requires the tool at its pin and
`golang.org/x/tools` at `xToolsVersion`, so minimal version selection takes the newer, and the
requirement joins the cache directory's name so raising it builds again. `xToolsVersion` is a
mirror of the `go-pin/go.mod` entry like the two scanner versions, and the floor is "at least
as new as the newest Go a scanned repository may declare" — raise it before that Go is
supported, not after a consumer's CI turns red. gosec already reports a build error in its
report as `Crashed`, so a reader that cannot import never renders as a clean run.

## A version stated twice: `internal/pins` and `go run ./tools/pinsync`

Some versions are stated a second time somewhere Dependabot cannot reach: the constants in
`internal/golang/golang.go` (gosec, govulncheck, `golang.org/x/tools`, golangci-lint),
`internal/runner/pins.go`'s `gotestsumVersion` and `internal/secrets/pins.go`'s
`gitleaksVersion`, all for the reason above, and `biome.json`'s
`$schema` URL, which Biome never fetches and an editor validates that file against — a stale one
has every local edit checked against the wrong schema. Dependabot edits a manifest and nothing
else, so a bump arrives with the mirror still stating the old version.

`internal/pins` is the whole of that rule: which manifests hold a version, which files restate
it, and how to read and write both. `Check` reports drift and `Write` resolves it, and
**nothing there ever edits a manifest** — Dependabot owns those, and a tool that wrote one would
be choosing a version rather than propagating one. `TestNoDrift` is the guard, in `go test`,
which is what `ci-gate` blocks on; `go run ./tools/pinsync` is the fix, and the failure names it.

**One package rather than a guard per pin.** The two it replaced each parsed their own manifest,
so `go.mod` require-line parsing existed twice and would have existed three times the moment
anything else needed it — and the copy that drifts is the one nobody is looking at. A new pin read
from its own manifest at run time has no mirror and belongs to no entry.

No workflow writes the mirror for a Dependabot pull request: the one that did needed
`pull_request_target`, which GitHub restricts on public repositories, and a failing check there blocks
`agtk pr wait` on every pull request. A bump therefore arrives with the mirror stating the old version,
`TestNoDrift` fails, and the fix is `go run ./tools/pinsync` in `source/cli`, pushed to the branch.
Whatever replaces that step must not use `pull_request_target`, must not compile the pull request's
source in a job that can push, and must push under an identity whose pushes start workflow runs —
a `GITHUB_TOKEN` push starts none (tracked in [#468](https://github.com/lydite/lydite/issues/468)).

**Each cargo tool gets its own manifest, and that is not tidiness.** cargo-audit and cargo-deny
cannot resolve in a shared dependency graph — cargo-deny's `krates` pins `petgraph =0.8.1` while
cargo-audit's `cargo-lock` pulls `0.8.2` — and a `[package]` manifest with no `src/lib.rs` doesn't
parse at all. Either way cargo errors, Dependabot's updater fails in a job log nobody reads, and the
pin silently stops being bumped: the exact failure this whole arrangement exists to prevent. `cargo
install` never shares a graph between two tools, so the conflict is invisible in normal use.
`internal/rust`'s `TestPinManifestsAreSeparate` guards against a well-meaning consolidation.

**Adding a new pin means two edits, and a cargo pin three:** the manifest, a
`.github/dependabot.yml` entry, and — for cargo only — an exclude in `.lydite/components.yml`.
A pin directory is deliberately not a component, so nothing scans or tests it; but cargo refuses
a `[package]` manifest with no target, so every cargo pin has to carry an (empty) `src/lib.rs` —
real Rust under the `cli` component that nothing builds — and `lydite scan` says so unless the
declaration excludes it. The current glob is `source/cli/internal/**/*-pin/**`.

**A cargo pin with no `src/lib.rs` is not merely untidy: Dependabot cannot read it.**
`cargo metadata` fails with `no targets specified in the manifest`, the updater errors in a job
log nobody reads, and that pin silently stops being bumped — the "pin nothing ages out" failure
ADR 0006 exists to prevent, arriving through the mechanism meant to prevent it. Both
`internal/runner` pins were in that state until this was noticed.
`internal/app`'s `TestLyditesOwnDeclarationLeavesNothingUnscanned` fails when a pin falls outside
it — the replacement for `internal/config`'s deleted `TestPinDirectoriesAreExcluded`, asserting
the property rather than the pin case. Nothing enforces the Dependabot entry, and a pin no bot
bumps is a scanner that quietly goes stale. See
[ADR 0006](../../docs/adr/0006-tool-pins-as-dependabot-manifests.md).


The projects under `source/cli/testdata/gradle/` pin the Gradle wrapper and plugin versions the
`gradle-fixtures` CI job runs on. Dependabot watches them through `.gt-repo.yaml`, and each entry's
note says what a bump has to regenerate: `gradle/verification-metadata.xml`, and for a wrapper bump
the jar's published SHA-256 in the job.

The minisign pin under `internal/selfupdate/minisign-pin` is a release-only pin: it installs the
tool `toleo-ship.yml` signs checksums with and never runs during a scan, test or mutation
measurement, so it stays outside the ruleset identity. `TestRulesetPinsCoverEveryDependabotDirectory`
exempts it by name, and fails if that exemption goes stale or becomes redundant.
