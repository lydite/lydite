package contract

import "time"

// Kind is what a line in a ledger partition is.
type Kind string

const (
	// KindEntry is a recording of one commit's scalars.
	KindEntry Kind = "entry"
	// KindGap is the writer saying that records between two commits are
	// missing and will never arrive.
	KindGap Kind = "gap"
)

// Kinds is every kind a ledger line can be.
var Kinds = []Kind{KindEntry, KindGap}

// JSONSchemaEnum is the closed set the schema allows a kind to hold.
func (Kind) JSONSchemaEnum() []Kind { return Kinds }

// Record is one line of a ledger partition.
type Record struct {
	Kind Kind `json:"kind"`
	// At is the commit's own date, in UTC. The clock at append time is
	// deliberately not used: it would put a re-recording in a different
	// partition from the recording it repeats, where the deduplication cannot
	// see it, and would make a delayed CI job look like a delayed commit.
	At time.Time `json:"at"`
	// Commit is the commit this record describes, and is its identity: an
	// append that finds this commit already recorded writes nothing. A commit
	// and not a tree, which is what a baseline is keyed by and for a reason
	// that does not carry over — a baseline answers "what was measured for
	// this content", so a pull request and the commit it becomes share one
	// deliberately, while history is a sequence of events and two commits with
	// the same tree are two points on the line.
	Commit string `json:"commit"`
	// Parent is the commit's first parent, and is what makes the file
	// self-checking: a record whose parent is not the previous record's commit
	// is a break, whether or not the Gap record that should sit between them
	// was ever written.
	Parent string `json:"parent,omitempty"`
	// Tree is what the commit points at, so a record can be joined to the
	// baseline recorded for the same content.
	Tree string `json:"tree,omitempty"`
	// Branch is what the recording ran on. History is per branch: a line
	// drawn across every branch at once is not a line anybody can read.
	Branch string `json:"branch"`
	// Ruleset names the rules this record's scalars were measured under, as
	// the documents of the run that measured them named it. Absent on a gap,
	// which measured nothing, and on an entry whose documents named none or
	// disagreed: two scalars are comparable only under one ruleset, and a
	// record claiming one its documents did not agree on would say they are.
	// A record written without it reads back as nil.
	Ruleset *Identity `json:"ruleset,omitempty"`
	// Components is each component's scalars, absent on a gap.
	//
	// Per component and not per repository, because the component is the unit
	// every gate lydite has reports at, and a repository-wide figure cannot
	// answer which component moved. The repository-wide figures are sums over
	// these and are deliberately not stored beside them: two quantities that
	// must agree are two quantities free to disagree.
	Components map[string]Component `json:"components,omitempty"`
	// RootFindings is how many claims each ROOT-SCOPED gate made, by gate
	// name — a check that runs over the repository rather than over a
	// component, which is Semgrep.
	//
	// Beside Components rather than inside one, because a root-scoped claim
	// names no component and nothing may invent one for it: attributing
	// Semgrep's finding in a path to whichever component happens to contain
	// that path would be the ledger deciding an ownership question the
	// declaration does not answer, and a finding outside every component
	// would have nowhere to go at all.
	//
	// It is not a sum over Components and must never be read as one. The
	// repository-wide figures ARE sums nobody stores; this is a different
	// measurement, taken once over the whole tree.
	RootFindings map[string]int `json:"root_findings,omitempty"`
	// FindingEvents is which located claims appeared or resolved on this
	// commit, against the branch's open set replayed up to it.
	//
	// Transitions and not the whole open set, because a finding that stays
	// open would otherwise be written into every recording for as long as it
	// lives — for pre-existing debt, indefinitely — so a quiet commit carries
	// none and the field is omitted. ledger.BranchState is how the set is
	// read back.
	//
	// Not named Findings: Component.Findings is already the per-gate counts
	// this is additive to, and one word must not answer two different
	// questions on two types in one package. Adding it needs no new history
	// directory version, because a record written without it reads back as
	// one with no finding events, which is honestly what it has.
	FindingEvents []FindingEvent `json:"finding_events,omitempty"`
	// Gap says how wide the break before this record is, and is set only on a
	// gap record.
	Gap *Gap `json:"gap,omitempty"`
}

// FindingTransition is what happened to a fingerprint between the branch's
// last recording and this one.
type FindingTransition string

const (
	// FindingAppeared is a fingerprint this recording's scan holds that the
	// branch's open set, replayed up to this commit, did not.
	FindingAppeared FindingTransition = "appeared"
	// FindingResolved is a fingerprint the branch's open set held that this
	// recording's scan, for the same gate and component, does not.
	FindingResolved FindingTransition = "resolved"
)

// FindingTransitions is every transition a finding event can carry.
var FindingTransitions = []FindingTransition{FindingAppeared, FindingResolved}

// JSONSchemaEnum is the closed set the schema allows a transition to hold.
func (FindingTransition) JSONSchemaEnum() []FindingTransition { return FindingTransitions }

// FindingEvent is one fingerprint's transition, carried on the record it
// transitioned on.
//
// Gate and Component are structural — a transition without them cannot be
// bucketed — while Path and Rule are what a history view renders without a
// second lookup. The claim's message is deliberately absent: a tool that
// rewords its own diagnostic has not found something different, which is why
// the fingerprint excludes it too, and a message frozen at first appearance
// would render wording a current run no longer produces beside a fingerprint
// that correctly says nothing changed.
type FindingEvent struct {
	Transition FindingTransition `json:"transition"`
	// Fingerprint is exactly what Finding.Fingerprint returns.
	Fingerprint string `json:"fingerprint"`
	Gate        string `json:"gate"`
	// Component is empty for a root-scoped gate, as RootFindings treats one.
	Component string `json:"component,omitempty"`
	Path      string `json:"path"`
	Rule      string `json:"rule,omitempty"`
}

// Component is one component's scalars for one commit.
//
// Every metric is a pointer, and every per-gate count a key that may be
// missing, so absent and zero are different answers. They have to be: a
// component with no function above the CRAP threshold records zero, and one
// lydite computes no score for records nothing — and a series that read the
// second as the first would draw a clean line through a metric nobody
// measured.
type Component struct {
	// Coverage is the component's line counts.
	Coverage *Lines `json:"coverage,omitempty"`
	// CRAP is how many of its functions sit above the threshold, and the
	// worst of them.
	CRAP *CRAP `json:"crap,omitempty"`
	// Tests is what became of its suite's tests.
	Tests *Counts `json:"tests,omitempty"`
	// Findings is how many located claims each scanner gate made about this
	// component, by gate name.
	//
	// Per gate rather than one total, because a total cannot answer which
	// scanner moved — the same reason the scalars are per component rather
	// than per repository — and because absent and zero have to be different
	// answers here in a way one integer cannot express: a gate that ran and
	// found nothing records 0, while a gate that does not apply to this
	// component's language is not a key at all. A series that read the second
	// as the first would draw a clean line through a scanner that never ran.
	//
	// Scanner gates only. CRAP is already counted by CRAP.Above, and
	// recording it again here would make two quantities that must agree into
	// two quantities free to disagree; patch coverage is likewise the
	// PatchPercent the coverage counts already carry. Mutation is counted by
	// Mutation, whose six outcomes one total could not express.
	Findings map[string]int `json:"findings,omitempty"`
	// Mutation is what a post-merge run made of this component's mutants.
	//
	// One pointer to a struct and not six optional counts: the six always
	// arrive together out of one run, and per-field optionality would encode a
	// granularity the data never has. It is absent for a component the merge
	// commit's diff did not touch, for one declared `mutation: false`, and for
	// one whose run did not complete — a component that ran and killed every
	// mutant records a survived count of nought, which is a measured zero and
	// a different fact from absence.
	Mutation *Mutation `json:"mutation,omitempty"`
	// Producer names the instrument that measured the coverage, for the
	// reason a baseline entry carries one: a runner or provider bump changes
	// what a line is, so a step in the line is a change of definition rather
	// than a change in the code. A ledger cannot refuse the comparison the
	// way a gate does — it records both sides — so it records what made them.
	Producer string `json:"producer,omitempty"`
}

// Lines is a covered-of-total count.
type Lines struct {
	Covered int `json:"covered"`
	Total   int `json:"total"`
}

// CRAP is the two complexity scalars, exactly as the baseline stores them.
type CRAP struct {
	Above int     `json:"above"`
	Worst float64 `json:"worst"`
}

// Mutation is the six outcomes a mutation run sorts every mutant into and the
// time it took to do it, exactly as mutants.json stores them.
//
// Acknowledged is here for the reason the other five are: a `//lydite:equivalent`
// declaration is a fact about a mutant that existed only on a line the change
// touched, and after the merge there is no diff left to re-derive it from. It
// is also what keeps a total reconstructible rather than an undercount missing
// whatever a declaration took out of the denominator.
type Mutation struct {
	Killed       int `json:"killed"`
	TimedOut     int `json:"timed_out"`
	OutOfMemory  int `json:"out_of_memory"`
	Survived     int `json:"survived"`
	Unviable     int `json:"unviable"`
	Acknowledged int `json:"acknowledged"`
	// ElapsedSeconds is how long the run took to sort them: the component's
	// baseline suite and every mutant after it, machine time rather than
	// wall-clock. It is what a runtime budget would later be argued from, and
	// nothing else here can be: a mutation run is not recomputable after the
	// merge, so a cost nobody wrote down is a cost nobody can ever measure.
	//
	// Nought means the run recorded no elapsed time, which is every record
	// written before this field and every one whose mutants.json carried none.
	// A run that happened cannot produce it, so absent and nought are one
	// answer, and neither is a run that took no time. It is a plain float and
	// not a pointer for that reason — the six counts beside it are the shape
	// this struct exists to keep whole, and a nought here is already
	// unambiguous.
	ElapsedSeconds float64 `json:"elapsed_seconds,omitempty"`
}

// Gap is a break in the history, and what the writer could establish about it.
type Gap struct {
	// From is the newest recorded ancestor, and is empty when the writer
	// could not find one.
	From string `json:"from,omitempty"`
	// Missing is how many commits lie strictly between From and the record's
	// own commit, along the first-parent chain. Zero when unknown, which
	// Reason then says.
	Missing int `json:"missing,omitempty"`
	// Reason says what the writer could and could not establish, in the words
	// a reader of the branch gets rather than a code they would have to look
	// up. A gap is the one record whose whole content is an explanation.
	Reason string `json:"reason"`
}

// Rollup is one day of one branch, as the ledger's daily projection stores it.
//
// It names its branch even though the file it lives in is that branch's, so a
// row read on its own says what it is about. The path is where a reader looks;
// the field is what a row means.
type Rollup struct {
	Day    string `json:"day"`
	Branch string `json:"branch"`
	// At and Commit are the last entry of the day, and are what the row's
	// components describe.
	At         time.Time            `json:"at"`
	Commit     string               `json:"commit,omitempty"`
	Components map[string]Component `json:"components,omitempty"`
	// RootFindings is that entry's root-scoped counts, carried here for the
	// same reason Components is: the projection is what the dashboard reads,
	// and a scalar the rollup drops is one no chart can draw without walking
	// every partition.
	RootFindings map[string]int `json:"root_findings,omitempty"`
	// Entries and Gaps are how many records the day held, so a downsampled
	// row still says how much it is standing in for.
	Entries int `json:"entries"`
	Gaps    int `json:"gaps,omitempty"`
}

// OpenFinding is one finding still open on a branch, as the open-findings
// snapshot records it. It carries a location and the tool's one-line message,
// never an excerpt of source or any tool text that can quote it (no site, no
// detail): a secret a scanner flagged must not gain a second copy in the
// branch's history. Fix is lydite's own source-free advice (the version that
// clears a vulnerable dependency, say), so unlike site and detail it can be
// kept. An entry with no known fields is identity only —
// fingerprint, gate and component.
type OpenFinding struct {
	Gate        string `json:"gate"`
	Component   string `json:"component"`
	Path        string `json:"path,omitempty"`
	Line        int    `json:"line,omitempty"`
	EndLine     int    `json:"end_line,omitempty"`
	Rule        string `json:"rule,omitempty"`
	Severity    string `json:"severity,omitempty"`
	Message     string `json:"message,omitempty"`
	Ordinal     int    `json:"ordinal,omitempty"`
	Fix         string `json:"fix,omitempty"`
	Fingerprint string `json:"fingerprint"`
}

// OpenHeader is the header every part of an open-findings snapshot carries,
// so a reader can check that the parts it fetched belong together.
type OpenHeader struct {
	Branch string    `json:"branch"`
	Commit string    `json:"commit"`
	At     time.Time `json:"at"`
	Part   int       `json:"part"`
	Parts  int       `json:"parts"`
}

// OpenDocument is one part of an open-findings snapshot: its header, and the
// findings that part holds.
type OpenDocument struct {
	OpenHeader
	Findings []OpenFinding `json:"findings"`
}
