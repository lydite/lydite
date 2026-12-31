---
about: "Escaping author-written text in a GitHub comment needs character references and a zero-width break, not backslashes"
saw:
  - source/cli/internal/gitdiff/comment.go
---

`gitdiff.CommentText` and `CommentInline` escape with character references because a backslash escape
does nothing inside an HTML block such as `<summary>` (`source/cli/internal/gitdiff/comment.go`).
GitHub adds mentions and issue links after parsing Markdown, so those are broken with a zero-width
character in the text, which a local Markdown parser cannot verify.

`ui.Comment.Render` escapes its text fields and writes `Headline` as given
(`source/cli/internal/ui/comment.go`), so `headline()` in
`source/cli/internal/stages/publish/build.go` escapes what it puts there.
