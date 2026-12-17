---
about: "bundle-hash.sh refuses only index.html-only dist, a 1 MiB cap, and a script src, link href or img src pointing outside; CSS url(), srcset and other elements' src pass, so the dist diff review owns them"
saw:
  - source/web/scripts/bundle-hash.sh
  - source/web/scripts/bundle-hash.test.sh
  - source/web/report/vite.config.ts
---

`external_refs` in `bundle-hash.sh` strips inline `<script>` and `<style>` bodies first (the minified
React bundle contains `<link ... href="` strings a plain grep would flag) and then reads only
`<script src>`, `<link href>` and `<img src>`. A `url()` or `@import` in CSS, an `<iframe src>`, a
`srcset` or a `style=` attribute is not read, so documentation must not present the guard as an
offline or origin guarantee. The guard also needs `perl`, and `git` for `--check-against`.

The single file comes from `vite-plugin-singlefile` plus `assetsInlineLimit` set high in
`report/vite.config.ts`; the fontsource CSS pulls every unicode-range subset (about eleven woff2
files) and the page still stays near 0.5 MB, so narrowing fonts to latin is not needed for the cap.

`bundle-hash.test.sh` builds fixture workspaces in a temp dir and requires a refusal case to name
its specific refusal on stderr, so a stale-digest failure cannot stand in for it; rewording a refusal
message must keep the substrings that test matches.
