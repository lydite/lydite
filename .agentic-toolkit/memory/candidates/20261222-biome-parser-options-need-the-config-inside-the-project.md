---
about: "Biome applies parser options only to files inside the project its config sits in"
saw: "implementing the in-component Biome config"
---

With Biome 2.6.10, `biome lint --config-path <dir outside the component>` applies lint rules and
`files.includes` to the component but not `css.parser.tailwindDirectives`, so every Tailwind
stylesheet fails with `parse` diagnostics. lydite therefore writes its config into the component
for each run (`source/cli/internal/typescript/biome.go`, `withBiomeConfig`).

Placing it there changes nested-config handling: a subdirectory `biome.json` with no `root` key
now aborts the run, where an out-of-tree config ignored it (`biome.go`,
`biomeNestedRootConfig`). Hiding nested configs with `!!` entries in `files.includes` stops the
abort but also removes the `"root": false` subdirectory exclusion that
`docs/adr/0020-scan-on-components.md` documents (`biome_test.go`,
`TestBiomeConfigLeavesNestedConfigsVisible`).

A `--config-path` that contains `..` and starts inside the component does not reproduce the
parse failure; use a clean absolute path when testing.
