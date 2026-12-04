---
description: "Workflows pin the exact Go patch version, never a bare minor."
---

# Pin the exact Go patch version in workflows

`go-version: "1.27.4"`, never a bare `"1.27"`. `actions/setup-go` resolves a bare minor to
whatever patch it has, and `go install` of an external tool does not consult the current
module's `go`/`toolchain` line — so a govulncheck built by an older Go passes locally and fails
in CI. When `go.mod`'s `go`/`toolchain` line moves, every `go-version-file:`
reference and every literal `go-version:` moves in the same change.

Reasoning: [`agentic/references/ci.md`](../references/ci.md) and
[`agentic/references/toolchains.md`](../references/toolchains.md).
