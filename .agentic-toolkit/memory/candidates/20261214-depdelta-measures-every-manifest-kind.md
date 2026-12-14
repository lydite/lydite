---
about: "depdelta.Detect now recognises every lockfile, the Actions files and the declaring manifests; a git read that fails is an error, never an absent path"
saw:
  - source/cli/internal/depdelta/manifest.go
  - source/cli/internal/reviewdecision/dependencies.go
  - source/cli/internal/reviewdecision/decide.go
---

The note `depdelta-unrecognized-manifest-skipped-not-unmeasured` describes `Detect` before this
branch: `package.json` and `Cargo.toml` are now recognised as declaring manifests
(`manifest.go`, compared through `depdelta.CompareDeclared`), `pnpm-lock.yaml`, `yarn.lock`,
`requirements.txt`, `poetry.lock`, `uv.lock` and `Pipfile.lock` are readable, and workflow and
`action.yml` files are `ManifestActions`. `measureDependencies` (`dependencies.go`) measures
lockfiles first and declaring manifests after, because a manifest edit is held to the base
lockfile's measured delta. A manifest edit that is not provably version-only sets
`ManifestDelta.NotVersionOnly`, which makes the `versions` condition false and adds neither a
disqualification nor a fingerprint input.

`showAtRevision` (`decide.go`) returns `present=false` only when `git cat-file -e` exits 128 with
git's missing-path message and the revision itself is a commit; every other failure, a cancelled
context included, is an error. Reading any git failure as "absent" makes a lockfile vanish on both
sides and the delta read as empty, which passes the versions condition. Tag lookups through
`TagResolver` carry their own time budget, separate from the context the git reads run under, so
an exhausted budget leaves a pin unmeasured and does not reach a lockfile read.
