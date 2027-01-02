# `internal` — package to reference

Every package here has a narrative at the repository root. Read the one covering the package
you are in before changing it; the doc comment says what the package does, and the reference
says why it is that way and what breaks if it changes.

| Package | Read |
|---|---|
| `app`, `selfupdate` | [`architecture.md`](../../../agentic/references/architecture.md) for how the commands sit above the flows, [`output-grammar.md`](../../../agentic/references/output-grammar.md) for the exit codes, and [ADR 0084](../../../docs/adr/0084-the-commands-run-on-vipengele-cli-core-and-a-referral-exits-4.md); [`AGENTS.md`](app/AGENTS.md) there names the reference for each command |
| `flow`, `stages/*`, `flows/*`, `trust`, `test/measure`, `test/run` | [`architecture.md`](../../../agentic/references/architecture.md) |
| `stages/publish`, `flows/publish` | [`architecture.md`](../../../agentic/references/architecture.md) for the flow, [`surface.md`](../../../agentic/references/surface.md) for the standing comment it renders |
| `stages/mutation`, `stages/shards`, `flows/mutation`, `shard` | [`architecture.md`](../../../agentic/references/architecture.md) for the flow and stage shape, and [`mutation.md`](../../../agentic/references/mutation.md) for what `lydite mutation` and `lydite mutation merge` decide |
| `stages/queue`, `flows/queue` | [`architecture.md`](../../../agentic/references/architecture.md) |
| `component`, `runner`, `nodedeps`, `cargotool` | [`components.md`](../../../agentic/references/components.md) |
| `compose`, `scheduler` | [`services-and-scheduling.md`](../../../agentic/references/services-and-scheduling.md) |
| `orphan`, `affected`, `pathmatch`, `gitdiff` | [`orphan-and-affected.md`](../../../agentic/references/orphan-and-affected.md) |
| `coverage`, `gitstate` | [`coverage.md`](../../../agentic/references/coverage.md), and [`mutation.md`](../../../agentic/references/mutation.md) for `gitstate`'s `--base-sha` revision resolution; [`referral-and-clearance.md`](../../../agentic/references/referral-and-clearance.md) and [`ci.md`](../../../agentic/references/ci.md) for `gitstate`'s `Tags`/`PreviousTag`, which `lydite release check` reads |
| `crap`, `annotation` | [`crap.md`](../../../agentic/references/crap.md) |
| `mutation` | [`mutation.md`](../../../agentic/references/mutation.md) |
| `treesitter` | [`crap.md`](../../../agentic/references/crap.md) and [`mutation.md`](../../../agentic/references/mutation.md) for the shared grammar tables, function spans and test-code classification both gates read; [`referral-and-clearance.md`](../../../agentic/references/referral-and-clearance.md) for the Kotlin reading referral makes; [`coverage.md`](../../../agentic/references/coverage.md) for exclusion resolution |
| `finding` | [`findings.md`](../../../agentic/references/findings.md) |
| `ledger`, `junit` | [`quality-history.md`](../../../agentic/references/quality-history.md) |
| `typescript` | [`linters.md`](../../../agentic/references/linters.md), and [`scanning.md`](../../../agentic/references/scanning.md) for the licence check and how each package manager's dependencies are read |
| `semgrep` | [`semgrep.md`](../../../agentic/references/semgrep.md) |
| `rust`, `golang`, `kotlin`, `shell`, `executil` | [`scanning.md`](../../../agentic/references/scanning.md) |
| `gradle` | [`scanning.md`](../../../agentic/references/scanning.md), and [`referral-and-clearance.md`](../../../agentic/references/referral-and-clearance.md) for the lost lock and the added dependency it refers |
| `maven` | [`scanning.md`](../../../agentic/references/scanning.md) for the Kotlin licence gate, and the [threat model](../../../docs/THREAT_MODEL.md) for what a POM may steer |
| `licence` | [`scanning.md`](../../../agentic/references/scanning.md) for the merge-base delta, and [`findings.md`](../../../agentic/references/findings.md) for how a pair is identified |
| `toolchain`, `download` | [`toolchains.md`](../../../agentic/references/toolchains.md) |
| `pins` | [`tool-pins.md`](../../../agentic/references/tool-pins.md) |
| `config` | [`configuration.md`](../../../agentic/references/configuration.md) |
| `secrets` | [`scanning.md`](../../../agentic/references/scanning.md), and [`tool-pins.md`](../../../agentic/references/tool-pins.md) for the gitleaks pin |
| `ui` | [`output-grammar.md`](../../../agentic/references/output-grammar.md), and [`surface.md`](../../../agentic/references/surface.md) for the comment |
| `referral`, `clearance`, `forge`, `depdelta`, `apisurface`, `rustapisurface`, `tsapisurface`, `declaration`, `reviewdecision` | [`referral-and-clearance.md`](../../../agentic/references/referral-and-clearance.md) |
| `relay` | [`referral-and-clearance.md`](../../../agentic/references/referral-and-clearance.md) |
| `threads` | [`surface.md`](../../../agentic/references/surface.md), and [`findings.md`](../../../agentic/references/findings.md) for what becomes one |
| `stages/threads`, `flows/threads` | [`architecture.md`](../../../agentic/references/architecture.md) |
| `stages/release`, `flows/release` | [`architecture.md`](../../../agentic/references/architecture.md) for the flow, and [`referral-and-clearance.md`](../../../agentic/references/referral-and-clearance.md) for the tag resolution it reads |

A `*-pin/` directory is a tool pin, not a component: see
[`tool-pins.md`](../../../agentic/references/tool-pins.md) before adding one.
