---
name: bump-era-comes-from-the-previous-tag
kind: invariant
description: bumpAdmitsBreak decides whether a break is admitted from the previous tag's version era (0.x vs 1.x+), not the target's, so v0.2.0 to v1.0.0 still admits a break.
anchors:
  - path: source/cli/internal/stages/release/judge.go
    blob: 27262cc81907
confidence: verified
---

`bumpAdmitsBreak(previous, tag)` (`source/cli/internal/stages/release/judge.go:71`, called from the `judge` stage at `:51`) finds "the leftmost non-zero version component" (ADR 0010, ADR 0045) by inspecting `previous`, not `tag`: while `previous`'s major is `v0` the minor must increase (`:76`), or the whole version if `previous` is `v0.0.x` (`:78`); once `previous`'s major is non-zero only the major admits a break (`:74`).

Taking the era from the target tag instead is very nearly an equivalent mutant — it only differs on a release crossing `1.0.0`. `v0.2.0 → v1.0.0` must admit a break (ADR 0010's example): the comparison is over the prefix through `previous`'s leftmost non-zero component (`semver.MajorMinor` of `t` vs `p`), not the component alone, so the minor going 2 → 0 does not matter. A mutation survivor here means the "previous vs target" choice was swapped without checking that boundary case (`judge_test.go:101`).
