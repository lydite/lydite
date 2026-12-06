package contract

// Status is what one row of a run reports. The set is closed: rendering a
// status the grammar has no glyph for would silently drop it to a context
// line, and a verdict nobody can see is the failure mode the terminal surface
// exists to prevent.
type Status string

const (
	// StatusPass is a check that ran and was satisfied.
	StatusPass Status = "pass"
	// StatusFail is a gate the author clears by doing more work.
	StatusFail Status = "fail"
	// StatusRefer is lydite handing the change to a human. It names no
	// defect: on day one, with an empty exemption set, every change is
	// referred including a perfect one.
	StatusRefer Status = "refer"
	// StatusUnmeasured is a gate that did not run — no tooling, no report,
	// a path-filtered CI job. Amber, because reading as a pass is exactly
	// how a green summary ships next to a real regression.
	StatusUnmeasured Status = "unmeasured"
	// StatusDropped is a measurement that a baseline has and the tree no
	// longer produces, because the source left the tree.
	StatusDropped Status = "dropped"
	// StatusNew is a measurement with nothing to compare against yet.
	StatusNew Status = "new"
	// StatusContext carries a reason, a cause, or a next step. Never a
	// verdict, so it never votes on the exit code.
	StatusContext Status = "context"
	// StatusDeclined is a whole concern the repository chose not to run at
	// all — distinct from StatusUnmeasured, which is an input that went
	// missing when it was expected. Non-voting like StatusContext, but a
	// section is either a gap nobody asked about, or a decision stated on
	// purpose.
	StatusDeclined Status = "declined"
)

// Statuses is every status a row can report.
var Statuses = []Status{
	StatusPass, StatusFail, StatusRefer, StatusUnmeasured,
	StatusDropped, StatusNew, StatusContext, StatusDeclined,
}

// JSONSchemaEnum is the closed set the schema allows a status to hold.
func (Status) JSONSchemaEnum() []Status { return Statuses }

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

// Verdicts is every verdict a run can reach.
var Verdicts = []Verdict{VerdictPass, VerdictFail, VerdictRefer, VerdictIncomplete}

// JSONSchemaEnum is the closed set the schema allows a verdict to hold.
func (Verdict) JSONSchemaEnum() []Verdict { return Verdicts }

// RunRow is the wire shape of one row of a run. Statuses travel as their own
// names rather than as glyphs: a consumer that has to map "!" back onto three
// different meanings is doing the work this document exists to save it.
//
// It is a separate type from the row a renderer holds even where the two agree
// field for field, because they answer to different pressures — the renderer's
// row follows what the terminal needs, and this follows what a consumer has
// been promised. TestTheRunDocumentBytes pins the keys, so a field added to the
// renderer's row cannot quietly become part of the published document.
type RunRow struct {
	Status Status   `json:"status"`
	Label  string   `json:"label"`
	Value  string   `json:"value,omitempty"`
	Detail []string `json:"detail,omitempty"`
	// Log is the path to everything this row's work printed. A consumer
	// linking it is the whole reason it travels here and not only in the
	// prose a human reads.
	Log string `json:"log,omitempty"`
}

// RunDocument is the document one run writes: `scan.json`, `test.json` and
// every other command's `--json` output.
type RunDocument struct {
	Command    string   `json:"command"`
	Verdict    Verdict  `json:"verdict"`
	Exit       int      `json:"exit"`
	DurationMS int64    `json:"duration_ms"`
	Rows       []RunRow `json:"rows"`
	// Findings are the located claims this run made, keyed to nothing in
	// Rows. A consumer anchoring one to a line reads these; a human reads the
	// rows, which say the same thing in prose.
	Findings []Finding `json:"findings,omitempty"`
	// Crashed are the gates whose findings are not a complete answer, so a
	// consumer comparing Findings against an earlier run's leaves each one's
	// bucket alone.
	Crashed []Crash `json:"crashed,omitempty"`
	// Ruleset names the rules the run was measured under, and is absent when
	// the run recorded none.
	Ruleset *Identity `json:"ruleset,omitempty"`
}
