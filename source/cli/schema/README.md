# schema

The JSON Schema of the documents lydite publishes, generated from `Contract` in
`internal/contract`.

The directory is the schema version: `v0/` holds the schema until the 1.0.0 release, and a
breaking change after it lands in a new directory beside the old one.

Do not edit `v0/lydite.schema.json` by hand. A test compares it with what `Contract`
generates and fails on any difference. Regenerate it from `source/cli/` with:

```sh
JSONSCHEMA_UPDATE=1 go test ./internal/contract
```
