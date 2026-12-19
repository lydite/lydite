---
about: "bundle.sha256's inputs digest moves on any SDK or react source or test edit even when the built dist does not, so the embedded copy stays unchanged"
saw:
  - source/web/scripts/bundle-hash.sh
  - source/web/bundle.sha256
  - source/cli/internal/reportbundle/reportbundle_test.go
---

`bundle-hash.sh --check` fails whenever a file in the workspace's inputs changes, a test file or
generated types included, because the `inputs` line hashes them. A types-only or test-only change
leaves the built `report/dist/index.html` byte-identical: `pnpm --filter @lydite/report build` then
`bundle-hash.sh --write` moves only the `inputs` line of `bundle.sha256`, the `dist` line and the
embedded `source/cli/internal/reportbundle/index.html` stay as they were. The `reportbundle` Go test
compares the embed to `dist` and to the `dist` line only, so it passes either way.
