---
description: "Read paths from git with -z, or through gitdiff.HeaderPath for a patch header, never as raw quoted text."
---

# Read a path from git NUL-separated, or unquote it from a patch header

git C-quotes a path holding a double quote, backslash or control character even with
`core.quotePath=false`. Read raw, the name matches no file and no extension, so a gate silently
skips the file.

## Applies to

Any code reading paths from git output. Path lists (`--name-status`, `ls-files`, `ls-tree`) pass
`-z`. The `---`/`+++` headers of a patch go through `gitdiff.HeaderPath`.

## Example

```go
// wrong
file = strings.TrimPrefix(strings.TrimPrefix(line, "+++ "), "b/")

// right
file, err = gitdiff.HeaderPath(strings.TrimPrefix(line, "+++ "))
```
