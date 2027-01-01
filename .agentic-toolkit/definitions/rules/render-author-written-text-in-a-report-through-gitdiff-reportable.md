---
description: "Render a file name or manifest string a change's author wrote through gitdiff.Reportable before a report shows it."
---

# Render author-written text in a report through `gitdiff.Reportable`

A file name, package name or version is the change author's to write. A line break or escape
sequence in one draws rows of its own beside the verdict, and an unbounded one can push a comment
past the platform's size limit, so it is refused and tells a reader nothing.

## Applies to

Any row value or detail, reason line or disqualification evidence carrying such text. It is for
display only: matching and file access use the raw string.

`Reportable` does not neutralise Markdown. `ui.Comment.Render` escapes its text fields through
`gitdiff.CommentText` or `CommentInline`; `Headline` is written as given, so anything placed in it,
or posted to GitHub outside `Render`, is escaped by its caller.

## Example

```go
// wrong
detail = append(detail, res.Orphans...)

// right
for _, orphan := range res.Orphans {
    detail = append(detail, gitdiff.Reportable(orphan))
}
```
