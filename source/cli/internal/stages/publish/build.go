package publishstages

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/ui"
)

// ReadLog reads the last lines of a row's log, resolved against the report
// directory the row's document was read from. A log that cannot be read
// answers nil.
type ReadLog func(dir, rel string) []string

// concerns is the order sections appear in, and what each command is called
// where a reader sees it.
//
// Declared rather than derived from what the run happens to have produced, so
// two pull requests never present the same four concerns in a different order.
// A document naming a command that is not here still renders — under its own
// name, after these — because dropping it would hide a result.
var concerns = []struct {
	command string
	title   string
}{
	{"review", "referral"},
	{"scan", "scan"},
	{"test", "test"},
	{"mutation", "mutation"},
}

// ReportName is the reserved --expect name for the full report. It is not a
// concern: it asks for the report line, never for a section.
const ReportName = "report"

// BuildIn is every directory GatherReports read, and what the comment is
// rendered with.
type BuildIn struct {
	Gathered []ReportDir
	// Expect names the commands the run was supposed to produce a report
	// for.
	Expect []string
	// ReportURL is where the run's full report is published, when it was.
	ReportURL string
	// Base is the commit the change was measured against, for the footer.
	Base string
	// Version is lydite's own version, for the footer.
	Version string
	// ReadLog reads a failing row's log when the row carries no detail of
	// its own.
	ReadLog ReadLog
	// TailLines bounds how many unanchored claims one row quotes. The CLI
	// fills it from the same number its own ReadLog cuts a log at, so the
	// two bounds agree without either one deriving from the other.
	TailLines int
}

// BuildOut is the comment.
type BuildOut struct {
	Comment ui.Comment
}

// BuildComment folds every gathered directory into one comment.
//
// A directory that contributed nothing is rendered in a missing-reports
// section naming it and why, after every concern — never omitted.
//
// Naming a directory is not enough to catch a concern that never ran on its
// own. A job that dies before it uploads leaves no artifact, so the directory
// it would have been downloaded into never exists and the caller's glob never
// names it — the concern reaches this stage as nothing at all rather than as
// something that could not be read. Expect is what closes that: a command
// named there and found in no directory renders as unmeasured in its declared
// place, exactly as an unreadable directory does. A command not named there is
// considered only if a document for it arrives, which is what lets a run that
// legitimately skips a concern say nothing about it.
func BuildComment(_ context.Context, in BuildIn) (BuildOut, error) {
	found := map[string][]section{}
	var missing []string
	for _, g := range in.Gathered {
		if len(g.Documents) == 0 {
			// A read error can quote the document it could not decode.
			item := fmt.Sprintf("`%s` — %s", g.Dir, g.Missing)
			missing = append(missing, fitCell(item, gitdiff.CommentInline))
			continue
		}
		for _, doc := range g.Documents {
			found[doc.Command] = append(found[doc.Command], section{dir: g.Dir, doc: doc})
		}
	}

	// "report" is the name publish handles itself, so it never reaches the
	// concern mechanism and cannot become a section, a verdict or a headline.
	expected := map[string]bool{}
	expectReport := false
	for _, command := range in.Expect {
		switch command = strings.TrimSpace(command); command {
		case "":
		case ReportName:
			expectReport = true
		default:
			expected[command] = true
		}
	}

	comment := ui.Comment{
		Standing:      true,
		Version:       in.Version,
		Base:          shortSHA(in.Base),
		ReportURL:     in.ReportURL,
		ReportMissing: expectReport,
	}
	for _, concern := range concerns {
		for _, s := range found[concern.command] {
			comment.Sections = append(comment.Sections, s.render(concern.title, in.ReadLog, in.TailLines))
		}
		if len(found[concern.command]) == 0 && expected[concern.command] {
			comment.Sections = append(comment.Sections, absentConcern(concern.command, concern.title))
		}
		delete(found, concern.command)
		delete(expected, concern.command)
	}
	for _, command := range sortedKeys(found) {
		for _, s := range found[command] {
			comment.Sections = append(comment.Sections, s.render(command, in.ReadLog, in.TailLines))
		}
		delete(expected, command)
	}
	// A command expected under a name this binary does not declare renders
	// after the declared concerns, under its own name — the rule a document
	// naming an undeclared command already follows.
	for _, command := range sortedNames(expected) {
		comment.Sections = append(comment.Sections, absentConcern(command, command))
	}
	if len(missing) > 0 {
		comment.Sections = append(comment.Sections, ui.CommentSection{
			Status:  contract.StatusUnmeasured,
			Title:   "missing reports",
			Summary: fmt.Sprintf("%d input(s) produced nothing to read", len(missing)),
			Items:   missing,
		})
	}
	comment.Verdict = verdictOf(comment.Sections)
	comment.Headline = headline(comment.Sections, comment.Verdict)
	return BuildOut{Comment: fitComment(comment)}, nil
}

// absentConcern is the section a concern gets when the run expected it and no
// directory the comment was rendered from holds its document.
//
// Unmeasured, and titled as the concern itself rather than folded into the
// missing-reports section, because what a reader has to be told is which
// concern reached no verdict — the directory it would have been in is the
// caller's bookkeeping and may never have existed to be named.
func absentConcern(command, title string) ui.CommentSection {
	return ui.CommentSection{
		Status:  contract.StatusUnmeasured,
		Title:   title,
		Summary: "nothing reported",
		Items: []string{fmt.Sprintf(
			"the run expected a `%s` report and none of its inputs holds one", command)},
	}
}

// section is one document, and where it was read from — which is what a row's
// log has to be resolved against.
type section struct {
	dir string
	doc ui.Document
}

// render turns one document into one collapsible section.
//
// The mapping is deliberately generic: a row's label is what was checked and
// its value is what that answered, whichever command produced it. So a
// referral's rows, a scan's and a suite's all render through one path, and a
// command lydite grows later needs nothing here. It is also why `review` has
// no comment-rendering code of its own.
func (s section) render(title string, readLog ReadLog, tailLines int) ui.CommentSection {
	out := ui.CommentSection{Status: worst(s.doc.Rows), Title: fitCell(title, gitdiff.CommentText), Summary: counts(s.doc.Rows)}
	// A document that says it did not finish (a mutation run stopped by its
	// deadline) is not a pass however many of its rows passed. A failure or a
	// referral keeps its own status, which outranks incomplete; a section whose
	// rows are all unmeasured is incomplete too, since nothing in it decided.
	if s.doc.Verdict == contract.VerdictIncomplete &&
		out.Status != contract.StatusFail && out.Status != contract.StatusRefer {
		out.Incomplete = true
	}
	byRow := map[string][]contract.Finding{}
	for _, f := range s.doc.Findings {
		byRow[f.Row] = append(byRow[f.Row], f)
	}
	for _, row := range s.doc.Rows {
		out.Rows = append(out.Rows, ui.CommentRow{
			Status: row.Status,
			Check:  fitCell(row.Label, gitdiff.CommentInline),
			Result: fitCell(row.Value, gitdiff.CommentInline),
		})
	}
	// Only a row the reader has to act on. A clean run has a log per check
	// and pasting all of them would bury the verdict under the thing that
	// went right; the row still names its log, and the artifact still holds
	// it.
	//
	// A referral is one of those rows, and the one whose detail is least
	// replaceable: its value says what the verdict is and its detail says
	// what about this change produced it — which paths no exemption covers,
	// or which disqualifier fired, and what the reader can do about it. A
	// section carrying `referral … no exemptions declared` and nothing else
	// reads as a misconfiguration rather than as the answer it is. The
	// terminal says this too; the comment is where the person whose change
	// it is actually reads it.
	for _, row := range s.doc.Rows {
		if !wantsAttention(row.Status) {
			continue
		}
		if len(out.Details) == detailCap {
			break
		}
		out.Details = append(out.Details, ui.CommentDetail{
			Title: fitCell(row.Label, gitdiff.CommentInline),
			Lines: detailFor(s.dir, row, byRow[row.Label], readLog, tailLines),
			Log:   fitCell(row.Log, gitdiff.CommentText),
		})
	}
	return out
}

// wantsAttention says whether a row is one the reader has to act on.
func wantsAttention(status contract.Status) bool {
	return status == contract.StatusFail || status == contract.StatusRefer
}

// commentBytes is the size over which GitHub refuses a comment.
const commentBytes = 65536

// fitComment leaves results out of a comment until it renders within
// commentBytes, and counts them in the section they belong to.
//
// Quoted output goes first, because the row it is about stays in the table, and
// table rows go only once no output is left. A section, its status and its
// summary counts always stay: a section that vanishes reads as a concern that
// passed. So a comment whose sections alone are over the limit stays over it.
func fitComment(comment ui.Comment) ui.Comment {
	sections := comment.Sections
	without := func(rows int) ui.Comment {
		comment.Sections = leaveOut(sections, rows)
		return comment
	}
	fits := func(rows int) bool { return len(without(rows).Render()) <= commentBytes }
	for !fits(0) {
		if !dropQuote(sections) {
			total := 0
			for _, s := range sections {
				total += len(s.Rows)
			}
			// Searched rather than counted up, because each try renders the
			// whole comment and a run can hold thousands of rows.
			return without(sort.Search(total, fits))
		}
	}
	return without(0)
}

// dropQuote removes the last block of output from the section quoting the most
// bytes, the later of two that quote the same. It answers false when no section
// quotes anything.
func dropQuote(sections []ui.CommentSection) bool {
	var from *ui.CommentSection
	most := 0
	for i := range sections {
		size := 0
		for _, d := range sections[i].Details {
			size += len(d.Title) + len(strings.Join(d.Lines, "\n")) + len(d.Log)
		}
		if len(sections[i].Details) > 0 && size >= most {
			from, most = &sections[i], size
		}
	}
	if from == nil {
		return false
	}
	from.Details = from.Details[:len(from.Details)-1]
	return true
}

// leaveOut is sections without the given number of table rows, each section
// saying how many of its results are not in it whole.
//
// Rows go from the end of the comment, and one the reader has to act on goes
// only after every other. A result counts once: a row that wants attention is
// counted when its output is not quoted, so dropping it as well adds nothing.
func leaveOut(sections []ui.CommentSection, rows int) []ui.CommentSection {
	out := slices.Clone(sections)
	left := make([]int, len(out))
	for i, s := range out {
		for _, row := range s.Rows {
			if wantsAttention(row.Status) {
				left[i]++
			}
		}
		left[i] -= len(s.Details)
	}
	for _, attention := range []bool{false, true} {
		for i := range slices.Backward(out) {
			var kept []ui.CommentRow
			for _, row := range slices.Backward(out[i].Rows) {
				if rows == 0 || wantsAttention(row.Status) != attention {
					kept = append(kept, row)
					continue
				}
				rows--
				if !attention {
					left[i]++
				}
			}
			slices.Reverse(kept)
			out[i].Rows = kept
		}
	}
	for i, n := range left {
		if n > 0 {
			out[i].Items = append(slices.Clone(out[i].Items),
				fmt.Sprintf("%d further result(s) are in the run's artifact rather than here", n))
		}
	}
	return out
}

// detailFor is what a failing row says in the comment, once the claims that
// have a line of their own have been taken out of it.
//
// A finding that reaches the change is a thread on the line it is about, and
// repeating it here would be the same claim in two places — one of which a
// reader cannot resolve and neither of which says which is the real one. So
// the comment keeps the claims that reach the change nowhere, and counts the
// rest rather than listing them: a reader has to be told the section is not
// the whole story, or a failing row with every claim on a line reads as a row
// with nothing under it.
//
// The narrowing is unconditional. It does not ask whether threads are being
// posted, because a developer running `lydite publish` locally has to read
// exactly the comment a reviewer sees — the parity property ADR 0023 exists
// for, and one that a comment rendered differently depending on a hosting
// platform would lose.
//
// A row with no findings at all quotes its own detail, or its log. It is what
// every gate that emits none still has, and what the row's own author chose
// to put next to the verdict.
//
// The cost is that a row's asides — "3 did not compile" — leave the comment
// with the rest of the Detail, because a row renders one or the other. They
// are still on the terminal and in the log the row names.
func detailFor(dir string, row ui.Row, found []contract.Finding, readLog ReadLog, tailLines int) []string {
	if len(found) == 0 {
		return failureLines(dir, row, readLog)
	}
	var lines []string
	var located, over, size int
	for _, f := range found {
		if f.Anchor != contract.AnchorNowhere {
			located++
			continue
		}
		// Bounded in lines and in bytes, the way a quoted log is. Every scanner
		// emits findings, so one row over a repository with standing debt lists
		// hundreds. A claim is left out whole, so the count below is every
		// claim that is not shown.
		line := claimLine(f)
		if len(lines) == tailLines || size+len(line)+1 > quotedBytes {
			over++
			continue
		}
		size += len(line) + 1
		lines = append(lines, line)
	}
	if over > 0 {
		lines = append(lines, fmt.Sprintf("%d more finding(s) in this row. The run's log holds all of them.", over))
	}
	if located > 0 {
		lines = append(lines, fmt.Sprintf(
			"%d finding(s) reach a line of this change, and are threads on those lines rather than rows here.", located))
	}
	return lines
}

// claimLine is one unanchored claim, as the comment shows it.
//
// The rule is carried when the gate has one. It is what a reader acts on for
// a scanner's finding — which rule fired, not only that something did — and
// no other surface carries it: a scanner's claims reach the change nowhere,
// so they are always here rather than on a line.
//
// A claim with no line is shown as the file alone. A dependency advisory whose
// manifest line cannot be found carries line zero deliberately — the lookup
// refuses to guess rather than pointing at code the author cannot act on — and
// `go.mod:0` would put back exactly the invented reference that refusal
// avoids.
//
// Each part is bounded on its own, so a long path takes neither the line, the
// rule nor the message with it.
func claimLine(f contract.Finding) string {
	at := clipClaim(f.Path)
	if f.Line > 0 {
		at = fmt.Sprintf("%s:%d", at, f.Line)
	}
	if f.Rule == "" {
		return at + " " + clipClaim(f.Message)
	}
	return at + " " + clipClaim(f.Rule) + " " + clipClaim(f.Message)
}

// claimRunes bounds each part of one claim, and one line of quoted output.
//
// A tool's diagnostic is a scanned repository's own text and nothing bounds it
// at that end — semgrep's messages run to paragraphs. It is the rule
// threads.claimText follows for the same content on the other surface, and the
// reason is the same: a comment a platform refuses is no surface at all.
const claimRunes = 300

// clipClaim bounds one part of a claim, stated as a clamp so text at exactly the
// cap and one under it take the same path.
func clipClaim(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > claimRunes {
		return string(runes[:claimRunes]) + "…"
	}
	return s
}

// detailCap is how many rows get their output quoted in one section.
//
// A hosting platform refuses a comment over a size limit — GitHub's is 65536
// bytes — and a refused comment is no surface at all, which is the outcome
// this whole feature exists to prevent. quotedBytes each is generous for the
// handful of failures a change usually has and ruinous for a repository where
// twenty components fail at once, so the rows are capped and the remainder is
// counted. A row whose output is not quoted is still in the table, unless
// fitComment has to drop it, and its log is still in the artifact.
const detailCap = 5

// quotedBytes bounds one row's quoted output. A count of lines does not: a
// compiler's command line alone runs to kilobytes.
const quotedBytes = 4000

// boundQuote cuts a row's quoted output to quotedBytes. A long line keeps its
// start, and what still does not fit goes from the middle, because the cause can
// stand at either end.
func boundQuote(lines []string) []string {
	clipped := make([]string, len(lines))
	size := 0
	for i, line := range lines {
		if runes := []rune(line); len(runes) > claimRunes {
			line = string(runes[:claimRunes]) + "…"
		}
		clipped[i] = line
		size += len(line) + 1
	}
	if size <= quotedBytes {
		return clipped
	}
	head, tail, left := 0, len(clipped), quotedBytes
	for {
		fromTail, next := head > len(clipped)-tail, clipped[head]
		if fromTail {
			next = clipped[tail-1]
		}
		if left -= len(next) + 1; left < 0 {
			break
		}
		if fromTail {
			tail--
		} else {
			head++
		}
	}
	return slices.Concat(clipped[:head],
		[]string{"… the middle is left out to fit this comment; the run's artifact holds all of it."},
		clipped[tail:])
}

// cellBytes bounds one author-written string as it stands in the comment, after
// escaping. A bound on the raw text does not hold there: one character escapes
// to as many as twelve bytes.
const cellBytes = 1500

// fitCell is text cut until escape makes at most cellBytes of it. The raw text
// is what is cut, so no character reference is split, and the cut is from the
// middle, so a trailing count of what a list leaves out survives.
func fitCell(text string, escape func(string) string) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	keep := min(len(runes), cellBytes)
	for {
		cut := text
		if keep < len(runes) {
			cut = string(runes[:keep-keep/2]) + "…" + string(runes[len(runes)-keep/2:])
		}
		over := len(escape(cut)) - cellBytes
		if over <= 0 {
			return cut
		}
		keep -= max(1, over/12)
	}
}

// failureLines is what a failing row shows: the detail it already carries, or the
// tail of its log when it carries none, bounded either way.
//
// Detail first, because it is the reason the row's author chose to put next to
// the verdict — Biome's findings reach a reader no other way, and clippy,
// cargo-audit and cargo-deny render the same claim-plus-Finding.Detail prose so
// their row never has to quote the raw JSON their one run produces. The log
// is the fallback for every check that only streams its findings, where the row
// holds a status and the output holds the reason.
func failureLines(dir string, row ui.Row, readLog ReadLog) []string {
	if len(row.Detail) > 0 {
		return boundQuote(row.Detail)
	}
	if row.Log == "" {
		return nil
	}
	return boundQuote(readLog(dir, row.Log))
}

// worst is the section's status: the state the reader has to act on.
//
// A failure outranks a referral, which is the report's own precedence asked of
// one concern, so a section's mark and the run's verdict cannot disagree about
// which concern is the problem.
//
// Unmeasured is the section's status only when nothing in it was decided at
// all — no row passed, failed, referred or was declined. It is deliberately
// not promoted by a single unmeasured row among decided ones, because that
// state is ordinary and expected: `--affected` reports every component it did
// not select as unmeasured, and `review` reports a dirty working tree the
// same way. A rule that promoted on any of them would mark a normal run as
// ungated and put "reported nothing" in the headline of a run that measured
// everything it was asked to.
//
// What that rule must not cost is a concern that went ungated reading as one
// that passed. It does not: a partly measured section says so in the counts on
// its own summary line, which is visible without opening it, and a concern
// whose report never arrived has no decided row at all and so lands here as
// unmeasured.
//
// StatusDeclined is promoted the same way StatusPass is — out of
// StatusUnmeasured and no further — because a section made entirely of
// declined rows is a decision stated on purpose, not a gap. A real
// StatusFail or StatusRefer elsewhere in the same section still outranks it,
// exactly as either outranks StatusPass.
func worst(rows []ui.Row) contract.Status {
	status := contract.StatusUnmeasured
	for _, row := range rows {
		switch row.Status {
		case contract.StatusFail:
			return contract.StatusFail
		case contract.StatusRefer:
			status = contract.StatusRefer
		case contract.StatusPass:
			if status == contract.StatusUnmeasured {
				status = contract.StatusPass
			}
		case contract.StatusDeclined:
			if status == contract.StatusUnmeasured {
				status = contract.StatusDeclined
			}
		}
	}
	return status
}

// counts is the one line visible while a section is shut.
//
// Every state is named, including the ones that vote on nothing. Omitting those
// looks reasonable — a reader scanning shut sections is deciding which to open
// — and it hides the case the distinction exists for: a run that measured
// coverage without gating it renders every coverage row as context, so a
// summary that counted only the voting rows would describe that run and a
// fully gated one identically. Naming them costs three words and keeps the
// numbers adding up to the rows behind them.
func counts(rows []ui.Row) string {
	tally := map[contract.Status]int{}
	for _, row := range rows {
		tally[row.Status]++
	}
	var parts []string
	for _, s := range []struct {
		status contract.Status
		word   string
	}{
		{contract.StatusFail, "failed"},
		{contract.StatusRefer, "referred"},
		{contract.StatusDeclined, "declined"},
		{contract.StatusUnmeasured, "unmeasured"},
		{contract.StatusPass, "passed"},
		{contract.StatusNew, "new"},
		{contract.StatusContext, "not gated"},
		{contract.StatusDropped, "dropped"},
	} {
		if tally[s.status] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", tally[s.status], s.word))
		}
	}
	if len(parts) == 0 {
		return "nothing reported"
	}
	return strings.Join(parts, ", ")
}

// verdictOf is the comment's badge, from the sections rather than from any one
// document.
//
// It repeats the report verdict's precedence over a different collection
// because that is the same question asked of a whole run: a comment covering a
// failed suite and a passing scan says failed.
//
// Short of a failure or a referral, a comment is a pass only when something in
// it was decided and no section's document reported that it did not finish. A
// comment whose sections are all unmeasured, the empty list included, measured
// nothing to pass on, so it is incomplete. Declined counts as decided, a stated
// choice and not a gap.
func verdictOf(sections []ui.CommentSection) contract.Verdict {
	var decided, unfinished, referred bool
	for _, s := range sections {
		switch s.Status {
		case contract.StatusFail:
			return contract.VerdictFail
		case contract.StatusRefer:
			referred = true
		case contract.StatusPass, contract.StatusDeclined:
			decided = true
		}
		unfinished = unfinished || s.Incomplete
	}
	if referred {
		return contract.VerdictRefer
	}
	if decided && !unfinished {
		return contract.VerdictPass
	}
	return contract.VerdictIncomplete
}

// headline is the one sentence under the badge.
//
// It names the concern the reader has to act on rather than restating the
// badge, which is directly above it and already says the word. An unmeasured
// section is called out even when nothing failed: a run that gated less than
// it was asked to must not read as a clean one.
//
// A declined section is not collected here at all. "No verdict came from"
// names a concern whose verdict is missing, and a concern the repository chose
// not to run has nothing missing to report, so it falls through to "every
// check passed" alongside the sections that did pass.
func headline(sections []ui.CommentSection, verdict contract.Verdict) string {
	var failed, referred, unmeasured, unfinished []string
	for _, s := range sections {
		// A title is a command's name out of a document, which this run did not
		// necessarily write, and the headline is rendered as Markdown.
		title := gitdiff.CommentInline(s.Title)
		if s.Incomplete {
			unfinished = append(unfinished, title)
		}
		switch s.Status {
		case contract.StatusFail:
			failed = append(failed, title)
		case contract.StatusRefer:
			referred = append(referred, title)
		case contract.StatusUnmeasured:
			// An incomplete section is already named as unfinished.
			if !s.Incomplete {
				unmeasured = append(unmeasured, title)
			}
		}
	}
	var gaps []string
	if len(unfinished) > 0 {
		gaps = append(gaps, strings.Join(unfinished, " and ")+" did not finish")
	}
	if len(unmeasured) > 0 {
		gaps = append(gaps, "no verdict came from "+strings.Join(unmeasured, " or "))
	}
	switch {
	case len(sections) == 0:
		return "no check reported a result to this comment"
	case len(failed) > 0:
		return joinClauses(append([]string{strings.Join(failed, " and ") + " did not pass"}, gaps...))
	case len(referred) > 0:
		return joinClauses(append([]string{strings.Join(referred, " and ") + " needs a human — comment `/lydite clear` to resolve"}, gaps...))
	case len(gaps) > 0 && (len(unfinished) > 0 || verdict != contract.VerdictPass):
		return joinClauses(gaps)
	case len(unmeasured) > 0 && verdict == contract.VerdictPass:
		return "everything that ran passed, but no verdict came from " + strings.Join(unmeasured, " or ")
	default:
		return "every check passed"
	}
}

// joinClauses reads clauses as one sentence: the last is introduced by ", and "
// and any before it are comma-separated.
func joinClauses(clauses []string) string {
	n := len(clauses)
	if n < 2 {
		return strings.Join(clauses, "")
	}
	return strings.Join(clauses[:n-1], ", ") + ", and " + clauses[n-1]
}

func sortedNames(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedKeys(m map[string][]section) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// shortSHA is a commit as the footer names it: its first twelve characters, or
// the whole of one no longer than that.
//
// Stated as a clamp so a SHA of exactly twelve characters and one under take
// the same path, leaving no boundary a test could not observe.
func shortSHA(sha string) string {
	return sha[:min(len(sha), 12)]
}
