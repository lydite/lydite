package publishstages

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/ui"
)

// tailLines is the bound the CLI passes as TailLines: the number of lines its
// log reader cuts a log at.
const tailLines = 40

// noLog is a ReadLog finding no log at all, which is what reading a row's log
// out of a directory that holds none answers.
func noLog(string, string) []string { return nil }

// reportDirWith is one report directory holding one document, the way a run
// leaves it behind and a CI job uploads it.
func reportDirWith(command string, rows ...ui.Row) ReportDir {
	return ReportDir{
		Dir:       "reports-" + command,
		Documents: []ui.Document{{Command: command, Rows: rows}},
	}
}

// buildComment runs BuildComment over gathered with nothing expected, no
// base, and no log to read.
func buildComment(t *testing.T, gathered ...ReportDir) ui.Comment {
	t.Helper()
	out, err := BuildComment(context.Background(), BuildIn{
		Gathered: gathered, ReadLog: noLog, TailLines: tailLines,
	})
	if err != nil {
		t.Fatalf("BuildComment: %v", err)
	}
	return out.Comment
}

// sortedNames is what keeps an undeclared concern's place in the comment
// stable across runs, rather than following Go's randomised map order.
func TestSortedNamesOrdersAlphabetically(t *testing.T) {
	got := sortedNames(map[string]bool{
		"zeta": true, "alpha": true, "mid": true, "kappa": true, "omega": true, "beta": true,
	})
	want := []string{"alpha", "beta", "kappa", "mid", "omega", "zeta"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sortedNames(...) = %v, want %v", got, want)
	}
}

// A hosting platform refuses a comment over its size limit, and a refused
// comment is no surface at all — which is the outcome this feature exists to
// prevent. Every failing row still appears in the table.
func TestQuotedOutputIsCappedButNoRowIsLost(t *testing.T) {
	doc := ui.Document{Command: "test"}
	for i := range detailCap + 3 {
		doc.Rows = append(doc.Rows, ui.Row{
			Status: contract.StatusFail,
			Label:  fmt.Sprintf("test(c%d)", i),
			Value:  "failed",
			Detail: []string{fmt.Sprintf("component %d blew up", i)},
		})
	}

	comment := buildComment(t, ReportDir{Dir: "reports", Documents: []ui.Document{doc}})
	body := comment.Render()
	if n := len(comment.Sections[0].Details); n != detailCap {
		t.Errorf("%d blocks of output were quoted, want %d", n, detailCap)
	}
	for i := range detailCap + 3 {
		if !strings.Contains(body, fmt.Sprintf("test(c%d)", i)) {
			t.Errorf("row for component %d is missing from the table:\n%s", i, body)
		}
	}
	if !strings.Contains(body, "3 further result(s)") {
		t.Errorf("the comment does not say how many failures it left out:\n%s", body)
	}
}

// A comment over the platform's limit is refused whole, so rows quoting output
// nothing bounds at its source must still fit in one.
func TestLongQuotedOutputFitsTheCommentAndKeepsBothEnds(t *testing.T) {
	long := []string{"first", strings.Repeat("é", 5000)}
	for range 78 {
		long = append(long, strings.Repeat("x", 250))
	}
	long = append(long, "last")
	doc := ui.Document{Command: "scan"}
	for i, row := range failingRows(detailCap) {
		if row.Detail = long; i == 0 {
			row.Detail, row.Log = nil, "web.log"
		}
		doc.Rows = append(doc.Rows, row)
	}
	out, err := BuildComment(context.Background(), BuildIn{
		Gathered: []ReportDir{{Dir: "reports", Documents: []ui.Document{doc}}},
		ReadLog:  func(string, string) []string { return long }, TailLines: tailLines,
	})
	if err != nil {
		t.Fatal(err)
	}
	comment := out.Comment
	if body := comment.Render(); len(body) > 65536 {
		t.Errorf("the comment is %d bytes, over the platform's limit", len(body))
	}
	for _, d := range comment.Sections[0].Details {
		if len(d.Lines) < 3 || d.Lines[0] != "first" || d.Lines[len(d.Lines)-1] != "last" {
			t.Errorf("%s quotes %q, want both ends", d.Title, d.Lines)
		}
		if quote := strings.Join(d.Lines, "\n"); strings.Count(quote, "the middle is left out") != 1 {
			t.Errorf("%s does not say once that it leaves lines out:\n%s", d.Title, quote)
		}
	}
}

// Escaping lengthens text several times over, so a bound on what an author wrote
// does not bound what the comment holds.
func TestEscapedCellsFitTheComment(t *testing.T) {
	names := strings.Repeat(strings.Repeat("@", 500)+", ", 8) + "…and 3 more"
	doc := ui.Document{Command: "test"}
	for _, row := range failingRows(8) {
		row.Label, row.Value, row.Log = row.Label+" "+names, names, names
		row.Detail = []string{strings.Repeat("x", 250), names}
		for range 40 {
			row.Detail = append(row.Detail, strings.Repeat("y", 250))
		}
		doc.Rows = append(doc.Rows, row)
	}
	comment := buildComment(t, ReportDir{Dir: "reports", Documents: []ui.Document{doc}})
	if body := comment.Render(); len(body) > 65536 {
		t.Errorf("the comment is %d bytes, over the platform's limit", len(body))
	}
	for _, row := range comment.Sections[0].Rows {
		for _, cell := range []string{row.Check, row.Result} {
			if got := len(gitdiff.CommentInline(cell)); got > cellBytes {
				t.Errorf("a cell is %d bytes, over %d", got, cellBytes)
			}
			if !strings.HasSuffix(cell, "…and 3 more") {
				t.Errorf("a cell lost its trailing count: %q", cell)
			}
		}
	}
}

// Claims name files, and a path is bounded by nothing.
func TestClaimsWithLongPathsFitTheComment(t *testing.T) {
	doc := ui.Document{Command: "scan", Rows: failingRows(detailCap)}
	for _, row := range doc.Rows {
		for range tailLines {
			doc.Findings = append(doc.Findings, contract.Finding{
				Row: row.Label, Path: strings.Repeat("d/", 2000), Message: "a claim",
				Anchor: contract.AnchorNowhere,
			})
		}
	}
	comment := buildComment(t, ReportDir{Dir: "reports", Documents: []ui.Document{doc}})
	if body := comment.Render(); len(body) > 65536 {
		t.Errorf("the comment is %d bytes, over the platform's limit", len(body))
	}
}

// Claims that fit the line bound can still pass the byte bound, and the count of
// what is left out covers both.
func TestEveryClaimIsShownOrCounted(t *testing.T) {
	for name, tc := range map[string]struct{ claims, bytes, shown int }{
		"over the byte bound":    {claims: 45, bytes: 150, shown: 26},
		"over the line bound":    {claims: 45, bytes: 20, shown: tailLines},
		"exactly the byte bound": {claims: 40, bytes: 99, shown: 40},
		"one byte more a claim":  {claims: 40, bytes: 100, shown: 39},
	} {
		t.Run(name, func(t *testing.T) {
			var found []contract.Finding
			for range tc.claims {
				found = append(found, contract.Finding{
					Path: "a.go", Message: strings.Repeat("x", tc.bytes-len("a.go ")), Anchor: contract.AnchorNowhere,
				})
			}
			lines := detailFor("", ui.Row{Status: contract.StatusFail}, found, noLog, tailLines)
			shown, counted := 0, 0
			for _, line := range lines {
				if strings.HasPrefix(line, "a.go ") {
					shown++
				} else if _, err := fmt.Sscanf(line, "%d more finding(s)", &counted); err != nil {
					t.Errorf("unexpected line %q", line)
				}
			}
			if shown != tc.shown || shown+counted != tc.claims {
				t.Errorf("%d shown and %d counted of %d, want %d shown", shown, counted, tc.claims, tc.shown)
			}
		})
	}
}

func TestALongPathLeavesTheRestOfItsClaim(t *testing.T) {
	got := claimLine(contract.Finding{
		Path: strings.Repeat("d", claimRunes+1), Line: 7, Rule: strings.Repeat("r", claimRunes+1), Message: "a claim",
	})
	want := strings.Repeat("d", claimRunes) + "…:7 " + strings.Repeat("r", claimRunes) + "… a claim"
	if got != want {
		t.Errorf("claimLine = %q, want %q", got, want)
	}
}

// leftOut is the count a section gives of its results that are not in it whole,
// which it gives at most once.
func leftOut(t *testing.T, s ui.CommentSection) int {
	t.Helper()
	if len(s.Items) == 0 {
		return 0
	}
	n := 0
	if _, err := fmt.Sscanf(s.Items[0], "%d further result(s)", &n); err != nil || len(s.Items) != 1 {
		t.Fatalf("%s has items %q, want one count", s.Title, s.Items)
	}
	return n
}

// Each document is within its own bounds, and together they are not.
func TestSeveralLongDocumentsFitTheCommentAndKeepEveryRow(t *testing.T) {
	var dirs []ReportDir
	for _, command := range []string{"review", "scan", "test", "mutation", "extra"} {
		rows := failingRows(detailCap + 1)
		for i := range rows {
			rows[i].Detail = slices.Repeat([]string{strings.Repeat("x", 99)}, 39)
		}
		dirs = append(dirs, reportDirWith(command, rows...))
	}
	comment := buildComment(t, dirs...)
	body := comment.Render()
	if len(body) > commentBytes || len(body) < commentBytes-quotedBytes {
		t.Errorf("the comment is %d bytes, want it under %d by less than one quote", len(body), commentBytes)
	}
	if len(comment.Sections) != len(dirs) {
		t.Fatalf("%d sections, want %d", len(comment.Sections), len(dirs))
	}
	var quotes []int
	for _, s := range comment.Sections {
		if s.Status != contract.StatusFail || s.Summary != "6 failed" || len(s.Rows) != detailCap+1 {
			t.Errorf("%s is %s, %q with %d rows, want it whole", s.Title, s.Status, s.Summary, len(s.Rows))
		}
		if got := leftOut(t, s); got != len(s.Rows)-len(s.Details) {
			t.Errorf("%s counts %d left out and quotes %d of %d", s.Title, got, len(s.Details), len(s.Rows))
		}
		quotes = append(quotes, len(s.Details))
	}
	// Equal sections give up their output in turn, the last one first.
	if want := []int{4, 3, 3, 3, 3}; !slices.Equal(quotes, want) {
		t.Errorf("sections quote %v rows, want %v", quotes, want)
	}
}

// The section quoting the most bytes gives up output, however few blocks it is in.
func TestOutputIsDroppedFromTheSectionQuotingMost(t *testing.T) {
	sections := []ui.CommentSection{
		{Details: []ui.CommentDetail{{Title: "a", Lines: []string{"short"}}, {Title: "b", Lines: []string{"short"}}}},
		{Details: []ui.CommentDetail{{Title: "c", Lines: []string{strings.Repeat("x", 100)}}}},
		{},
	}
	for _, want := range [][]int{{2, 0, 0}, {1, 0, 0}, {0, 0, 0}} {
		if !dropQuote(sections) {
			t.Fatal("nothing was dropped while a section quotes output")
		}
		if got := []int{len(sections[0].Details), len(sections[1].Details), len(sections[2].Details)}; !slices.Equal(got, want) {
			t.Fatalf("sections quote %v blocks, want %v", got, want)
		}
	}
	if dropQuote(sections) {
		t.Error("a block was dropped from sections that quote none")
	}
}

func TestThousandsOfRowsFitTheComment(t *testing.T) {
	for name, tc := range map[string]struct{ failing, passing int }{
		"mostly passing": {failing: 20, passing: 4000},
		"mostly failing": {failing: 4000, passing: 20},
	} {
		t.Run(name, func(t *testing.T) {
			var rows []ui.Row
			for i := range tc.passing {
				rows = append(rows, ui.Row{Status: contract.StatusPass, Label: fmt.Sprintf("scan(p%d)", i), Value: "passed"})
			}
			rows = append(rows, failingRows(tc.failing)...)
			referred := ui.Row{Status: contract.StatusRefer, Label: "referral", Value: "referred"}
			comment := buildComment(t, reportDirWith("review", referred), reportDirWith("scan", rows...))
			if size := len(comment.Render()); size > commentBytes || size < commentBytes-100 {
				t.Errorf("the comment is %d bytes, want it just under %d", size, commentBytes)
			}
			if len(comment.Sections) != 2 || len(comment.Sections[0].Rows) != 1 {
				t.Fatalf("the referral is not whole: %#v", comment.Sections[0])
			}
			s := comment.Sections[1]
			if want := fmt.Sprintf("%d failed, %d passed", tc.failing, tc.passing); s.Status != contract.StatusFail || s.Summary != want {
				t.Errorf("the section is %s, %q, want failed, %q", s.Status, s.Summary, want)
			}
			var passing, failing int
			for _, row := range s.Rows {
				label := fmt.Sprintf("scan(p%d)", passing)
				if row.Status == contract.StatusFail {
					label = fmt.Sprintf("test(c%d)", failing)
					failing++
				} else {
					passing++
				}
				if row.Check != label {
					t.Fatalf("row is %q, want %q: rows go from the end", row.Check, label)
				}
			}
			if failing != tc.failing && passing != 0 {
				t.Errorf("%d failing rows were dropped while %d passing ones stayed", tc.failing-failing, passing)
			}
			if got, want := leftOut(t, s), tc.failing+tc.passing-passing; got != want {
				t.Errorf("the section counts %d results left out, want %d", got, want)
			}
		})
	}
}

func TestACommentOfExactlyTheLimitIsLeftWhole(t *testing.T) {
	build := func(version int) ui.Comment {
		out, err := BuildComment(context.Background(), BuildIn{
			Gathered: []ReportDir{reportDirWith("test", failingRows(1)...)},
			Version:  strings.Repeat("v", version), ReadLog: noLog, TailLines: tailLines,
		})
		if err != nil {
			t.Fatal(err)
		}
		return out.Comment
	}
	exact := commentBytes - len(build(0).Render())
	if got := build(exact); len(got.Render()) != commentBytes || len(got.Sections[0].Details) != 1 {
		t.Errorf("a comment of the limit became %d bytes", len(got.Render()))
	}
	if got := build(exact + 1); len(got.Sections[0].Details) != 0 || leftOut(t, got.Sections[0]) != 1 {
		t.Errorf("a comment one byte over the limit still quotes output: %#v", got.Sections[0])
	}
}

func TestBoundQuoteAtExactlyTheBudget(t *testing.T) {
	var lines []string
	for range quotedBytes / 100 {
		lines = append(lines, strings.Repeat("x", 99))
	}
	if got := boundQuote(lines); !slices.Equal(got, lines) {
		t.Errorf("a quote of exactly the budget was cut to %d lines", len(got))
	}
	over := slices.Concat(lines, lines[:1])
	if got := boundQuote(over); len(got) != len(over) || !strings.Contains(got[20], "the middle is left out") {
		t.Errorf("one line over the budget keeps %d lines, want exactly the budget and the notice", len(got)-1)
	}
	lines[0] += "x"
	got := boundQuote(lines)
	// 39 lines fit, one byte short of 40: the start takes the odd one.
	want := slices.Concat(lines[:20], got[20:21], lines[21:])
	if !slices.Equal(got, want) || !strings.Contains(got[20], "the middle is left out") {
		t.Errorf("one byte over the budget keeps %d lines, want all but one of the middle", len(got))
	}
	exact := []string{"  " + strings.Repeat("y", claimRunes-2)}
	if got := boundQuote(exact); !slices.Equal(got, exact) {
		t.Errorf("a line of exactly the cap became %q", got)
	}
}

// failingRows is n failing rows, each carrying a detail of its own.
func failingRows(n int) []ui.Row {
	var rows []ui.Row
	for i := range n {
		rows = append(rows, ui.Row{
			Status: contract.StatusFail,
			Label:  fmt.Sprintf("test(c%d)", i),
			Value:  "failed",
			Detail: []string{fmt.Sprintf("component %d blew up", i)},
		})
	}
	return rows
}

// The further-results line tells a reader the quoted output stops short. A
// section whose failures all fit under the cap — none, some, or exactly the
// cap — quotes every one of them and says nothing was left out.
func TestASectionWithinTheCapQuotesEveryFailureAndLeavesNothingOut(t *testing.T) {
	for _, failing := range []int{0, 1, detailCap - 1, detailCap} {
		t.Run(fmt.Sprintf("%d failing", failing), func(t *testing.T) {
			rows := append(failingRows(failing),
				ui.Row{Status: contract.StatusPass, Label: "scan(cli)", Value: "passed"})
			comment := buildComment(t, reportDirWith("test", rows...))
			got := comment.Sections[0]
			if len(got.Details) != failing {
				t.Errorf("%d blocks of output were quoted, want %d", len(got.Details), failing)
			}
			if len(got.Items) != 0 {
				t.Errorf("items = %q, want none when no failure was left out", got.Items)
			}
		})
	}
}

// A section's summary names every state its rows are in, in a fixed order, and
// names no state none of them is in.
func TestCountsNamesOnlyTheStatesItsRowsAreIn(t *testing.T) {
	row := func(s contract.Status) ui.Row { return ui.Row{Status: s} }
	for _, tc := range []struct {
		name string
		rows []ui.Row
		want string
	}{
		{"no rows", nil, "nothing reported"},
		{"one passing row", []ui.Row{row(contract.StatusPass)}, "1 passed"},
		{"mixed", []ui.Row{row(contract.StatusPass), row(contract.StatusFail), row(contract.StatusPass)}, "1 failed, 2 passed"},
		{
			"every state",
			[]ui.Row{
				row(contract.StatusDropped), row(contract.StatusContext), row(contract.StatusNew), row(contract.StatusPass),
				row(contract.StatusUnmeasured), row(contract.StatusDeclined), row(contract.StatusRefer), row(contract.StatusFail),
			},
			"1 failed, 1 referred, 1 declined, 1 unmeasured, 1 passed, 1 new, 1 not gated, 1 dropped",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := counts(tc.rows); got != tc.want {
				t.Errorf("counts = %q, want %q", got, tc.want)
			}
		})
	}
}

// sortedKeys is what keeps an undeclared command's section in the same place
// across runs, rather than following Go's randomised map order.
func TestSortedKeysOrdersAlphabetically(t *testing.T) {
	names := []string{"zeta", "alpha", "mid", "kappa", "omega", "beta", "gamma", "delta", "iota", "eta"}
	m := map[string][]section{}
	for _, name := range names {
		m[name] = nil
	}
	want := []string{"alpha", "beta", "delta", "eta", "gamma", "iota", "kappa", "mid", "omega", "zeta"}
	if got := sortedKeys(m); !reflect.DeepEqual(got, want) {
		t.Errorf("sortedKeys(...) = %v, want %v", got, want)
	}
}

// A document naming a command the comment does not declare renders under its
// own name after the declared concerns, and those sections appear in the same
// alphabetical order whichever directories they arrived in.
func TestUndeclaredCommandsRenderAfterTheConcernsInAlphabeticalOrder(t *testing.T) {
	pass := ui.Row{Status: contract.StatusPass, Label: "check", Value: "passed"}
	doc := func(command string) ui.Document {
		return ui.Document{Command: command, Rows: []ui.Row{pass}}
	}
	comment := buildComment(t,
		ReportDir{Dir: "one", Documents: []ui.Document{doc("zeta"), doc("mid"), doc("test")}},
		ReportDir{Dir: "two", Documents: []ui.Document{doc("alpha"), doc("omega")}},
		ReportDir{Dir: "three", Documents: []ui.Document{doc("kappa"), doc("gamma"), doc("beta")}},
	)
	var titles []string
	for _, s := range comment.Sections {
		titles = append(titles, s.Title)
	}
	want := []string{"test", "alpha", "beta", "gamma", "kappa", "mid", "omega", "zeta"}
	if !reflect.DeepEqual(titles, want) {
		t.Errorf("sections are %v, want %v", titles, want)
	}
}

// The footer's base is the commit's first twelve characters, and a shorter
// one whole.
func TestShortSHAKeepsTwelveCharactersAtMost(t *testing.T) {
	for _, tc := range []struct{ sha, want string }{
		{"", ""},
		{"4c2eaea", "4c2eaea"},
		{"4c2eaea1f2b3", "4c2eaea1f2b3"},
		{"4c2eaea1f2b3c", "4c2eaea1f2b3"},
		{"4c2eaea1f2b3c4d5e6f708192a3b4c5d6e7f8091", "4c2eaea1f2b3"},
	} {
		if got := shortSHA(tc.sha); got != tc.want {
			t.Errorf("shortSHA(%q) = %q, want %q", tc.sha, got, tc.want)
		}
	}
}

// StatusDeclined is non-voting, like StatusContext — it must never turn a
// comment's badge into a referral or a failure on its own.
func TestADeclinedSectionDoesNotVoteOnTheVerdict(t *testing.T) {
	dir := reportDirWith("mutation",
		ui.Row{Status: contract.StatusDeclined, Label: "mutation", Value: "declined for this run"},
	)
	comment := buildComment(t, dir)
	if verdictOf(comment.Sections) != contract.VerdictPass {
		t.Fatalf("verdictOf = %q, want pass", verdictOf(comment.Sections))
	}
}

// A block's log name is part of what its section quotes.
func TestALogNameCountsTowardsWhatASectionQuotes(t *testing.T) {
	sections := []ui.CommentSection{
		{Details: []ui.CommentDetail{{Title: "a", Lines: []string{"0123456789"}}}},
		{Details: []ui.CommentDetail{{Title: "b", Log: strings.Repeat("l", 100)}}},
	}
	if !dropQuote(sections) || len(sections[0].Details) != 1 || len(sections[1].Details) != 0 {
		t.Errorf("sections quote %d and %d blocks, want the longer second one dropped",
			len(sections[0].Details), len(sections[1].Details))
	}
}

func TestACellOfExactlyTheBoundIsLeftWhole(t *testing.T) {
	text := strings.Repeat("x", cellBytes)
	if got := fitCell(text, func(s string) string { return s }); got != text {
		t.Errorf("a cell of %d bytes was cut to %d", cellBytes, len(got))
	}
}

// Claims are quoted up to quotedBytes, each counting its line and the newline
// that ends it.
func TestClaimsAreQuotedUpToExactlyTheByteBudget(t *testing.T) {
	const each = 300
	claim := func(size int) contract.Finding {
		// The line is "a.go " and the message, then the newline.
		return contract.Finding{Path: "a.go", Message: strings.Repeat("x", size-len("a.go \n"))}
	}
	for _, total := range []int{quotedBytes, quotedBytes + 1} {
		var found []contract.Finding
		for range total / each {
			found = append(found, claim(each))
		}
		found = append(found, claim(total%each))
		lines := detailFor(t.TempDir(), ui.Row{Status: contract.StatusFail}, found, noLog, tailLines)
		dropped := strings.HasPrefix(lines[len(lines)-1], "1 more finding(s)")
		if want := total > quotedBytes; dropped != want {
			t.Errorf("claims of %d bytes: one left out = %t, want %t", total, dropped, want)
		}
	}
}

func TestAClaimWithNoLineIsShownAsTheFileAlone(t *testing.T) {
	// A dependency advisory whose manifest line cannot be found carries line
	// zero deliberately: the lookup refuses to guess rather than point at code
	// the author cannot act on. Rendering `go.mod:0` would put that invented
	// reference straight back.
	unlocated := contract.Finding{
		Path: "go.mod", Line: 0, Rule: "GO-2020-0036", Message: "an advisory",
	}
	if got := claimLine(unlocated); strings.Contains(got, ":0") {
		t.Errorf("claimLine = %q, want the file with no line", got)
	} else if !strings.HasPrefix(got, "go.mod GO-2020-0036") {
		t.Errorf("claimLine = %q, want the file, the rule and the message", got)
	}

	located := unlocated
	located.Line = 7
	if got := claimLine(located); !strings.HasPrefix(got, "go.mod:7 ") {
		t.Errorf("claimLine = %q, want the line kept when there is one", got)
	}
}

func TestAFailingRowSClaimsAreBoundedInTheComment(t *testing.T) {
	// Every scanner emits findings, so one row over a repository with standing
	// debt lists hundreds. A comment over the platform's byte limit is refused
	// outright, and a section that vanishes reads as a concern that passed.
	var found []contract.Finding
	for i := range 200 {
		found = append(found, contract.Finding{
			Gate: "gosec", Path: "a.go", Line: i + 1, Rule: "G401",
			Message: strings.Repeat("long ", 400),
			Site:    fmt.Sprintf("site-%d", i),
		})
	}
	lines := detailFor(t.TempDir(), ui.Row{Status: contract.StatusFail, Label: "gosec(cli)"}, found, noLog, tailLines)
	if len(lines) > tailLines+2 {
		t.Errorf("the row rendered %d lines, want it bounded near %d", len(lines), tailLines)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "more finding(s) in this row") {
		t.Error("claims were dropped without saying so")
	}
	for _, line := range lines {
		if len([]rune(line)) > claimRunes+200 {
			t.Errorf("a claim ran to %d runes, want each bounded near %d", len([]rune(line)), claimRunes)
		}
	}
}

func TestAFailingRowSaysNothingAboutClaimsItDidNotDrop(t *testing.T) {
	// The overflow line is what tells a reader the quote stops short. A row
	// whose claims all fit must not carry it, or every comment says findings
	// were withheld when none were.
	found := []contract.Finding{
		{Gate: "gosec", Path: "a.go", Line: 1, Rule: "G401", Message: "a claim", Site: "one"},
	}
	lines := detailFor(t.TempDir(), ui.Row{Status: contract.StatusFail, Label: "gosec(cli)"}, found, noLog, tailLines)
	for _, line := range lines {
		if strings.Contains(line, "more finding(s) in this row") {
			t.Errorf("lines = %q, want no overflow line when nothing overflowed", lines)
		}
	}
	// And exactly at the cap it still says nothing.
	var atCap []contract.Finding
	for i := range tailLines {
		atCap = append(atCap, contract.Finding{
			Gate: "gosec", Path: "a.go", Line: i + 1, Rule: "G401",
			Message: "a claim", Site: fmt.Sprintf("site-%d", i),
		})
	}
	lines = detailFor(t.TempDir(), ui.Row{Status: contract.StatusFail, Label: "gosec(cli)"}, atCap, noLog, tailLines)
	if len(lines) != tailLines {
		t.Errorf("rendered %d lines for exactly the cap, want %d with no overflow line", len(lines), tailLines)
	}
}

func TestClipClaimAtExactlyTheCap(t *testing.T) {
	// A message at the cap is kept whole; one rune over is clipped. The
	// boundary is what the cap means.
	at := clipClaim(strings.Repeat("x", claimRunes))
	if len([]rune(at)) != claimRunes || strings.HasSuffix(at, "…") {
		t.Errorf("a message at the cap was clipped: %d runes", len([]rune(at)))
	}
	if over := clipClaim(strings.Repeat("x", claimRunes+1)); !strings.HasSuffix(over, "…") {
		t.Error("a message one rune over the cap was not clipped")
	}
}

// A directory that contributed nothing is named in a section of its own after
// every concern, in the order the directories were named, with the reason it
// was gathered with.
func TestADirectoryThatContributedNothingIsNamedAfterEveryConcern(t *testing.T) {
	comment := buildComment(t,
		ReportDir{Dir: "gone", Missing: "no such directory, so nothing from it is in this comment"},
		reportDirWith("test", ui.Row{Status: contract.StatusPass, Label: "test(cli)", Value: "passed"}),
		ReportDir{Dir: "empty", Missing: "holds no report document"},
	)
	if len(comment.Sections) != 2 {
		t.Fatalf("%d sections, want the concern and the missing reports", len(comment.Sections))
	}
	last := comment.Sections[1]
	want := ui.CommentSection{
		Status:  contract.StatusUnmeasured,
		Title:   "missing reports",
		Summary: "2 input(s) produced nothing to read",
		Items: []string{
			"`gone` — no such directory, so nothing from it is in this comment",
			"`empty` — holds no report document",
		},
	}
	if !reflect.DeepEqual(last, want) {
		t.Errorf("missing reports section = %#v, want %#v", last, want)
	}
	if comment.Verdict != contract.VerdictPass {
		t.Errorf("verdict is %q; a missing input is unmeasured and votes on nothing", comment.Verdict)
	}
	if !strings.Contains(comment.Headline, "no verdict came from missing reports") {
		t.Errorf("the headline reads as a clean run: %q", comment.Headline)
	}
}

// A failing row carrying no detail of its own quotes its log, read through
// the ReadLog it was given against the directory its document came from.
func TestAFailingRowReadsItsLogThroughTheGivenReader(t *testing.T) {
	type call struct{ dir, rel string }
	var calls []call
	readLog := func(dir, rel string) []string {
		calls = append(calls, call{dir, rel})
		return []string{"G306: Expect WriteFile permissions to be 0600 or less"}
	}
	out, err := BuildComment(context.Background(), BuildIn{
		Gathered: []ReportDir{reportDirWith("scan", ui.Row{
			Status: contract.StatusFail, Label: "gosec(cli)", Value: "failed",
			Log: ".lydite-reports/scan/gosec-cli.log",
		})},
		ReadLog:   readLog,
		TailLines: tailLines,
	})
	if err != nil {
		t.Fatalf("BuildComment: %v", err)
	}
	if want := []call{{"reports-scan", ".lydite-reports/scan/gosec-cli.log"}}; !reflect.DeepEqual(calls, want) {
		t.Errorf("ReadLog calls = %v, want %v", calls, want)
	}
	if body := out.Comment.Render(); !strings.Contains(body, "G306") {
		t.Fatalf("the log's tail did not reach the comment:\n%s", body)
	}
}

// The footer carries lydite's version and the base as a short commit, and the
// comment is the standing one a later run edits in place.
func TestTheFooterCarriesTheVersionAndAShortBase(t *testing.T) {
	out, err := BuildComment(context.Background(), BuildIn{
		Gathered: []ReportDir{reportDirWith("test", ui.Row{Status: contract.StatusPass, Label: "test(cli)", Value: "passed"})},
		Base:     "4c2eaea1f2b3c4d5e6f708192a3b4c5d6e7f8091",
		Version:  "v1.2.3",
		ReadLog:  noLog, TailLines: tailLines,
	})
	if err != nil {
		t.Fatalf("BuildComment: %v", err)
	}
	c := out.Comment
	if !c.Standing || c.Version != "v1.2.3" || c.Base != "4c2eaea1f2b3" {
		t.Errorf("comment = standing %t, version %q, base %q; want standing, v1.2.3, 4c2eaea1f2b3",
			c.Standing, c.Version, c.Base)
	}
}

// An expected concern that arrived in no directory is a section in its
// declared place, and a blank expectation names nothing.
func TestAnExpectedConcernFromNoDirectoryIsItsOwnSection(t *testing.T) {
	out, err := BuildComment(context.Background(), BuildIn{
		Gathered: []ReportDir{reportDirWith("test", ui.Row{Status: contract.StatusPass, Label: "test(cli)", Value: "passed"})},
		Expect:   []string{"test", "review", " ", "coverage"},
		ReadLog:  noLog, TailLines: tailLines,
	})
	if err != nil {
		t.Fatalf("BuildComment: %v", err)
	}
	var titles []string
	for _, s := range out.Comment.Sections {
		titles = append(titles, s.Title)
	}
	if want := []string{"referral", "test", "coverage"}; !reflect.DeepEqual(titles, want) {
		t.Fatalf("sections are %v, want %v", titles, want)
	}
	if got := out.Comment.Sections[0]; got.Status != contract.StatusUnmeasured ||
		!reflect.DeepEqual(got.Items, []string{"the run expected a `review` report and none of its inputs holds one"}) {
		t.Errorf("the absent concern's section is %#v", got)
	}
}

// A comment holding no section measured nothing, so it is neither a pass nor
// a clean headline.
func TestACommentWithNoSectionIsIncomplete(t *testing.T) {
	for name, in := range map[string]BuildIn{
		"expectation only": {Expect: []string{"report"}},
		"report URL only":  {ReportURL: "https://example.com/report"},
	} {
		t.Run(name, func(t *testing.T) {
			in.ReadLog, in.TailLines = noLog, tailLines
			out, err := BuildComment(context.Background(), in)
			if err != nil {
				t.Fatalf("BuildComment: %v", err)
			}
			if out.Comment.Verdict != contract.VerdictIncomplete {
				t.Errorf("verdict is %q, want %q", out.Comment.Verdict, contract.VerdictIncomplete)
			}
			if want := "no check reported a result to this comment"; out.Comment.Headline != want {
				t.Errorf("headline is %q, want %q", out.Comment.Headline, want)
			}
		})
	}
}

func incompleteMutation(rows ...ui.Row) ReportDir {
	return ReportDir{Dir: "reports-mutation", Documents: []ui.Document{
		{Command: "mutation", Verdict: contract.VerdictIncomplete, Rows: rows},
	}}
}

// A document that reports it did not finish is an incomplete comment even
// when its rows passed, and a failure or referral elsewhere still outranks it.
func TestADocumentThatDidNotFinishMakesTheCommentIncomplete(t *testing.T) {
	stopped := incompleteMutation(
		ui.Row{Status: contract.StatusPass, Label: "mutation(a)", Value: "killed"},
		ui.Row{Status: contract.StatusUnmeasured, Label: "mutation(b)", Value: "deadline"},
	)
	comment := buildComment(t, stopped)
	if comment.Verdict != contract.VerdictIncomplete {
		t.Errorf("verdict is %q, want incomplete", comment.Verdict)
	}
	if !comment.Sections[0].Incomplete {
		t.Errorf("section is not marked incomplete: %#v", comment.Sections[0])
	}
	if want := "mutation did not finish"; comment.Headline != want {
		t.Errorf("headline is %q, want %q", comment.Headline, want)
	}
	body := comment.Render()
	if !strings.Contains(body, "### ⚪ Incomplete") || strings.Contains(body, "Success") {
		t.Errorf("badge is not Incomplete:\n%s", body)
	}
	for _, want := range []string{"<summary>⚪ <b>mutation</b>", "| ✅ | mutation(a) |"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}

	pass := ui.Row{Status: contract.StatusPass, Label: "x", Value: "ok"}
	for status, want := range map[contract.Status]contract.Verdict{
		contract.StatusFail:  contract.VerdictFail,
		contract.StatusRefer: contract.VerdictRefer,
	} {
		other := reportDirWith("test", ui.Row{Status: status, Label: "y", Value: "v"}, pass)
		if got := buildComment(t, stopped, other).Verdict; got != want {
			t.Errorf("with a %s section the verdict is %q, want %q", status, got, want)
		}
	}
	failing := incompleteMutation(ui.Row{Status: contract.StatusFail, Label: "m", Value: "survived"})
	if got := buildComment(t, failing); got.Verdict != contract.VerdictFail || got.Sections[0].Incomplete {
		t.Errorf("a failing incomplete document is %q, incomplete %t", got.Verdict, got.Sections[0].Incomplete)
	}
}

// An incomplete document whose rows are all unmeasured (no mutant voted before
// the deadline) still makes the comment incomplete beside a passing section.
func TestAnAllUnmeasuredIncompleteDocumentMakesTheCommentIncomplete(t *testing.T) {
	stopped := incompleteMutation(ui.Row{Status: contract.StatusUnmeasured, Label: "mutation(a)", Value: "deadline"})
	passing := reportDirWith("test", ui.Row{Status: contract.StatusPass, Label: "x", Value: "ok"})
	comment := buildComment(t, stopped, passing)
	if comment.Verdict != contract.VerdictIncomplete {
		t.Errorf("verdict is %q, want incomplete", comment.Verdict)
	}
	for _, s := range comment.Sections {
		if s.Title == "mutation" && !s.Incomplete {
			t.Errorf("mutation section is not marked incomplete: %#v", s)
		}
	}
	if want := "mutation did not finish"; comment.Headline != want {
		t.Errorf("headline is %q, want %q", comment.Headline, want)
	}
	if body := comment.Render(); strings.Contains(body, "Success") {
		t.Errorf("badge is Success:\n%s", body)
	}
}

// An unfinished section and an expected concern with no report are both named.
func TestAnUnfinishedSectionAndAMissingExpectedConcernAreBothNamed(t *testing.T) {
	stopped := incompleteMutation(ui.Row{Status: contract.StatusPass, Label: "mutation(a)", Value: "killed"})
	out, err := BuildComment(context.Background(), BuildIn{
		Gathered: []ReportDir{stopped}, Expect: []string{"test"}, ReadLog: noLog, TailLines: tailLines,
	})
	if err != nil {
		t.Fatalf("BuildComment: %v", err)
	}
	if want := "mutation did not finish, and no verdict came from test"; out.Comment.Headline != want {
		t.Errorf("headline is %q, want %q", out.Comment.Headline, want)
	}
}

// A failed or referred section leads the headline and the gaps follow it, so a
// run that also stopped early or lost a report does not read as only a failure.
func TestAFailedOrReferredHeadlineStillNamesTheGaps(t *testing.T) {
	stopped := incompleteMutation(ui.Row{Status: contract.StatusPass, Label: "mutation(a)", Value: "killed"})
	row := func(status contract.Status) ui.Row { return ui.Row{Status: status, Label: "x", Value: "v"} }
	for name, tc := range map[string]struct {
		dirs    []ReportDir
		expect  []string
		verdict contract.Verdict
		want    string
	}{
		"failed with both gaps": {
			dirs:    []ReportDir{reportDirWith("scan", row(contract.StatusFail)), stopped},
			expect:  []string{"test"},
			verdict: contract.VerdictFail,
			want:    "scan did not pass, mutation did not finish, and no verdict came from test",
		},
		"failed with a missing concern": {
			dirs:    []ReportDir{reportDirWith("scan", row(contract.StatusFail))},
			expect:  []string{"test"},
			verdict: contract.VerdictFail,
			want:    "scan did not pass, and no verdict came from test",
		},
		"referred with both gaps": {
			dirs:    []ReportDir{reportDirWith("test", row(contract.StatusRefer)), stopped},
			expect:  []string{"coverage"},
			verdict: contract.VerdictRefer,
			want:    "test needs a human — comment `/lydite clear` to resolve, mutation did not finish, and no verdict came from coverage",
		},
		"referred with a missing concern": {
			dirs:    []ReportDir{reportDirWith("test", row(contract.StatusRefer))},
			expect:  []string{"coverage"},
			verdict: contract.VerdictRefer,
			want:    "test needs a human — comment `/lydite clear` to resolve, and no verdict came from coverage",
		},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := BuildComment(context.Background(), BuildIn{
				Gathered: tc.dirs, Expect: tc.expect, ReadLog: noLog, TailLines: tailLines,
			})
			if err != nil {
				t.Fatalf("BuildComment: %v", err)
			}
			if out.Comment.Verdict != tc.verdict {
				t.Errorf("verdict is %q, want %q", out.Comment.Verdict, tc.verdict)
			}
			if out.Comment.Headline != tc.want {
				t.Errorf("headline is %q, want %q", out.Comment.Headline, tc.want)
			}
		})
	}
}

// A comment whose sections are all unmeasured decided nothing and is
// incomplete; declined is a decision, and a mix keeps its pass.
func TestACommentOfOnlyUnmeasuredSectionsIsIncomplete(t *testing.T) {
	out, err := BuildComment(context.Background(), BuildIn{
		Expect: []string{"test"}, ReadLog: noLog, TailLines: tailLines,
	})
	if err != nil {
		t.Fatalf("BuildComment: %v", err)
	}
	if out.Comment.Verdict != contract.VerdictIncomplete {
		t.Errorf("verdict is %q, want incomplete", out.Comment.Verdict)
	}
	if want := "no verdict came from test"; out.Comment.Headline != want {
		t.Errorf("headline is %q, want %q", out.Comment.Headline, want)
	}
	if body := out.Comment.Render(); !strings.Contains(body, "### ⚪ Incomplete") {
		t.Errorf("badge is not Incomplete:\n%s", body)
	}

	declined := buildComment(t, reportDirWith("mutation", ui.Row{Status: contract.StatusDeclined, Label: "m", Value: "declined"}))
	if declined.Verdict != contract.VerdictPass || !strings.Contains(declined.Render(), "### ✅ Success") {
		t.Errorf("an all-declined comment is %q, want pass", declined.Verdict)
	}
}

// A document's command and rows can hold text the change's author chose, and
// the command reaches the headline as well as its own section.
func TestADocumentsOwnTextIsNeverLiveInTheComment(t *testing.T) {
	body := buildComment(t, reportDirWith("@octocat", ui.Row{
		Status: contract.StatusFail, Label: "[x](http://e)", Value: "<img src=x>.go introduces nosec",
	})).Render()
	for _, live := range []string{"@o", "[x", "://", "<img"} {
		if strings.Contains(body, live) {
			t.Errorf("%q is live in:\n%s", live, body)
		}
	}
}

// A document's command is bounded by nothing, and it reaches the section title
// and the headline both.
func TestALongCommandFitsTheComment(t *testing.T) {
	doc := ui.Document{Command: strings.Repeat("$", 6000), Rows: failingRows(1)}
	body := buildComment(t, ReportDir{Dir: "reports", Documents: []ui.Document{doc}}).Render()
	if len(body) > commentBytes {
		t.Errorf("the comment is %d bytes, over %d", len(body), commentBytes)
	}
}

// A directory's missing reason can quote the document that would not decode.
func TestALongMissingReasonFitsTheComment(t *testing.T) {
	body := buildComment(t, ReportDir{Dir: "reports", Missing: strings.Repeat("$", 20000)}).Render()
	if len(body) > commentBytes {
		t.Errorf("the comment is %d bytes, over %d", len(body), commentBytes)
	}
}

func TestARowWithFindingsStillShowsWhatItDidNotMeasure(t *testing.T) {
	const value = "failed, and not all of it was measured: app/lib has no lockfile"
	gathered := reportDirWith("scan", ui.Row{Status: contract.StatusFail, Label: "osv(app)", Value: value})
	gathered.Documents[0].Findings = []contract.Finding{
		{Gate: "osv", Row: "osv(app)", Component: "app", Path: "app/gradle.lockfile", Line: 0, Rule: "GHSA-1", Message: "a claim", Site: "one", Anchor: contract.AnchorNowhere},
	}
	rendered := buildComment(t, gathered).Render()
	for _, want := range []string{"GHSA-1", "not all of it was measured: app/lib has no lockfile"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("the comment lacks %q:\n%s", want, rendered)
		}
	}
}
