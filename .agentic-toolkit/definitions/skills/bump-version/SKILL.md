---
name: bump-version
description: |
  Use this skill when the user asks to cut/release/bump a new lydite
  version (e.g. "cut a new version", "release with the recent fixes",
  "tag a release"). Covers opening the toleo release pull request, what
  merging it publishes, and verifying the published release.
---

# Cut a lydite release

Releases are driven by **toleo**. `toleo release` opens (or updates) a release pull request that
carries the version bump, `source/cli/CHANGELOG.md` and the release plan `.toleo/release.yaml`.
Merging it to `main` starts `.github/workflows/toleo.yml`, which builds the binaries
(`toleo-build.yml`), tags `vX.Y.Z`, signs `checksums.txt` and uploads `install.sh`
(`toleo-ship.yml`), and publishes the GitHub Release. See ci.md for the pipeline and the signing
mechanism.

`install.sh` and `lydite update` resolve a version through the `releases/latest` redirect or an
exact `v<version>` tag. This repository has no floating major-alias tag; the `@v1` alias belongs
to `lydite/actions`, which releases separately.

## 0. Preconditions

- The changes to release are **already merged to `main`** and `main`'s CI is green. This skill does
  not merge pull requests, the release pull request included, unless the user says to.
- You are in the `gt` bare-repo layout; `gh` authenticates as the user in the root `.envrc`
  (`gh auth token --user <username>`). Read that user before any `gh` command.
- The working tree is clean, on `main`, up to date with `origin` (`git fetch origin --tags`).

## 1. Pick the version and notes

```bash
toleo status
```

prints each module's current version, the next one and the bump the commits since the last tag
imply. Commits are Conventional Commits, so the bump follows them; override it with
`--bump source/cli=minor|patch|vX.Y.Z`.

When the release carries what a commit subject cannot (a change in what a number or verdict means,
an upgrade step, a new major), write `docs/release-notes/<tag>.md` first and pass it with
`--notes source/cli=docs/release-notes/<tag>.md`. See release-notes.md. A patch release whose
commit list is the whole story needs no file.

## 2. Open the release pull request

```bash
toleo release --dry-run      # the plan, the diff and the pull request, changing nothing
toleo release                # opens or updates the release pull request
```

`toleo release` resets the release branch from `main`; it never touches `main` itself. The pull
request runs `toleo.yml`'s `release-pr` and `validate` jobs (`toleo-validate.yml` builds and tests
the planned module). Wait for them to pass.

## 3. Merge, and watch the release

After the user approves the merge, the push of `.toleo/release.yaml` to `main` starts the release:

```bash
gh run watch "$(gh run list --repo lydite/lydite --workflow toleo.yml \
  --branch main --limit 1 --json databaseId --jq '.[0].databaseId')" --exit-status
```

A run that fails part-way leaves tags or draft Releases behind. Finish it by running `toleo.yml`
from `main` with `workflow_dispatch`; it rebuilds every unfinished release at its release commit.

When the release touches signing or the pipeline workflows, a change to `.toleo.yaml` needs
`toleo repo sync` so the managed `toleo.yml` matches, and `toleo repo check` must report every file
`ok`.

## 4. Verify the published release

```bash
gh release view vX.Y.Z --repo lydite/lydite --json isDraft,isPrerelease,assets \
  --jq '{isDraft,isPrerelease,assets:[.assets[].name]}'
```

Expect `isDraft: false` and these assets: four `lydite_<version>_<os>_<arch>` binaries
(linux/darwin × amd64/arm64), `checksums.txt`, `checksums.txt.minisig` and `install.sh`. Then check
that the installer and the updater resolve it:

```bash
curl -fsSL https://github.com/lydite/lydite/releases/latest/download/install.sh | sh
lydite version
```

and that the body carries the version's changelog section, with the hand-written note above the
commit list when one was passed.
