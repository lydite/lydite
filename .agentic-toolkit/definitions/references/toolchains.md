# Toolchains

> **The reference for `internal/toolchain`** — the Go, Rust and Node runtimes lydite
> provisions, and the pnpm or yarn a TypeScript workspace pins alongside Node.

lydite provisions every tool it *runs* — golangci-lint/gosec/govulncheck via `go install` into a
version-keyed cache, cargo-audit/cargo-deny via `cargo install`, Biome via npm, Semgrep via pipx — under the
"pin the exact toolchain, don't reuse ambient installs" principle in `internal/golang`. The one
thing it long did *not* provision was the language toolchain it does that provisioning **with**:
`go`, `cargo` and `node` were simply assumed to be on PATH. `internal/toolchain` closes that.

Nothing was visibly broken before, and that matters for judging changes here: on a GitHub-hosted
runner Go is preinstalled and Go 1.21+ fetches whatever `go.mod` asks for, so the assumption held.
It was a robustness and determinism gap, not an outage — a self-hosted or container runner without
Go fails at `go install`, the version used is whatever the image ships rather than what the repo
declares, and with no shared module cache every run re-downloads.

**A toolchain is resolved per component, not per repository.** A component's `dir` is where its
manifest is read, so a workspace declaring `engines.node: >=22` and a tools package pinning 18 keep
their own runtimes — read across every `package.json` with the highest floor winning, they collapse
to one runtime chosen by a rule neither of them stated. Components resolving to the same
requirement are probed and provisioned once and share the result, so the common case costs one
diagnostic line rather than one per component.

It also makes lydite's answer and rustup's the same answer by construction: rustup selects a
toolchain from the directory cargo runs in, and that is now the same directory lydite read the
`rust-toolchain.toml` from.

**The environment is a value handed to each child, never a change to lydite's own process.**
Components run concurrently in one process, so a `PATH` written into that process can hold one Node
version — which is the whole of what "one runtime per repository" was. Two things about that are
easy to get wrong and invisible in argv:

- **A child's environment is a flat list where the last occurrence of a key wins.** Two callers
  each prepending their own directories produce two `PATH` entries and one is silently discarded.
  So `runner.Invocation` carries directories rather than a finished `PATH=` string, and
  `toolchain.Compose` is the one function that turns every caller's directories into the one entry.
- **`os/exec` resolves a bare program name against *this* process's `PATH`**, when the command is
  constructed; `cmd.Env` is applied afterwards and has no bearing on it. `executil` therefore
  resolves the program against the environment being handed to the child. Without it a toolchain
  lydite had just provisioned is one the child can use and the lookup cannot find — reproduced as
  `npm ci: executable file not found in $PATH`, printed immediately after lydite reported
  installing the Node that held it.

**Versions come from the repo's own manifests, never from `.lydite/config.yml`.**

| Language | Version source |
|---|---|
| Go | the `go` and `toolchain` directives in the component's own `go.mod`, higher of the two |
| Rust | `channel` in the component's `rust-toolchain.toml`, else the legacy bare `rust-toolchain` |
| TypeScript | `engines.node` in the component's `package.json`, else `.nvmrc` (component, then scan root) |
| pnpm / yarn | `packageManager` in the workspace root's `package.json` |

Those files are already authoritative and already enforced by the language's own tooling, so a
second copy in lydite's config could only agree redundantly or drift silently — and a stale
duplicate is worse than none, because it reads as authoritative. `toolchain.{go,rust,node}` in
`.lydite/config.yml` exist purely as a deliberate local **override**, which is a different thing from a
parallel source of truth. `toolchain.enabled: false` keeps the diagnostics and skips the
downloads.

**An ambient toolchain that already satisfies the declared version is used as-is.** Downloading
something already present and correct is pure cost, and on the runners lydite actually runs on
that is the common case — so the common path does no network I/O at all. `internal/toolchain`'s
`satisfied` is the single predicate for that decision; an unpinned requirement (a `stable` rust
channel, an `lts/*` .nvmrc, no declaration at all) is satisfied by anything present, since the repo
named no floor to be below. A toolchain that won't identify itself is treated as too old, because
it cannot be *shown* to satisfy a pin.

**`Env.Resolved` always names the toolchain actually installed, never the declaration that
asked for it.** A baseline's producer string and a tool cache's key both compare it verbatim,
so it has to identify one concrete release rather than a floor or a channel that could name
several. The ambient path already probes the toolchain in place, so its answer is exact. The
provisioned path re-probes under the environment provisioning just produced — its `PATH`
directories in front, its variables applied, the component's directory as the working
directory for Rust — after installation succeeds, rather than recording the manifest's raw
`"stable"` or `"1.26"`, which would describe every release that ever satisfied it and give
the same toolchain a different identity on every runner that installed it versus every
runner that already had it. If that re-probe itself fails, the provision has failed: the
environment is dropped (nil), and the component continues with what is on `PATH`, with a
`could not provision … installed, but its version could not be confirmed: <err> — continuing
with what is on PATH` warning printed once per component sharing the key. `Resolved` is never a
declaration, and no `Env` carries one. Three consequences follow from the nil environment:

- `Env.Key()` on it answers `ambient`, so a tool cache keys as though nothing was provisioned.
- `Version()` is empty, so the baseline producer string carries no toolchain half and a
  measurement taken this way compares against nothing — the producer-mismatch semantics of
  [ADR 0025](../../docs/adr/0025-a-baseline-records-its-producer-and-only-record-writes-it.md).
- A Rust override's `RUSTUP_TOOLCHAIN` is dropped with the rest, so `cargo` runs under the
  directory's own channel rather than the one the override named.

A package manager (yarn or pnpm) whose probe fails does not do this: the component's runtime
environment, Node included, stays intact.

Each language provisions differently, and only one of the three downloads anything:

- **Go** delegates to `GOTOOLCHAIN`. Any Go 1.21+ can fetch another toolchain itself, through the
  module proxy and verified against Go's checksum database — better provenance than lydite could
  hand-roll — so lydite just names the version. Only with no Go at all, or one older than 1.21,
  does it download a tarball from `go.dev`, taking the SHA-256 from the release index.
  **Go is pinned even when the ambient toolchain already satisfies the declaration** — the one
  ecosystem where "satisfied" is not the same as "nothing to do". `GOTOOLCHAIN`'s default (`auto`)
  does not only *upgrade*: `go install <tool>@<version>` run outside a module, which
  `internal/golang` does to fetch golangci-lint, gosec and govulncheck, makes the go command consult that
  **tool's** own `go.mod` and switch to whatever minimum it declares. `golang.org/x/vuln@v1.6.0`
  declares `go >= 1.25.0`, so an `auto` runner with Go 1.26 installed builds govulncheck with
  go1.25 — and a govulncheck built by an older Go rejects newer source outright. That is the exact
  failure recorded in [ci.md](ci.md), and it reproduces on a runner whose ambient toolchain is
  perfectly correct. `pinAmbientGo` therefore sets `GOTOOLCHAIN=local` in that case.
  `local`, not the declared version: the declaration is a *minimum*, so a `go 1.26` directive
  resolves to `go1.26.0` and pinning it would downgrade a runner already on 1.26.9 — backwards,
  when the newer patch is the one carrying the security fix. lydite's own `ci.yml` sets
  `GOTOOLCHAIN: local` by hand for exactly this reason; consumers now get it automatically.
  The probe reads the ambient version with `GOTOOLCHAIN=local` set for the same reason: `go
  version` inside a module honours that module's `toolchain` directive and reports the version it
  would switch *to*, which is not the one `local` would then select — measure and pin have to come
  from the same place, or lydite concludes "ambient is fine" and lands on an older toolchain than
  it just measured.
- **Rust** delegates to rustup, which already reads the same `rust-toolchain.toml` lydite does.
  This extends rather than contradicts `internal/rust`'s existing stance that the toolchain version
  "is the target repo's responsibility via its own rust-toolchain.toml". What it adds is
  materialising the channel up front with the `clippy` and `rustfmt` components the checks need —
  rustup would otherwise install it lazily in the middle of `cargo clippy`, where a missing
  component reads as a check failure rather than a setup step. With no rustup at all, lydite says
  so and continues rather than installing rustup behind the user's back.
  **The probe asks rustup, not cargo, and asks it from the component's own directory.**
  `rustup show active-toolchain`, run with the component's directory as the working
  directory, names the channel rustup would select there — the same selection a `cargo`
  invocation in that directory would trigger, since both read `rust-toolchain.toml` off
  the current directory. `rustup component list --installed --toolchain <name>` then
  confirms that channel carries both `clippy` and `rustfmt`; a channel present without
  either reads as not ready, since a missing component would otherwise surface mid-check
  as a failure rather than at the setup step meant to prevent it. A named channel
  (`stable`, `nightly`) has no version of its own to compare, so it is satisfied once
  rustup resolves and reports it as installed. With no rustup on PATH the component reads
  as not ready, falling through to provisioning, which then fails cleanly with a warning
  rather than reading as satisfied.

  Installing is not selecting, and the two come apart in exactly one case. rustup picks a toolchain
  by reading `rust-toolchain.toml` from the directory cargo runs in, which covers the normal case
  for free — `internal/rust` runs cargo inside the crate directory and a Rust component's
  instrumented variant runs inside the component's, so the file lydite read is the file rustup
  reads. A version supplied by `toolchain.rust` in
  `.lydite/config.yml` has no such file, so rustup cannot see it and would install the requested channel
  and then go on running the old default. `Requirement.Overridden` marks that case and
  `provisionRust` sets `RUSTUP_TOOLCHAIN` **only** then: applying it whenever a channel came from a
  manifest would override rustup's own per-crate selection — the thing `internal/rust` says not to
  second-guess — and would break a monorepo whose crates pin different channels.
- **Node** is the only one lydite downloads and unpacks itself, from `nodejs.org`, with the digest
  read from that release's `SHASUMS256.txt`. There is no assumable equivalent of GOTOOLCHAIN or
  rustup — nvm/fnm/volta are all optional and mutually exclusive. The `.tar.gz` is taken over the
  `.tar.xz` purely because Go's standard library decompresses gzip and not xz.
- **pnpm and yarn** are both downloaded from `registry.npmjs.org` rather than `nodejs.org`, into
  the same version-keyed `~/.cache/lydite` layout, checksum-verified before a byte is unpacked —
  but they are placed on PATH differently, because pnpm's own registry package is not a runnable
  script from major 12 on. `internal/nodedeps.PackageManager` reads a TypeScript workspace root's
  `package.json` for `packageManager` (`<name>@<exact version>[+<hash>]`, the field Corepack itself
  reads), and a component whose workspace names pnpm or yarn there gets a second
  `toolchain.Requirement` — carried on `Requirement.Manager`, since a TypeScript component can need
  both a Node and a package manager and `Lang` is `TypeScript` for either — for that manager
  alongside its Node one. Neither manager needs anything from the runner beyond the Node
  `internal/toolchain` already provisions: `packageManager` is honoured whether or not Corepack is
  installed at all, and a runner with no ambient pnpm reaches the exact release a workspace pins
  the same way it reaches the exact Node that workspace pins.

  **yarn** is unpacked behind a wrapper script that execs the package's own entry point under
  `node`, so it resolves the same provisioned Node the rest of the component's environment does
  rather than whatever `node` happens to be on the ambient PATH. `internal/toolchain.downloadPackageManager`
  resolves the pinned version's document from the registry (`@yarnpkg/cli-dist` rather than the
  `yarn` package, for a Yarn 2+ pin — the package Corepack itself resolves it to), and verifies the
  tarball against the registry's own digest for that version — SHA-512 from `dist.integrity` when
  the version publishes one, the SHA-1 `dist.shasum` every version carries otherwise.

  **pnpm ≥ 12** is provisioned as its own native `@pnpm/exe.<os>-<arch>` binary, installed
  directly as `bin/pnpm` with no node wrapper at all — glibc builds only, linux/darwin ×
  amd64/arm64, the same libc lydite's own Node provisioning assumes. Its pnpm registry package
  ships a shell placeholder at `bin/pnpm`, meant to be overwritten at install time by that
  package's own `preinstall` lifecycle script; lydite runs no lifecycle scripts, so `downloadPnpm`
  fetches the exe package's verified tarball itself, along a chain that starts at the repository's
  declared hash (checked against the pnpm tarball only) and, from the exe package onward, is
  anchored in the registry's own live SHA-512 digest rather than in anything the repository
  committed to for the executed binary itself — see [ADR 0077](../../docs/adr/0077-pnpm-is-provisioned-as-its-native-binary-and-a-pin-below-12-is-refused.md)
  for the full chain, what the declared hash does and does not cover, and why a GitHub-releases
  binary, `bin/pnpm.mjs`, and Corepack were all rejected. **A `packageManager` pin below pnpm major 12 is refused per component**, naming the
  manifest and the pin, rather than provisioned: nothing below 12 carries the exe-package split
  this provisions against. `toolchain.enabled: false` lifts the refusal, the same escape hatch
  every other toolchain override already has, letting the install run whatever pnpm is on PATH.

  Corepack is not the mechanism for either manager, for the same reason Node itself is not
  assumed present: Corepack's shims live inside Node's own install directory, which on a runner is
  not lydite's to write into, and fetching the registry tarball directly is no less reliable than
  asking Corepack to fetch the same tarball on lydite's behalf.

  **A package manager's declared version is an exact pin, never a floor.** Everywhere else in this
  file "satisfied" means "at least the declared version" — an ambient Go 1.26.9 satisfies a
  `go 1.26` directive, a newer patch and all. A package manager is different: Corepack enforces
  `packageManager` by refusing to run any release but the one named, because a newer pnpm can
  resolve and write a lockfile the pinned one would not, so lydite's own `satisfied` predicate
  requires the ambient version to equal the pin exactly, in either direction — an ambient release
  one patch newer than the pin is provisioned past exactly as one patch older is.

  npm needs none of this: it ships inside every Node release, so an npm pin is answered by the Node
  requirement beside it and `internal/toolchain` provisions nothing further for it.

  A `packageManager` field lydite cannot read is a hard error at requirement-resolution time, not a
  silent fallback to the lockfile-only detection `internal/nodedeps.Manager` already does — the same
  stance this file takes on a missing rustup: a field that is malformed, or that names a manager
  other than the one the workspace's own lockfile identifies, is a misconfigured repository, and
  guessing which of the two the repository meant risks installing with the wrong one and writing a
  lockfile the other half of the workspace does not use. `internal/nodedeps.Install` also checks a
  detected manager's binary against the composed PATH before running it, so a manager
  `internal/toolchain` failed to provision fails with a named `"<manager>: not on PATH — lydite
  could not provision it"` rather than exec's bare "executable file not found in $PATH" surfacing
  from inside the install step.

**Python is not provisioned.** There is no pin and no download: a `python-pytest` component runs
whatever `python3`, pytest and pytest-cov resolve on `PATH`, at the same cost as any `command:`
component. On a machine with a different interpreter the suite runs under that one, and a `uv` or
`poetry` install lands in a `.venv` that `python3` on `PATH` is not, so such a component reaches the
venv through a declared `env:` or a raw `command:`.

**The JDK and the Android SDK are not provisioned.** A `gradle-kotlin` component runs its project's
own wrapper against whatever the machine holds, and a missing one fails the run with Gradle's message
([ADR 0094](../../docs/adr/0094-a-gradle-component-runs-its-own-wrapper-and-its-coverage-is-attributed-by-package.md)).

**Provisioning failures warn; they do not fail the scan.** This step is preparation, not a gate,
and falling through to "whatever is on PATH" is exactly today's behavior — turning a working scan
into a hard failure over a network blip would be a regression, and if the toolchain really is
absent the next step fails loudly and specifically. What must not happen is failing *silently*, so
every reuse, substitution, skip and failure is named on stderr. Stderr, not stdout, deliberately: stdout carries the
report, and one command emits exactly one report — a warning interleaved into it would break
the grammar and, under `--json`, the document.

**Doing this in lydite rather than in each caller's CI is the point.** gt briefly grew a
`setup-go` step in its lydite stage (`19e4b77`, reverted in `a0ed107`) and it was wrong twice
over: it looked for `go.mod` at exactly one path, so wardnet — whose modules live under `wctl/` and
`sdk/wardnet-go/`, not the scan root — would silently have got nothing, and it put knowledge of Go
toolchains into gt, which would then have needed the same for Rust and TypeScript forever. lydite
already knows which languages a repository declares and where, so it reads each component's own
manifest. See [ADR 0004](../../docs/adr/0004-ensure-language-toolchains.md).

Downloads land in the same version-keyed `~/.cache/lydite` layout every other lydite-managed
install already uses, so a consumer caching that one path (as wardnet's workflow already does)
covers language toolchains too with no key change. Installs stage into a sibling temp directory and
are renamed into place, so an interrupted download can never leave a half-populated toolchain that
the next run mistakes for a complete one.

