# Architecture

Read this before moving a module boundary, adding a dependency between modules or adding a component.
Terms in bold are defined in [CONTEXT.md](../CONTEXT.md), and the reasons are in [adr/](adr/). The detail
behind each area is in `.agentic-toolkit/definitions/references/`.

## Overview

`lydite` is one Go binary that scans, tests and measures the **Component**s a repository declares, and
decides whether a change may merge without a person reading it. It runs the same locally and in CI. Each
command writes a report document, and later commands fold, publish or display those documents. History is
kept on a branch named `lydite` in the repository itself, not in a database.

## Code map

```mermaid
flowchart LR
  app[app: commands, rows, exit codes] --> flows[flows: one per command]
  flows --> flow[flow: the engine]
  flows --> stages[stages: one job each]
  stages --> domain[domain packages]
  domain --> outside[git, GitHub, scanners, test runners]
```

Packages in this table are under `source/cli/internal/`. Smaller helpers are left out.

| Where | Purpose |
|---|---|
| `app` | every command, its flags, what it prints and its exit code |
| `flow`, `flows/*` | the engine that runs stages in order, and one wiring per command |
| `stages/*` | the steps, grouped by the command that owns them |
| `referral`, `reviewdecision`, `clearance`, `depdelta`, `declaration` | whether a change is referred, and who may clear it |
| `apisurface`, `rustapisurface`, `tsapisurface` | public API comparison for Go, Rust and TypeScript |
| `component`, `config`, `orphan`, `affected`, `scheduler`, `compose` | what a repository declares, what a run selects and in what order it runs |
| `golang`, `rust`, `typescript`, `kotlin`, `python`, `shell`, `semgrep`, `secrets` | one wrapper per scanner family |
| `gradle` | reading Gradle's dependency lockfiles |
| `maven` | reading the licence a Maven artifact's POM declares |
| `runner`, `test/*`, `coverage`, `crap`, `mutation` | running suites and measuring them |
| `toolchain`, `gotool`, `cargotool`, `nodedeps`, `download` | installing the pinned tools and runtimes |
| `contract`, `finding`, `ruleset` | the documents `lydite` writes, and their identity |
| `gitstate`, `ledger` | the `lydite` branch and the records on it |
| `trust`, `forge`, `relay` | the run's credential, GitHub, and the client of `pr-relay` |
| `executil`, `ui` | running a process, and the grammar of the output |

Outside the Go module:

| Where | Purpose |
|---|---|
| `source/cli/schema/v0` | the published JSON Schemas, generated from `contract` |
| `source/web/packages/sdk`, `source/web/packages/react` | types generated from those schemas, and the widgets that read them |
| `source/web/report` | the Report, built in a release and embedded through `reportbundle` |
| `source/cloud-services/pr-relay`, `source/cloud-services/oauth-exchange` | the two Workers, sharing `source/cloud-services/libs/github-app` |

## Invariants

Rule files named here are in `.agentic-toolkit/definitions/rules/`.

- **Invariant:** dependencies run one way: `app`, then `flows`, then `stages`, then domain packages. A
  stage is a function of its own input and imports no flow, no command and no other stage. (ADR 0059,
  `a-stage-is-a-function-of-its-own-in-and-imports-nothing-above-it.md`)
- **Invariant:** what `lydite` concludes about a repository runs as a flow. Only the tool managing itself,
  such as `version` and `update`, stays outside one. (ADR 0076)
- **Invariant:** `truststages.InitTrust` is the only stage that reads the environment. A command passes
  everything else in. (ADR 0061)
- **Invariant:** a stage reports its outcome as data, and `app` alone turns it into rows. Some test stages
  still return rows; new ones do not. (ADR 0065)
- **Invariant:** a gate that could not run is never shown as one that passed.
  (`a-gate-that-could-not-run-never-renders-as-one-that-passed.md`)
- **Invariant:** the verdict of a review is decided once, in `reviewdecision.Decide`, and rendered from
  there. (ADR 0072)
- **Invariant:** `contract` imports only the standard library. (`TestImportsOnlyTheStandardLibrary` in
  `source/cli/internal/contract/imports_test.go`)
- **Invariant:** a stage reads another command's document through a type of its own, never through the
  other command's. (ADR 0069,
  `bridge-another-commands-document-through-a-stage-owned-boundary-type.md`)
- **Invariant:** components are declared in `.lydite/components.yml`, never discovered. A source file no
  component covers is an **Orphan** and fails the run. (ADRs 0016 and 0020)
- **Invariant:** what can be measured again is a **Cache**, and failing to write it is not an error. What
  cannot is a **Ledger**, which is only appended to. (ADRs 0009 and 0029)
- **Invariant:** every tool `lydite` installs has its version in a manifest Dependabot watches, never only
  in a Go constant. (ADR 0006, `TestNoDrift` in `source/cli/internal/pins`)
- **Invariant:** the binary builds without cgo, and the module path stays `lydite/lydite`: nothing imports
  this module. (ADR 0010, `no-cgo-and-the-module-path-stays-lydite-lydite.md`)
- **Invariant:** `publish` and `report` hold no credential and post nothing. (ADRs 0074 and 0082)
- **Invariant:** the Workers have no runtime dependency and keep no state. (ADRs 0022 and 0080)

## Boundaries

`lydite` meets the outside at GitHub (`forge`), the relay (`relay`), git (`gitdiff`, `gitstate`), the
scanners and test runners (`executil`), the OSV advisory API (`kotlin`), Maven Central and Google's Maven repository (`maven`) and the publishers of tools (`download`). What crosses each, and who
is trusted, is in the [threat model](THREAT_MODEL.md).

Consumers reach `lydite` through [`lydite/actions`](https://github.com/lydite/actions), a separate
repository holding the actions and reusable workflows. The JSON documents are the interface between the two;
the printed text is not. (ADR 0010)

## Cross-cutting concerns

- **Exit codes** are part of the interface: 0 pass, 1 fail, 2 usage error, 3 incomplete, 4 referred, 130
  interrupted. (ADR 0084)
- **Failure**: a stage that writes more than once carries what already landed inside its error. (ADR 0073)
- **Concurrency**: the stages of a flow run in order. Components run in parallel inside a stage, under the
  scheduler. (ADRs 0017 and 0059)
- **Diagnostics** are written as they arise. (ADR 0068)
- **Releases** are cut by `toleo`, by merging the release pull request it opens. (`.toleo.yaml`)
- **Generated files**: `source/cli/schema/v0` comes from `contract`, and the sdk's types from the schema.
- **Interface text and visuals** follow [DESIGN.md](../DESIGN.md).

## What this is not

- Not a hosted dashboard: that lives outside this repository, and the Report is a single local page.
  (ADR 0082)
- Not a store of anyone's data: history stays in the repository it describes. (ADR 0009)
- Not an approver: `lydite` refers a change or lets it through, and never approves a pull request.
  (ADR 0013)
- Not an importable Go library: every package is `internal/`.
