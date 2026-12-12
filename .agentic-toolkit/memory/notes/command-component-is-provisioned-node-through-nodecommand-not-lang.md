---
name: command-component-is-provisioned-node-through-nodecommand-not-lang
kind: gotcha
description: "A raw command: component with its own package.json gets Node and the pinned package manager through toolchain.Unit.NodeCommand, leaving Unit.Lang empty so nothing deciding by language sees TypeScript."
anchors:
  - path: source/cli/internal/test/run/env.go
    blob: 072306e03527
  - path: source/cli/internal/toolchain/require.go
    blob: 79beb282f12d
  - path: source/cli/internal/stages/mutation/run.go
    blob: e20eca4bd633
confidence: suspect
---

`ComponentUnits` (`source/cli/internal/test/run/env.go:127`) emits `Unit{Name, Dir, NodeCommand: true}` with `Lang` empty for a `command:` component with no runner and its own `package.json` — the same criterion as `installsNodeDeps` (`internal/test/run/prepare.go:111`, see [[command-component-joins-node-install-only-with-its-own-package-json]]). `toolchain/require.go:116` treats a `NodeCommand` unit with no `Lang` as TypeScript for requirements, so it gets the Node requirement, the pinned manager and the `toolchain.node` override; `Lang` staying empty keeps a `lang: shell` command beside a `package.json` from being TypeScript to anything deciding by language (ADR 0056, qualified by ADR 0079).

Mutation never reaches this: `prepareTarget` stops a command component at `KindRawCommand` (`internal/stages/mutation/run.go:354`). The remaining claims of the original finding (only `lydite test` builds these units, `lydite review` and `scanUnits` do not, a download failure ends in `pnpm: not on PATH`) were not re-verified, hence `suspect`.
