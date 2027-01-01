# Configuration

> **The reference for `.lydite/config.yml` and `internal/config`.**

Every file that configures lydite lives in `.lydite/` at the scan root: `config.yml` here,
`components.yml` (see [components.md](components.md)), and `exemptions.yml` (see
[referral-and-clearance.md](referral-and-clearance.md)). One directory rather than a
family of dotfiles beside it, because a dotfile next to a dot-directory that both configure the
same tool is an arrangement nobody can predict the shape of from either half.

`.lydite/config.yml` is optional. It tunes no severity, and the one finding it suppresses is an
advisory listed under `kotlin.advisories.ignore`, Gradle having no in-source annotation for one;
every other suppression is an inline annotation such as `#nosec` or `nosemgrep` in the scanned repo.
`kotlin.licences.declared` suppresses nothing: it states a licence lydite cannot read, which the
policy then judges (see [Kotlin licences](#kotlin-licences)).
Beyond that it **opts out** of what lydite's default already does (run every check over
every declared component), and carries the numeric gate knobs
(`coverage.tolerance`, `coverage.patch.tolerance`, `coverage.floor`). `licence.policy.allow` is
the one **opt-in**: absent or empty, the licence gate reports "not configured" and gates nothing,
because inventing a default here has already failed this repository once — see
[ADR 0038](../../docs/adr/0038-a-licence-policy-gates-the-licences-a-change-introduces.md).
`shell.enabled` is the other opt-in, and for a different reason: ShellCheck fails a row on every
diagnostic it reports, style included, so on by default would fail a repository's build over
scripts it never asked lydite to lint the moment it named one `lang: shell` for the orphan gate
alone. A `lang: shell` component with `shell.enabled` unset or `false` renders its scan rows
`unmeasured`, naming the key that would turn it on, rather than a silent pass. See
[Scanning](scanning.md).

Keys that described a pipeline lydite no longer has are **rejected by name** rather than ignored:
`coverage.source` and the `coverage.{go,rust}` report paths, which located a report some other job
produced, and `rust.exclude` / `typescript.exclude` / `go.exclude`, which narrowed a walk for
manifests. lydite writes every coverage report itself and reads its units from
`.lydite/components.yml`, so those keys
have nothing left to say and are **rejected by name** rather than ignored (see [coverage.md](coverage.md)).
A top-level `license:` (the American spelling) is rejected the same way, naming `licence:` as the
correct key: `Config` has no `License` field, so `yaml.Unmarshal` would otherwise drop it silently
and the policy would read back empty.

See `internal/config/config.go` for the full schema; shape:

```yaml
rust:
  enabled: true          # set false to run no Rust check over any Rust component
typescript:
  enabled: true
  linter: biome          # the only accepted value. The retired "eslint" is rejected with an
                          # error rather than silently run under Biome (see linters.md).
  install: ""            # override the install-command auto-detection a JavaScript component's
                          # runner does from the lockfile, e.g.
                          # "corepack enable && yarn install --immutable"
go:
  enabled: true
kotlin:
  enabled: true          # set false to run no advisory or licence check over any Kotlin component
  advisories:
    ignore: []            # advisories accepted for one package each, e.g.
                          # - id: GHSA-xxxx-xxxx-xxxx      # or an alias, such as a CVE id
                          #   package: group:artifact
                          #   reason: why it does not apply
                          # All three are required. There is no version scope: an entry
                          # accepts the advisory at every version of the package.
  licences:
    declared: []          # the licence of a package whose POM's cannot be read, e.g.
                          # - package: group:artifact
                          #   licence: Apache-2.0         # one SPDX id or LicenseRef
                          #   reason: where the licence is stated
                          # All three are required. There is no version scope.
shell:
  enabled: false         # off unless a repository opts in: ShellCheck fails on every
                          # diagnostic it reports, style included, so a `lang: shell`
                          # component renders unmeasured (not a pass) until this is true
semgrep:
  enabled: true
  config: auto           # override to a custom registry ref/path if needed
secrets:
  enabled: true           # set false to run no secret scan at all. A false positive belongs in
                          # gitleaks' own .gitleaks.toml/.gitleaksignore at the scan root, not here.
licence:
  policy:
    allow: []              # SPDX identifiers this organisation may ship, e.g.
                          # [Apache-2.0, BSD-2-Clause, BSD-3-Clause, ISC, MIT, Unicode-3.0].
                          # Absent or empty is "not configured" — there is no separate
                          # enabled key, and the list itself carries that state (see
                          # docs/adr/0038). Each entry is validated as a real SPDX licence
                          # identifier at load time; "license:" (the American spelling) is
                          # rejected by name.
toolchain:
  enabled: true          # set false to keep the diagnostics but never download/install
                          # (air-gapped runners, or images that preprovision everything)
  # go/rust/node: deliberately unset. The versions come from the repo's own
  # manifests — see toolchains.md. These keys exist only as a local override.
  # There is no toolchain.pnpm or toolchain.yarn: a package manager's version
  # is read exclusively from packageManager in the workspace's own
  # package.json, with no config override at all — a repo whose pin needs
  # changing is a repo whose packageManager field needs changing, not
  # lydite's config (see toolchains.md).
coverage:
  tolerance: 0.1         # pp a coverage figure may dip below its baseline before the gate fails;
                          # absorbs sub-tenth measurement noise ("86.1% vs baseline 86.1%,
                          # regressed 0.0%"). Compared at display precision (tenths); 0 = fail any
                          # dip the report can show. Must be finite and non-negative — Load
                          # rejects anything else.
  floor: 0               # minimum coverage any single measured component must reach. 0 = off,
                          # which is the default: it is opt-in, so upgrading never starts failing
                          # a repo over a gap it has always had. This is the signal line-weighting
                          # removes — see coverage.md.
  patch:
    kotlin:
      enabled: true      # go, rust and typescript take the same key; each defaults to true
    tolerance: 0.1       # the patch gate's own dip allowance — deliberately independent, so
                          # loosening the aggregate knob never weakens the untested-new-code check
```

## Kotlin licences

A Kotlin component's licences are read from its dependencies' POMs (see
[Scanning](scanning.md#kotlin-reads-each-pins-licence-from-its-pom)) and judged by
`licence.policy.allow`.

**An Android app that uses Google Play services adds `LicenseRef-Android-SDK` to the allow list.**
Those artifacts are published under the Android Software Development Kit License, which has no SPDX
identifier, and lydite reads it as that `LicenseRef`.

```yaml
licence:
  policy:
    allow: [Apache-2.0, MIT, LicenseRef-Android-SDK]
```

A `kotlin.licences.declared` entry is used only where the POM's licence is unreadable: it never
replaces one that was read, and never stands in for a POM that could not be fetched. It covers
every version of its package.

`typescript.install` replaces the whole install; a component that needs one extra command beyond
an otherwise-normal install — a browser download, a codegen step — declares it in that
component's own `setup:` instead (see [components.md](components.md)), which runs after the
install rather than instead of it. See
[ADR 0055](../../docs/adr/0055-an-install-step-is-a-setup-command-and-the-override-still-coalesces.md).

Omitting the file, or omitting a section/key within it, keeps that value at its default — see
`internal/config/config_test.go` for the exact merge semantics.

