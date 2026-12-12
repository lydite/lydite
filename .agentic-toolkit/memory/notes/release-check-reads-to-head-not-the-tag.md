---
name: release-check-reads-to-head-not-the-tag
kind: gotcha
description: lydite release check reads the commit range to HEAD, never to the tag string being checked, because the tag being released may not exist as a ref yet.
anchors:
  - path: source/cli/internal/stages/release/commits.go
    blob: 6c4c2d12f520
  - path: source/cli/internal/gitstate/gitstate.go
    blob: e7430d0269b5
confidence: verified
---

`gitstate.PreviousTag(ctx, dir, tag)` deliberately does not require `tag` to be a real git ref — it reads it purely as a semver string, so a release can be checked from the commit it is about to be cut at, before any tag object exists.

`ReadCommits` (`source/cli/internal/stages/release/commits.go:28`) honours that model: `gitstate.CommitMessages(ctx, in.Dir, in.Previous, "HEAD")` (`gitstate.go:267`) bounds the range at `HEAD`, never at the tag; its input does not even carry the tag. Passing the tag as the upper bound fails with git's "unknown revision" whenever the tag is hypothetical — exactly the local or pre-release case. It is harmless in the real tag-triggered workflow, whose checkout is detached at the pushed tag, so `HEAD` and the tag are the same commit. Any second consumer of `PreviousTag` that reads the resulting range should read to `HEAD` too.
