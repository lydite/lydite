package runner

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ShownCommand is the invocation as a report shows it: one line, which bash
// reads back as the argv it runs, less what ShownArgs leaves out.
func (inv Invocation) ShownCommand() string {
	args := inv.Args
	if inv.ShownArgs != nil {
		args = inv.ShownArgs
	}
	words := []string{shellWord(inv.Name)}
	for _, a := range args {
		words = append(words, shellWord(a))
	}
	return strings.Join(words, " ")
}

// bareWord is an argument bash takes as it is written.
var bareWord = regexp.MustCompile(`^[A-Za-z0-9_./:=,@%+-]+$`)

// shellWord is one argument as one bash word: every character of it prints, none
// is a backtick, and bash reads it back as exactly the argument. An argument can
// hold text the change's author wrote (a test's name, a file's path, a declared
// argument), so a line break shown as one would draw rows of its own beside the
// verdict, and an escape only Go reads would rerun some other test. A comment
// quotes the word in a fence and rewrites three backticks to three single
// quotes, which would close the quoting and leave the rest to the shell as
// syntax. It is never cut, since a command missing its end cannot be pasted.
func shellWord(arg string) string {
	if bareWord.MatchString(arg) {
		return arg
	}
	// U+FFFD prints, and is also what a byte that is not UTF-8 reads as.
	coded := func(r rune) bool { return !strconv.IsPrint(r) || r == utf8.RuneError || r == '`' }
	if !strings.ContainsFunc(arg, coded) {
		return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	}
	var b strings.Builder
	b.WriteString("$'")
	for i, r := range arg {
		switch {
		case coded(r):
			_, size := utf8.DecodeRuneInString(arg[i:])
			for _, c := range []byte(arg[i : i+size]) {
				fmt.Fprintf(&b, `\x%02x`, c)
			}
		case r == '\\' || r == '\'':
			b.WriteRune('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}
