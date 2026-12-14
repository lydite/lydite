---
description: "An exemption's paths list only files depdelta.Detect measures; a declaring manifest clears alone only when its edit is version-only and its base lockfile moved with it."
---

# An exemption's `paths` list only the manifests `depdelta.Detect` actually measures

`versionsPatchAndMinor` and the added-dependency disqualifier both read a path's comparison from
`internal/reviewdecision`'s `measureDependencies`'s `[]ManifestDelta`, which `depdelta.Detect`
builds by recognising the diff's paths as a manifest. Three kinds are measured:

- **Lockfiles**: `go.mod`/`go.sum`, `Cargo.lock`, `package-lock.json`, `pnpm-lock.yaml`,
  `yarn.lock`, `requirements.txt` (exact `==` pins only), `poetry.lock`, `uv.lock` and
  `Pipfile.lock`. Their pinned set is compared across the two trees.
- **GitHub Actions files**: a workflow under `.github/workflows/` and any `action.yml`/`action.yaml`.
  Their `uses:` references are compared, and a SHA pin is verified through its tag.
- **Declaring manifests**: `package.json`, `Cargo.toml` and `pyproject.toml`, through
  `depdelta.CompareDeclared`. An edit to one clears the `versions` condition alone only when it
  is version-only (one comparator, same operator, a patch or minor increase, nothing else in the
  file changed) *and* the lockfile that resolves it at the base — in its directory or the nearest
  ancestor — is edited by the same change and its measured delta names every package the
  requirement moved. Any other edit to one is not a version bump: the condition is false and the
  change is referred.

A path `Detect` does not name is skipped outright rather than reported as unmeasured, so a
`paths` entry for a file outside these kinds lets an edit to it clear with nothing compared. Do
not list a path expecting a comparison it does not get; a declaring manifest is safe to list
only because its edit cannot clear on its own unless its lockfile moved with it.

## Applies to

`.lydite/exemptions.yml`'s `dependency-version-bump` entry (or any future entry with a
`versions:` condition), and `internal/depdelta.Detect`.

## Example

```yaml
# wrong: a path Detect does not name is never compared, so an edit to it
# alone clears with nothing measured
paths:
  - source/cli/internal/rust/cargo-audit-pin/rust-toolchain.toml

# right: a file Detect measures — a lockfile, or a declaring manifest whose
# edit clears only beside its own moved lockfile
paths:
  - source/cli/internal/rust/cargo-audit-pin/Cargo.lock
  - source/cli/internal/rust/cargo-audit-pin/Cargo.toml
```

Reasoning: [`agentic/references/referral-and-clearance.md`](../references/referral-and-clearance.md#an-added-dependency-refers)
and [ADR 0086](../../docs/adr/0086-every-version-bump-is-measured-from-the-diff-and-a-sha-pin-is-verified-through-its-tag.md).
