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

With the config inside the component, Biome also reads the configurations below it: one with no
`root` key, or `"root": true`, aborts the run, and one with `"root": false` is merged in and can
switch the security rules off for its subtree. With the config outside, Biome reads none. lydite
hides them with `!!` entries in `files.includes` for all four names Biome 2.6.10 discovers,
`biome.json`, `biome.jsonc`, `.biome.json` and `.biome.jsonc`
(`source/cli/internal/typescript/biome.json`; `biome_test.go`, `TestBiomeConfigHidesNestedConfigs`).
The dot-prefixed names are easy to miss, and hiding only the plain two leaves both failures open.
So nothing excludes a subdirectory inside a TypeScript component
(`docs/adr/0020-scan-on-components.md`).

A `--config-path` that contains `..` and starts inside the component does not reproduce the
parse failure; use a clean absolute path when testing.
