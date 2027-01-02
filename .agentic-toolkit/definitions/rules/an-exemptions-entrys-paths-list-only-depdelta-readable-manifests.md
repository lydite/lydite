---
description: "An exemption's paths list only files depdelta.Detect measures; a declaring manifest clears on a version-only edit, held to its base lockfile only when one exists."
---

# An exemption's `paths` list only the manifests `depdelta.Detect` actually measures

`versionsPatchAndMinor` and the added-dependency disqualifier both read a path's comparison from
`internal/reviewdecision`'s `measureDependencies`'s `[]ManifestDelta`, which `depdelta.Detect`
builds by recognising the diff's paths as a manifest. Three kinds are measured:

- **Lockfiles**: `go.mod`/`go.sum`, `Cargo.lock`, `package-lock.json`, `pnpm-lock.yaml`,
  `yarn.lock`, `requirements.txt` (exact `==` pins only), `poetry.lock`, `uv.lock` and
  `Pipfile.lock`, and Gradle's `gradle.lockfile`, `buildscript-gradle.lockfile` and
  `settings-gradle.lockfile`. Their pinned set is compared across the two trees.
- **GitHub Actions files**: a workflow under `.github/workflows/` and any `action.yml`/`action.yaml`.
  Their `uses:` references are compared, and a SHA pin is verified through its tag.
- **Declaring manifests**: `package.json`, `Cargo.toml` and `pyproject.toml`, through
  `depdelta.CompareDeclared`. An edit to one clears the `versions` condition only when it is
  version-only (one comparator, same operator, a patch or minor increase, nothing else in the
  file changed). When the base has a lockfile of its ecosystem in the manifest's directory or the
  nearest ancestor holding one, that lockfile must also be edited by the same change and its
  measured delta must name every package the requirement moved. With no such lockfile anywhere up
  to the repository root, the version-only edit clears on its requirement move alone. Any other
  edit to one is not a version bump: the condition is false and the change is referred.

A Gradle pin's version move is never eligible when HEAD's version is in no compile or runtime
classpath, which covers the whole of the buildscript and settings lockfiles, or when either version
is not plain `MAJOR.MINOR.PATCH`, or when no declared Kotlin component's walk reads the lockfile (it is outside every component's
directory, or under one the walk skips), so no advisory check reads it. A `versions:` condition needs both the `osv` row and
the licence row of every declared Kotlin component to pass. The licence row is unmeasured while a
licence is unreadable or unfetched, and the condition is not satisfied beside it.

A path `Detect` does not name is skipped outright rather than reported as unmeasured, so a
`paths` entry for a file outside these kinds lets an edit to it clear with nothing compared. Do
not list a path expecting a comparison it does not get. A declaring manifest with a base
lockfile is held to that lockfile moving; one with no base lockfile clears on its own
version-only edit, so listing it in `paths` for a component with no lockfile accepts that.

A tag ref, and the tag a SHA pin's comment names, is judged by version arithmetic on its name
and, for a SHA pin, by the tag resolving to the pinned SHA; nothing verifies who can create a tag
or branch of that name in the action's repository. Listing workflow files in `paths` accepts that
trust, so an owner who does not extend it to an action's repository leaves them out.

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
# edit is held to its base lockfile moving
paths:
  - source/cli/internal/rust/cargo-audit-pin/Cargo.lock
  - source/cli/internal/rust/cargo-audit-pin/Cargo.toml
```

Reasoning: [`agentic/references/referral-and-clearance.md`](../references/referral-and-clearance.md#an-added-dependency-refers)
and [ADR 0086](../../docs/adr/0086-every-version-bump-is-measured-from-the-diff-and-a-sha-pin-is-verified-through-its-tag.md).
