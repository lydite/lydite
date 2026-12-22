---
about: "Biome applies parser options only to files inside the project its config sits in"
saw:
  - source/cli/internal/typescript/biome.go
---

With Biome 2.6.10, `biome lint --config-path <dir outside the component>` applies lint rules and
`files.includes` to the component but not `css.parser.tailwindDirectives`, so every Tailwind
stylesheet fails with `parse` diagnostics. lydite therefore writes its config, as
`lydite-biome.json`, into a fresh `.lydite-biome-*` directory in the component for each run
(`source/cli/internal/typescript/biome.go`, `withBiomeConfig`). A component that refuses the write
gets that directory in the system temporary directory, where parser options do not apply.

With the config inside the component, a subdirectory `biome.json` or `biome.jsonc` with no `root`
key, or `"root": true`, aborts the run; with the config outside it, Biome reads no nested config
(`biome.go`, `biomeNestedRootConfig` and `withBiomeConfig`). Hiding nested configs with `!!` entries in `files.includes` stops the
abort but also removes the `"root": false` subdirectory exclusion that
`docs/adr/0020-scan-on-components.md` documents (`biome_test.go`,
`TestBiomeConfigLeavesNestedConfigsVisible`).

A `--config-path` that contains `..` and starts inside the component does not reproduce the
parse failure; use a clean absolute path when testing.
