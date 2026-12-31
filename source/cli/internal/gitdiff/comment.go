package gitdiff

import (
	"regexp"
	"strings"
	"unicode"
)

// breaker separates the halves of a mention, an issue reference or a bare URL.
// A platform links those from the rendered text, after every escape in it is
// decoded, so only a character between the halves stops it. The character has
// no width, so the text reads the same.
const breaker = "&#8203;"

// commentEscapes is each character a comment gives a meaning to, as a character
// reference. CommonMark never reads a reference as markup, and a reference also
// works inside an HTML element, where a backslash escape is shown as it is.
var commentEscapes = map[rune]string{
	'&': "&amp;", '<': "&lt;", '>': "&gt;",
	'\\': "&#92;", '`': "&#96;", '*': "&#42;", '~': "&#126;",
	'[': "&#91;", ']': "&#93;", '|': "&#124;",
	'@': "@" + breaker, '#': "#" + breaker,
	// A pair of dollars is math, around plain text or around a code span. The
	// breaker keeps the two apart once the reference is decoded.
	'$': "&#36;" + breaker,
}

// bareLink matches the start of a URL or an issue reference that a platform
// links with no markup around it, split where the breaker goes.
var bareLink = regexp.MustCompile(`(?i)(:)(//)|(www)(\.)|(\bgh)(-[0-9])`)

// CommentText is text as a comment may show it: one line, with nothing in it
// that a platform renders or links. It is safe in Markdown, in a table cell and
// inside an HTML element. It is for a comment only: a terminal and a JSON
// document show the text itself.
func CommentText(text string) string {
	return escapeComment(oneLine(text))
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func escapeComment(text string) string {
	runes := []rune(text)
	word := func(i int) bool {
		return i >= 0 && i < len(runes) && (unicode.IsLetter(runes[i]) || unicode.IsDigit(runes[i]))
	}
	var b strings.Builder
	for i, r := range runes {
		escaped, ok := commentEscapes[r]
		switch {
		case ok:
			b.WriteString(escaped)
		// An underscore inside a word is never emphasis, and most file names
		// hold one.
		case r == '_' && (!word(i-1) || !word(i+1)):
			b.WriteString("&#95;")
		default:
			b.WriteRune(r)
		}
	}
	return bareLink.ReplaceAllString(b.String(), "$1$3$5"+breaker+"$2$4$6")
}

// CommentInline is CommentText that keeps a code span, which is how lydite
// writes a command or a file name in a sentence. Nothing inside a code span is
// rendered or linked, so one an author writes is harmless too. A dollar beside
// a span is escaped like any other, so the pair cannot make math of it.
//
// It is for Markdown only: inside an HTML block a backtick is an ordinary
// character, and what the span holds would be live. A backtick that opens no
// span is escaped, so it cannot pair with one written after this text. A span
// holding a pipe is escaped as well, because a table cell ends at a pipe even
// inside a span.
func CommentInline(text string) string {
	text = oneLine(text)
	var b strings.Builder
	plain := 0
	for i := 0; i < len(text); {
		if text[i] != '`' {
			i++
			continue
		}
		run := len(text[i:]) - len(strings.TrimLeft(text[i:], "`"))
		width := strings.IndexByte(text[i+run:], '`')
		end := i + run + width + 1
		if run != 1 || width < 0 || strings.HasPrefix(text[end:], "`") || strings.Contains(text[i:end], "|") {
			i += run
			continue
		}
		b.WriteString(escapeComment(text[plain:i]))
		b.WriteString(text[i:end])
		i, plain = end, end
	}
	b.WriteString(escapeComment(text[plain:]))
	return b.String()
}
