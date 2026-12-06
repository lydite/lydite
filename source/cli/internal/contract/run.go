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
