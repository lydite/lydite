---
description: A tool run under the scanned tree's own config never loads the tree's native code, writes where the config says, or quotes a file outside the tree.
---

# Never let a scanned tree's tool config load code or choose files outside the tree

The config is the change's own text and the tool runs with the scan job's credentials. Override
with a flag every setting that names a file the tool writes, build the tool so it cannot load a
plugin, and refuse the run over a path no flag overrides that reads outside the tree or in `.git`.

## Applies to

Any tool `lydite scan` runs under a config it discovers in the tree, and each version bump of one.

## Example

`golangciArgv` blanks every `--output.*.path`, `golangciInstall` sets `CGO_ENABLED=0`, and
`golangciRefusal` confines goheader's `template-path`.

Reasoning: [`scanning.md`](../../.agentic-toolkit/definitions/references/scanning.md#go-is-linted-with-golangci-lint).
