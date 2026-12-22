---
about: "A berry yarn.lock keeps the depender's original range when a root resolutions override replaces it"
saw: "Walking a workspace member's closure over a real Yarn 4 workspace errored on every member until resolutions were applied"
---

Under a root `package.json` `resolutions` override, a berry `yarn.lock` keys the entry by the
override while the depending entry's `dependencies` still states the range it asked for, so a walk
of the lockfile alone finds no entry. Yarn applies the first matching pattern in manifest order,
not the most specific one, so the overrides must keep their declared order.

- `source/cli/internal/typescript/yarnclosure.go`: `yarnMemberClosure`, `yarnResolutions.override`
- Yarn catalogs (`catalog:` ranges) leave the same gap and are not followed: same file.
