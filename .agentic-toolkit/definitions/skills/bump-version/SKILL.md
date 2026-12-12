---
name: bump-version
description: |
  Use this skill when the user asks to cut/release/bump a new lydite
  version (e.g. "cut a new version", "release with the recent fixes",
  "tag a release"). Covers picking the semver bump, tagging the release
  (which fires .github/workflows/release.yml → goreleaser), and verifying
  the published release.
---

# Cut a lydite release

Releases are **tag-driven**: pushing an annotated `vX.Y.Z` tag to a commit
on `main` triggers `.github/workflows/release.yml` (build & test →
goreleaser), which publishes the GitHub release with the `lydite`
binary (linux/darwin, amd64/arm64), `checksums.txt`, its minisign signature
`checksums.txt.minisig`, and `install.sh`.

The release is **signed**. The `goreleaser` job runs in the `release`
environment (deployment rule: tags `v*`), which holds the `MINISIGN_KEY`
secret, an unencrypted minisign secret key. A probe step signs and verifies
against the committed public key `source/cli/internal/selfupdate/minisign.pub`
before goreleaser runs, and fails the job before anything is published when the
secret does not match it. See ci.md for the whole mechanism.

Exactly one tag is involved, and you push it: the immutable `vX.Y.Z` release
tag. It is the only thing that triggers anything.

**This repository has no floating major-alias tag.** `install.sh` and
`lydite update` both resolve a version through the `releases/latest` redirect
or an exact `v<version>` tag, so nothing here ever reads a `vN`, and
`release.yml` has no step that moves one. The alias belongs to
`lydite/actions`, whose consumers pin `uses: lydite/actions/scan@v1` — that
repo's own `release.yml` moves it, and fails the release if the remote did
not actually advance.

So if you find yourself reaching for `git push --force origin v0` in this
repository, stop: there is nothing here that consumes it, and nothing to
verify afterwards. Releasing a new version of the action is a separate task
in `lydite/actions`.

## 0. Preconditions

- The fixes to release are **already merged to `main`** and `main`'s CI is
  green. This skill does not merge PRs (see the repo CLAUDE.md rule). If the
  fix is still on a PR, stop and get it merged first.
- You are in the `gt` bare-repo layout; `gh`/`git` authenticate as the user
  in the root `.envrc` (`gh auth token --user <username>`). Read that user
  before any `gh`/push command.
- `git fetch origin --tags` so local tags and `origin/main` are current.
- **Dry-run goreleaser** from the tree you are about to tag:

  ```bash
  go run github.com/goreleaser/goreleaser/v2@latest release --snapshot --clean --skip=sign
  ```

  `--skip=sign` because a snapshot run otherwise signs, which needs minisign
  and a `MINISIGN_KEY_FILE` that only the `release` environment holds.

  `release.yml` runs only on a `v*.*.*` tag push, so nothing in CI ever
  exercises `.goreleaser.yml`. A config error therefore surfaces for the
  first time *during* the release, once the tag is already public. The
  snapshot runs the same config through the same before-hooks, builds and
  archives, stopping short of publishing. Expect four binaries, four
  archives and a `checksums.txt` (no `.minisig`, signing being skipped) under `dist/`; that directory is
  gitignored, so delete it afterwards or leave it.

  **A passing snapshot is not a passing release.** Snapshot mode disables
  whole pipes rather than merely skipping the upload — the git-state
  validation among them — so it cannot see a dirty worktree, a missing tag,
  or anything else that pipe checks. Watch the run output for `pipe skipped
  or partially skipped reason=disabled during snapshot mode`: whatever it
  covers is untested until a real tag. In particular, a step that writes a
  file into the working directory before goreleaser runs will abort the
  release with `git is in a dirty state` and pass the dry-run silently, so
  such files belong in `$RUNNER_TEMP`.

## 1. Pick the version

Find the current latest and what has landed since it:

```bash
gh release list --repo lydite/lydite --limit 5
git log --oneline "$(gh release view --repo lydite/lydite --json tagName -q .tagName)"..origin/main
```

The second command needs a release to exist; with none published yet, read
the whole history instead (`git log --oneline origin/main`).

Choose the bump by the **highest-impact change to the shipped binary**
since the last release (SemVer):

- **patch** (`vX.Y.Z+1`) — bug fixes only; no new user-facing behaviour.
- **minor** (`vX.Y+1.0`) — backward-compatible features / new flags / new
  scanner integrations.
- **breaking** (config schema changes, removed CLI surface, `lydite` baseline
  format changes) — the **leftmost non-zero component** increases: a minor
  bump while the line is `0.x` (`v0.2.0` → `v0.3.0`), a major bump from
  `1.0.0` onward. `1.0.0` is reserved for the dashboard release and is never
  reached by a break alone (ADR 0010).

`lydite release check` enforces that last rule at tag time: a range whose
commits declare a break — a `feat!:` subject or a `BREAKING CHANGE:` footer —
fails the release unless the tag is that bump (ADR 0045). It reads
declarations only, so it is no evidence that nothing else broke.

Nothing pins a CLI version: the action's `version` input defaults to
`latest`, so **every release reaches every consumer on their next CI run**,
major ones included (ADR 0010). The bump number is a description of what
changed, not a gate on who receives it — which is what makes the release
notes below the actual mechanism for warning anyone.

Config-only changes (e.g. a `dependabot.yml` edit) do **not** by themselves
warrant a release; only cut one when the binary changed.

Let `$VER` be the new version (e.g. `v1.3.1`) and `$SHA` the `origin/main`
commit to release.

## 2. Write the release notes, if this release needs them

`release.yml` assembles the release body from `docs/release-notes/_header.md`
plus `docs/release-notes/$VER.md` when that file exists, and goreleaser
appends its commit-derived changelog underneath. A missing per-version file
is deliberately not an error — most patches are fully described by their
commit subjects.

Write one when the release carries what a commit subject cannot: a change in
what an existing number or verdict *means*, an upgrade step consumers must
take, or a new major.

**The file has to be merged to `main` before the tag is pushed.** The
workflow reads it out of the tagged tree, so a notes file written afterwards
is not in the release and cannot be got into it without a new version.

## 3. Rehearse a signing or release-config change

When the release touches signing, `.goreleaser.yml` or `release.yml`, push a
release candidate first: an annotated `$VER-rc.0` tag (for example
`v1.3.1-rc.0`) on the commit to release. `prerelease: auto` publishes it as a
pre-release that never becomes `latest`. Check that the workflow's probe step
passed, and that the published pre-release carries `checksums.txt` and
`checksums.txt.minisig`:

```bash
gh release view "$VER-rc.0" --repo lydite/lydite --json isPrerelease,assets \
  -q '{prerelease:.isPrerelease, assets:[.assets[].name]}'
```

Then cut the real tag.

## 4. Tag the release and push

Annotated tag (matches existing release tags), at the exact `main` commit:

```bash
git tag -a "$VER" "$SHA" -m "$VER

<one bullet per change being shipped, e.g. fix(...) (#NNN)>"
git push origin "$VER"
```

The push fires `release.yml`. Nothing else triggers it — only tags matching
`v*.*.*`.

## 5. Verify

```bash
gh run watch "$(gh run list --repo lydite/lydite --workflow release.yml \
  --limit 1 --json databaseId -q '.[0].databaseId')" \
  --repo lydite/lydite --exit-status
gh release view "$VER" --repo lydite/lydite \
  --json tagName,isDraft,isPrerelease,assets \
  -q '{tag:.tagName, draft:.isDraft, prerelease:.isPrerelease, assets:[.assets[].name]}'
```

`assets` must list `install.sh` alongside the archives, the raw binaries,
`checksums.txt` and `checksums.txt.minisig`. It is the one asset goreleaser does not build — it is copied
in via `extra_files` — and the install line in the README
(`releases/latest/download/install.sh`) resolves to it, so a release missing
it breaks new installs while looking complete.

A person verifies the signature by downloading `checksums.txt` and
`checksums.txt.minisig` from the release and checking them against the public
key in the repository:

```bash
minisign -V -p source/cli/internal/selfupdate/minisign.pub -m checksums.txt
```

Then check the body, if step 2 wrote a notes file:

```bash
gh release view "$VER" --repo lydite/lydite --json body -q .body | head -40
```

The notes must appear above goreleaser's generated changelog. A green run is
not evidence of this: the assembly step writes `release-header.md` and passes
it with `--release-header`, and if that step is absent or the file is not
found the release still publishes — with the header silently missing.
