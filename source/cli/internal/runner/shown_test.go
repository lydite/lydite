package runner

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// The command a finding carries is meant to be copied, so it holds every filter
// whole however many or long they are, on one printable line.
func TestAShownCommandStaysWholeAndPrintable(t *testing.T) {
	args := []string{"--tests", "p.Ships\n\x1b[32mTest.ships"}
	for range 40 {
		args = append(args, "--tests", "com.example.shipping.ShipsTest.ships")
	}
	inv := Invocation{Name: "./gradlew", Args: args}
	want := `./gradlew --tests $'p.Ships\x0a\x1b[32mTest.ships'` +
		strings.Repeat(" --tests com.example.shipping.ShipsTest.ships", 40)
	if got := inv.ShownCommand(); got != want {
		t.Errorf("command %q, want %q", got, want)
	}
	if inv.Args[1] != "p.Ships\n\x1b[32mTest.ships" {
		t.Errorf("argv = %q, want it left as it is run", inv.Args[1])
	}

	long := strings.Repeat("TestShips|", 100)
	if got := (Invocation{Name: "go", Args: []string{"test", "-run", long}}).ShownCommand(); got != "go test -run '"+long+"'" {
		t.Errorf("command %q is cut short or unquoted", got)
	}
}

// A reported command pasted into a shell hands each argument over as one word.
func TestAShownCommandQuotesWhatAShellWouldSplitOrExpand(t *testing.T) {
	inv := Invocation{Name: "./gradlew", Args: []string{
		"--tests", "p.ShipsTest.ships on time", "--tests", "p.Outer$Inner.ships", "--tests", "it's", "", "-Pa=b,c@d%e+f:g/h_i",
	}}
	want := `./gradlew --tests 'p.ShipsTest.ships on time' --tests 'p.Outer$Inner.ships' --tests 'it'\''s' '' -Pa=b,c@d%e+f:g/h_i`
	if got := inv.ShownCommand(); got != want {
		t.Errorf("command %q, want %q", got, want)
	}
}

// What a shell reads out of a reported word is the argument the command was
// given, whatever an author put in it, and the word itself always prints. So is
// what it reads once a comment has rewritten the fences in it.
func TestAShellReadsAReportedWordBackAsTheArgument(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on PATH")
	}
	args := []string{
		"", "plain", "p.ShipsTest.ships an order", "p.Outer$Inner.ships", "$(id) `id` \"x\" *", "~", "a;b|c&d", "#x", "!x",
		"it's", `'`, `\`, `^ships \(now\) \d+\.$`, "café 注文",
		"a\u00a0b", "a\u200db", `^ships\u00a0it's \(now\)$` + "\u00a0", "\u00a0\\", "\u00a0'",
		"a\nPASS", "trailing\n", "\x1b[32m", "\u202eforged", "\x01f", "\x7f9", "\t\r",
		"\xff", "\xc3(", "\ufffd", strings.Repeat("ships\u00a0", 1000),
		"```", "ships ```; id; ```", "a`f", "it's `````",
	}
	words := make([]string, len(args))
	for i, arg := range args {
		words[i] = shellWord(arg)
		if strings.ContainsFunc(words[i], func(r rune) bool { return !strconv.IsPrint(r) }) || !utf8.ValidString(words[i]) {
			t.Errorf("shellWord(%q) = %q, which does not all print", arg, words[i])
		}
		quoted := strings.ReplaceAll(words[i], "```", "'''")
		out, err := exec.Command(bash, "-c", "printf %s "+quoted).Output() // #nosec G204 -- the quoting under test
		if err != nil || string(out) != arg {
			t.Errorf("bash reads %s as %q (%v), want %q", words[i], out, err, arg)
		}
	}
	out, err := exec.Command(bash, "-c", `printf '%s\0' `+strings.Join(words, " ")).Output() // #nosec G204 -- the quoting under test
	if want := strings.Join(args, "\x00") + "\x00"; err != nil || string(out) != want {
		t.Errorf("bash reads the words together as %q (%v), want %q", out, err, want)
	}
}
