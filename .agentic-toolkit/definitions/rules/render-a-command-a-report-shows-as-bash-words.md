---
description: "Render a command a report shows as bash words that read back as the argv it ran, never a space join and never cut."
---

# Render a command a report shows as bash words, one per argument

An argument can hold text the change's author wrote. Joined by spaces it does not paste back as
the argv that ran, a line break in it draws rows of its own beside the verdict, and a command cut
short cannot be run, so `gitdiff.Reportable`, which refuses long text, is not used on an argument. A
comment rewrites three backticks to three single quotes, which would close a word's quoting, so a
word holds no backtick. An argument naming a file only the running machine holds is left out through
`Invocation.ShownArgs`.

## Applies to

Any `source/cli` row detail or finding that shows a command for a reader to run.
`source/cli/internal/flaky/rerun.go`'s `commandText` and `shellWord` are the implementation.

## Example

```go
// wrong
command := strings.Join(append([]string{inv.Name}, inv.Args...), " ")

// right
command := commandText(inv)
```
