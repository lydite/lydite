# Release notes

> **The reference for `docs/release-notes/`.**

`docs/release-notes/<tag>.md` is the hand-written note for one release. `toleo release --notes
source/cli=docs/release-notes/<tag>.md` writes it into `source/cli/CHANGELOG.md` ahead of the commit
list, and `toleo publish` publishes that version's section of the changelog as the GitHub Release body.

A missing per-version file is deliberately not an error. Most patch releases are fully described by
their commit subjects, and requiring a file would make every release depend on remembering a step.
Write one when the release carries what a commit subject cannot: a change in what an existing number
or verdict *means*, an upgrade step consumers must take, or a new major. `docs/release-notes/v0.2.0.md`
is the worked example.

The note is read when the release pull request is opened, so it is passed to `toleo release` then and
lands in the pull request's diff, where it is reviewed.

Whether a version number may carry a declared break (`lydite release check`, ADR 0045) is a separate
question from this file: that check does not look at `docs/release-notes/` at all.
