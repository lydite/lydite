package contract

// Measurements is what a run measured: the baseline candidate `lydite test
// record` lands, and the numbers `lydite test merge` composes the
// repository-wide figures from.
//
// It exists because the run that measures and the writes that follow are
// different jobs. Measuring executes the repository's suites and its
// setup/teardown shell; recording needs a token that can push, and composing
// needs every shard's answer at once. A document between them is what lets
// each of those hold what the measuring job must not.
//
// It is deliberately not a ui.Document. A report is rendered and read by a
// person; this is data with a schema its consumers depend on, and the two have
// different readers and different lifetimes. Keeping it out of ui.Document
// also keeps a coverage-shaped field off the type every command renders
// through.
type Measurements struct {
	// Tree is the tree these measurements describe, and is what binds the
	// document to the checkout it may be recorded from. Without it a
	// mis-wired workflow records one tree's numbers under another tree's key,
	// silently, and that entry then gates every later change.
	Tree string `json:"tree"`
	// Components is each component's entry. Absent entirely when the run
	// measured nothing at all, which is not the same as an empty object and
	// is why Reason is beside it.
	Components map[string]ComponentMeasurement `json:"components,omitempty"`
	// Gated says this run compared what it measured against a baseline. It is
	// stated rather than inferred from an entry carrying one: a first
	// adoption gates every component against nothing and would otherwise be
	// indistinguishable from a run on the default branch, which compares
	// nothing on purpose. The fold reads it to decide whether its
	// repository-wide figures are a comparison or a measurement.
	Gated bool `json:"gated,omitempty"`
	// Reason says why there is nothing to record, and is empty exactly when
	// there is something. A document that simply omitted its components would
	// be indistinguishable from one that measured a repository with none.
	Reason string `json:"reason,omitempty"`
	// Tests is what became of each component's suite, for the components this
	// run ran.
	//
	// Beside Components rather than inside it, and the separation is
	// load-bearing. A component whose suite FAILED has test counts and
	// deliberately has no baseline entry: a report written by a run that
	// stopped early is not a measurement of the tree. Carrying the counts
	// inside Components would put that component in the map every
	// completeness check reads, so a failing suite would satisfy
	// missingFromRecord and land a baseline entry of nought covered lines —
	// which every later change then gates against.
	//
	// It is also why these are not a baseline at all. They are recorded in
	// the quality history, which asks what happened rather than what the tree
	// measures, and nothing compares them against a previous value.
	Tests map[string]Counts `json:"tests,omitempty"`
	// PatchSkipped is how many changed files have no per-line coverage, for
	// each component with no entry in Components to carry a PatchCount: a
	// coverage gap holds them, or the component has no measurement. It is
	// outside Components for the reason Tests is.
	PatchSkipped map[string]int `json:"patch_skipped,omitempty"`
	// Ruleset names the rules these measurements were taken under, and is
	// absent when the run could not resolve it. A fold carries it only where
	// every shard names the same one.
	Ruleset *Identity `json:"ruleset,omitempty"`
}

// ComponentMeasurement is one component's contribution: what would be
// recorded, whether this run actually measured it, and what the fold needs to
// compose a figure over every component without touching the network.
type ComponentMeasurement struct {
	Entry
	// Unanchored is the counts this run took, before a within-tolerance dip
	// was anchored back to the baseline's percentage. Absent when the two
	// agree, which is every entry but a tolerated dip.
	//
	// The two are different quantities and the fold needs both: what
	// `lydite test record` lands is the anchored entry, because recording a
	// dipped number verbatim turns the tolerance into an unbounded downward
	// ratchet — and what `coverage(repo)` sums is what was measured, because
	// an unsharded run composes from exactly that. Composing from the anchored
	// entry instead gives a sharded run headroom it did not earn, and prints a
	// total a reader cannot reach by adding up the rows above it.
	Unanchored *LineCount `json:"unanchored,omitempty"`
	// Carried marks an entry inherited from the base tree rather than
	// measured here, because affected selection did not run this component.
	//
	// A fold needs it, because the same component can appear in more than one
	// document and only one copy came from a suite that ran: taking the last
	// would record the base tree's number for a component the change rewrote.
	// It is also what a composed figure counts, so a row can say how much of
	// itself this run measured.
	Carried bool `json:"carried,omitempty"`
	// Patch is this component's changed lines and how many of them its report
	// covers, absent when the change touched none of them and no file in a
	// coverage gap. `patch(repo)` is
	// summed over these — a report's rows carry rendered prose rather than
	// numbers, so folding reports could not recover them.
	Patch *PatchCount `json:"patch,omitempty"`
	// Base is the baseline entry this component was gated against, absent for
	// a run that gated nothing and for one a different instrument measured. It
	// travels here so `lydite test merge` composes the baseline side of every
	// figure from what the shards already read, rather than reading the lydite
	// branch a second time.
	Base *Entry `json:"base,omitempty"`
	// CRAP is this component's complexity scalars, absent for a component
	// lydite scores none of and for one whose score could not be taken.
	//
	// It rides on the entry rather than in a document of its own, because a
	// score is derived from the coverage measurement beside it and the two are
	// recorded by the same command from the same fold. They are separate
	// documents only where they are *stored*, which is where the cost of
	// coupling them falls: a change to what one records must not be a cache
	// miss in the other.
	//
	// No baseline entry beside it, unlike Base. The fold composes no CRAP
	// comparison — the per-component gate is strictly the stricter one, since
	// a change adding a function above the threshold to one component and
	// removing one from another fails there and nets to zero over the
	// repository — so nothing downstream has a comparison to make.
	CRAP *CRAPEntry `json:"crap,omitempty"`
	// CRAPFunctions is every function of this component scoring above the
	// threshold, worst first. It is absent for a component with none above the
	// gate and for an entry carried from the baseline, so those two stay
	// distinguishable from a measured component that has some.
	//
	// Unbounded by decision: the list is the evaluation the report exists to
	// show, where a finding row caps the names it prints. A sibling of CRAP
	// rather than a field of CRAPEntry, because CRAPEntry is what the baseline
	// stores and compares, and a list of names cannot be compared across trees.
	CRAPFunctions []CRAPFunction `json:"crap_functions,omitempty"`
}

// CRAPFunction is one function scoring above the CRAP threshold.
type CRAPFunction struct {
	Name       string  `json:"name"`
	File       string  `json:"file"`
	Line       int     `json:"line"`
	Complexity int     `json:"complexity"`
	Covered    int     `json:"covered"`
	Total      int     `json:"total"`
	Score      float64 `json:"score"`
}

// PatchCount is a component's changed lines, and how many of them its coverage
// report covers.
type PatchCount struct {
	Hit   int `json:"hit"`
	Total int `json:"total"`
	// Skipped is how many changed files are in a coverage gap, so none of
	// their lines are in Hit or Total.
	Skipped int `json:"skipped,omitempty"`
}

// Entry is one component's measurement: its line counts, and what produced
// them.
//
// The counts are embedded rather than held in a named field so that an entry
// reads as the counts it mostly is: Covered, Total and Percent are promoted,
// and the JSON is a flat object rather than a nested one.
type Entry struct {
	LineCount
	// Producer names the instrument that wrote the report these counts came
	// from — the Go toolchain, cargo-llvm-cov and the Rust toolchain, or a
	// JavaScript workspace's own test runner and coverage provider.
	//
	// It is here because the gate's whole claim is "is this worse than it
	// was", which means something only if both sides measured the same
	// quantity. A runner or provider bump changes what a line is: vitest
	// 3.2.7 to 4.1.11 took one workspace from 345 lines to 152 over an
	// identical tree, 185 of the 193 dropped lines being covered ones, and
	// the gate reported the fall as a regression by the author of the bump.
	// Compared verbatim, so any difference reports the component new rather
	// than regressed — see docs/adr/0025.
	//
	// Empty when lydite could not identify what measured a component, which
	// is possible only for JavaScript: it is the one language whose measuring
	// instrument lydite deliberately does not pin, since installing one into
	// the tree it is about to gate would have lydite change what the
	// repository resolves to. An empty producer matches only another empty
	// one, so a component whose instrument lydite cannot name is still
	// compared rather than permanently reported new.
	Producer string `json:"producer,omitempty"`
}

// CRAPEntry is one component's CRAP scalars: how many of its functions score
// above the threshold, and the highest score any of them reached.
//
// Two numbers and not the functions themselves. The gate is the delta of the
// count, and a list of names cannot be compared across trees — a function
// renamed or moved would read as one fixed and one introduced. The names
// belong in the row a run renders, where a reader can act on them.
type CRAPEntry struct {
	// Above is how many functions exceed the threshold, and is the only
	// number the gate compares. A change may not raise it.
	Above int `json:"above"`
	// Worst is the highest CRAP value in the component. Recorded because a
	// quality ledger cannot recompute it after the fact, and never gated: a
	// change taking the worst function from 400 to 380 has improved nothing
	// anybody can act on, and one adding a well-tested complex function
	// raises it without adding a thing to fix.
	Worst float64 `json:"worst"`
	// Producer names the instrument that measured the coverage half of the
	// score, for the reason Entry carries one: a toolchain that counts
	// statements differently moves every function's coverage, and the count
	// on the far side of that is a different quantity rather than a
	// regression. Compared verbatim, so a difference reports the component
	// new.
	Producer string `json:"producer,omitempty"`
}

// LineCount is one component's tally of executable lines: how many the
// coverage report knows about, and how many of those were hit. For Go it
// counts statements rather than lines, because that is what a Go coverage
// profile records; the ratio is the same quantity either way.
//
// Counts rather than a percentage, everywhere they travel. A percentage cannot
// be re-weighted: composing a language or a global figure out of components
// needs each component's size, and so does a run that measured only some of
// them. Once a component is reduced to one number its size is gone, and the
// only aggregation left is a mean in which a 230-line component moves the
// headline as much as a 5,000-line one.
type LineCount struct {
	Covered int `json:"covered"`
	Total   int `json:"total"`
}

// Percent is the covered-over-total ratio as a percentage. A count with
// nothing to measure is never a 0% — Measured is the predicate that keeps it
// out of an aggregate and out of a floor comparison.
func (c LineCount) Percent() float64 {
	if c.Total == 0 {
		return 0
	}
	return float64(c.Covered) / float64(c.Total) * 100
}

// Measured reports whether this count came from a report with something in it.
// A component whose report lists no coverable line at all is unmeasured, never
// 0% covered: the two read identically in a percentage and mean opposite
// things.
func (c LineCount) Measured() bool { return c.Total > 0 }

// Add sums two counts. The per-language and global figures are sums over the
// same per-component entries, which is what stops the three altitudes lydite
// reports from being able to disagree.
func (c LineCount) Add(o LineCount) LineCount {
	return LineCount{Covered: c.Covered + o.Covered, Total: c.Total + o.Total}
}
