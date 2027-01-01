---
description: "Read paths from git with -z, or through gitdiff.HeaderPath for a patch header, never as raw quoted text."
---

# Read a path from git NUL-separated, or unquote it from a patch header

git C-quotes a path holding a double quote, backslash or control character whatever
`core.quotePath` says. Read raw, the name matches no file and no extension, so a gate silently
skips the file. With `core.quotePath=false`, a byte of 0x80 and above stays raw inside the quotes,
and unquoting turns one that is not UTF-8 into U+FFFD, a name no file has.

## Applies to

Any code reading paths from git output. Path lists (`--name-status`, `ls-files`, `ls-tree`) pass
`-z`. The `---`/`+++` headers of a patch go through `gitdiff.HeaderPath`, and the diff that
prints them pins `core.quotePath=true`, as `gitdiff.Config` does, so every high byte is an octal
escape.

## Example

```go
// wrong
file = strings.TrimPrefix(strings.TrimPrefix(line, "+++ "), "b/")

// right
file, err = gitdiff.HeaderPath(strings.TrimPrefix(line, "+++ "))
```
