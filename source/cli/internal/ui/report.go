package ui

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/finding"
)

// Verdict is a whole run's answer, and the only thing that decides the exit
// code.
type Verdict string

const (
	// VerdictPass is exit 0.
	VerdictPass Verdict = "pass"
	// VerdictFail is exit 1: a gate the author clears by doing more work.
	VerdictFail Verdict = "fail"
	// VerdictRefer is exit 4: not "no", but "not yet, and not by you".
	// Distinct from VerdictFail because no edit to the branch satisfies it —
	// it is resolved by a human, outside the repository.
	VerdictRefer Verdict = "refer"
	// VerdictIncomplete is exit 3: nothing failed and nothing was referred,
	// and a measurement the run was asked for stopped before it finished. It
	// is a run-level fact rather than a row's, because the rows saying so are
	// unmeasured and an unmeasured row does not vote; without it a job that
	// ran out of time would exit exactly as green as one that measured
	// everything.
	VerdictIncomplete Verdict = "incomplete"
)

// Exit codes, one per verdict. ExitIncomplete is a public contract: a caller
// tells a run cut short from a run that failed by it, and a rerun resumes the
// former.
const (
	ExitPass       = 0
	ExitFail       = 1
	ExitRefer      = 4
	ExitIncomplete = 3
)

// ExitError asks main to exit with Code without printing anything further.
// A run that reached a verdict has already said so on its last line; letting
// the error surface as "lydite: ..." on top of that would report a referral
// as a malfunction.
type ExitError struct{ Code int }

func (e ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

// Report accumulates one run's rows and renders them, in either grammar.
type Report struct {
	command  string
	rows     []Row
	findings finding.Set
	crashed  []contract.Crash
	started  time.Time
	// incomplete is whether the command left a measurement it was asked for
	// unfinished; see MarkIncomplete.
	incomplete bool
	// ruleset names the rules the run was measured under; rulesetDecided is
	// whether SetRuleset has been called, nil included.
	ruleset        *contract.Identity
	rulesetDecided bool
}

// NewReport starts a report, and the clock — the verdict line carries the
// run's duration, so timing begins when the report does rather than being
// stitched on at the end.
func NewReport(command string) *Report {
	return &Report{command: command, started: time.Now()}
}

// Add appends a row.
func (r *Report) Add(row Row) { r.rows = append(r.rows, row) }

// Rows returns what has been added so far.
func (r *Report) Rows() []Row { return r.rows }

// AddFindings collects located claims a gate made.
//
// They sit beside the rows rather than on one, because a finding carries its
// own gate and component and so needs no row to be understood, and because a
// row is what the terminal renders while a finding is what a consumer anchors
// to. A gate that emits findings renders its row's Detail from them, so the
// prose and the data are one derivation rather than two free to disagree.
//
// Findings never vote. The rows hold the verdict, and a gate that already
// failed a row would otherwise be counted twice.
//
// A claim already in the report is not added again, on the fingerprint that
// identifies it (see internal/finding). One producer rarely repeats itself;
// the fold does, because a component measured by two shards hands over two
// documents making the same claim, and a folded document is what every other
// consumer reads. The drop is silent: a duplicate is not a gate result, and a
// row announcing one would be a row about lydite's plumbing among rows about
// the code. The document holding each claim once is the observable.
func (r *Report) AddFindings(f ...contract.Finding) { r.findings.Add(f...) }

// Findings returns every located claim added so far.
func (r *Report) Findings() []contract.Finding { return r.findings.Findings() }

// AddCrashed collects the gates that did not finish a trustworthy scan.
//
// Beside the findings and for the same reasons: a crash names its own gate and
// component and needs no row to be understood, and it is data a consumer reads
// rather than prose a reader does. It is what makes the findings readable — a
// crashed gate's missing claims are unmeasured rather than cleared — so it
// travels in the same document they do.
//
// Crashes never vote either. The gate's row already failed, or says why it did
// not.
func (r *Report) AddCrashed(c ...contract.Crash) { r.crashed = append(r.crashed, c...) }

// Crashed returns every crash added so far.
func (r *Report) Crashed() []contract.Crash { return r.crashed }

// MarkIncomplete says the run stopped before a measurement it was asked for
// finished. The command decides this, not a row: the rows about it are
// unmeasured, which is also what a component nobody asked to measure renders
// as, and only the command knows which of the two it is looking at.
func (r *Report) MarkIncomplete() { r.incomplete = true }

// SetRuleset records the identity of the ruleset the run was measured under.
// A nil identity is a decision too — the run has no single ruleset to name —
// and RulesetDecided reports it, so a later stamp does not overwrite it.
func (r *Report) SetRuleset(id *contract.Identity) {
	r.ruleset = id
	r.rulesetDecided = true
}

// Ruleset returns the identity recorded by SetRuleset, or nil when none was
// recorded or the decision was that there is none.
func (r *Report) Ruleset() *contract.Identity { return r.ruleset }

// RulesetDecided is whether SetRuleset has been called, with a nil identity
// included.
func (r *Report) RulesetDecided() bool { return r.rulesetDecided }

// Command names the run. It is what the document is keyed by on disk, so a
// caller saving one does not have to restate a name the report already holds
// and could disagree with.
func (r *Report) Command() string { return r.command }

// Verdict is the worst state any row reached. A failure outranks a referral
// because it is actionable by the author: telling someone to fetch a human
// for a change that does not yet build wastes the human.
//
// An incomplete run is below both. A failure it already found stands whatever
// is still unmeasured, and a referral is answered by a human whether or not a
// rerun finishes the measurement.
func (r *Report) Verdict() Verdict {
	verdict := VerdictPass
	for _, row := range r.rows {
		switch row.Status {
		case StatusFail:
			return VerdictFail
		case StatusRefer:
			verdict = VerdictRefer
		}
	}
	if verdict == VerdictPass && r.incomplete {
		return VerdictIncomplete
	}
	return verdict
}

// ExitCode maps the verdict onto a process exit code. StatusUnmeasured and
// StatusDropped reach this function and change nothing, which is the point:
// they are loud in the terminal and silent in CI, because a path-filtered
// coverage job is not a reason to fail someone's build. A run the command
// marked incomplete is the exception it states for itself.
func (r *Report) ExitCode() int {
	switch r.Verdict() {
	case VerdictFail:
		return ExitFail
	case VerdictRefer:
		return ExitRefer
	case VerdictIncomplete:
		return ExitIncomplete
	default:
		return ExitPass
	}
}

// Err returns the ExitError for a non-zero verdict, or nil.
func (r *Report) Err() error {
	if code := r.ExitCode(); code != 0 {
		return ExitError{Code: code}
	}
	return nil
}

var verdictWord = map[Verdict]string{
	VerdictPass:       "passed",
	VerdictFail:       "failed",
	VerdictRefer:      "referred",
	VerdictIncomplete: "incomplete",
}

// WriteText renders the human grammar: every row, a blank line, then the
// verdict and how long it took.
func (r *Report) WriteText(w io.Writer, color bool) error {
	pal := palette{enabled: color}
	for _, row := range r.rows {
		for _, line := range row.render(pal) {
			if _, err := fmt.Fprintln(w, line); err != nil {
				return err
			}
		}
	}
	verdict := r.Verdict()
	status := StatusPass
	switch verdict {
	case VerdictFail:
		status = StatusFail
	case VerdictRefer:
		status = StatusRefer
	case VerdictIncomplete:
		status = StatusUnmeasured
	}
	_, err := fmt.Fprintf(w, "\n%s\n", pal.paint(status,
		fmt.Sprintf("%s %s in %.1fs", r.command, verdictWord[verdict], time.Since(r.started).Seconds())))
	return err
}

// jsonRow is the wire shape of a row. Statuses travel as their own names
// rather than as glyphs: a consumer that has to map "!" back onto three
// different meanings is doing the work this document exists to save it.
//
// It is a separate type from Row even though the two currently agree field
// for field, because they answer to different pressures — Row follows what
// the terminal needs, and this follows what a consumer has been promised.
// TestJSONKeysArePartOfTheContract pins the keys, so a field added to Row for
// rendering reasons cannot quietly become part of the published document.
type jsonRow struct {
	Status Status   `json:"status"`
	Label  string   `json:"label"`
	Value  string   `json:"value,omitempty"`
	Detail []string `json:"detail,omitempty"`
	// Log is the path to everything this row's work printed. A consumer
	// linking it is the whole reason it travels here and not only in the
	// prose a human reads.
	Log string `json:"log,omitempty"`
}

type jsonReport struct {
	Command    string    `json:"command"`
	Verdict    Verdict   `json:"verdict"`
	Exit       int       `json:"exit"`
	DurationMS int64     `json:"duration_ms"`
	Rows       []jsonRow `json:"rows"`
	// Findings are the located claims this run made, keyed to nothing in
	// Rows. A consumer anchoring one to a line reads these; a human reads the
	// rows, which say the same thing in prose.
	Findings []contract.Finding `json:"findings,omitempty"`
	// Crashed are the gates whose findings are not a complete answer, so a
	// consumer comparing Findings against an earlier run's leaves each one's
	// bucket alone.
	Crashed []contract.Crash `json:"crashed,omitempty"`
	// Ruleset names the rules the run was measured under, and is absent when
	// the run recorded none.
	Ruleset *contract.Identity `json:"ruleset,omitempty"`
}

// Document is a report read back — the published shape of WriteJSON, and the
// only supported way into one.
//
// It exists because a run and the thing that renders its pull-request comment
// are different processes, on different machines: the comment is assembled
// from the documents several runs wrote, so the document has to be readable
// and not only writable. Reading the text grammar instead is what couples a
// consumer to a rendering that is free to change.
type Document struct {
	Command    string
	Verdict    Verdict
	Exit       int
	DurationMS int64
	Rows       []Row
	Findings   []contract.Finding
	Crashed    []contract.Crash
	Ruleset    *contract.Identity
}

// ReadDocument decodes one report document.
//
// Unknown keys are accepted, unlike everywhere else lydite parses input. A
// document is lydite's own output rather than something an author wrote, so
// there is no one to tell that a key is stale — and the reader is routinely an
// older binary than the writer, since a workflow pins the version that renders
// the comment separately from the one that ran the suite. Rejecting a key a
// newer lydite added would fail the comment for a run that succeeded.
//
// A missing command or verdict is still an error: that is not a newer shape,
// it is not a report.
func ReadDocument(r io.Reader) (Document, error) {
	var doc jsonReport
	if err := json.NewDecoder(r).Decode(&doc); err != nil {
		return Document{}, fmt.Errorf("read report document: %w", err)
	}
	if doc.Command == "" || doc.Verdict == "" {
		return Document{}, fmt.Errorf("read report document: no command or verdict, so this is not a lydite report")
	}
	rows := make([]Row, 0, len(doc.Rows))
	for _, row := range doc.Rows {
		rows = append(rows, Row(row))
	}
	return Document{
		Command:    doc.Command,
		Verdict:    doc.Verdict,
		Exit:       doc.Exit,
		DurationMS: doc.DurationMS,
		Rows:       rows,
		Findings:   doc.Findings,
		Crashed:    doc.Crashed,
		Ruleset:    doc.Ruleset,
	}, nil
}

// WriteJSON renders the machine grammar. It carries the same rows as the
// text, so the two can never disagree about what happened, and it is what
// anything automated reads: screen-scraping the human surface couples a
// consumer to a rendering that is free to change, which costs that consumer a
// synchronised release for every refinement to the terminal output.
func (r *Report) WriteJSON(w io.Writer) error {
	rows := make([]jsonRow, 0, len(r.rows))
	for _, row := range r.rows {
		rows = append(rows, jsonRow(row))
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(jsonReport{
		Command:    r.command,
		Verdict:    r.Verdict(),
		Exit:       r.ExitCode(),
		DurationMS: time.Since(r.started).Milliseconds(),
		Rows:       rows,
		Findings:   r.findings.Findings(),
		Crashed:    r.crashed,
		Ruleset:    r.ruleset,
	})
}

// Write picks a grammar and renders.
func (r *Report) Write(w io.Writer, asJSON, color bool) error {
	if asJSON {
		return r.WriteJSON(w)
	}
	return r.WriteText(w, color)
}
