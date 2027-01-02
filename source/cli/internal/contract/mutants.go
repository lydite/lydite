package contract

import (
	"fmt"
	"time"
)

// Mutants is what a mutation run made of the mutants it generated: the scalars
// `lydite mutation merge` folds across shards and `lydite test record` lands in
// the quality history.
//
// It exists because the counts live nowhere else. A rendered report turns "3
// ran out of memory" into a sentence, and a fold could recover the number only
// by parsing prose the report happens to control today.
type Mutants struct {
	// Tree is the tree these mutants came from, and is what binds the document
	// to the checkout it may be recorded from. Without it a mis-wired workflow
	// records one tree's counts under another tree's key, silently, and the
	// ledger is append-only — there is no later measurement of that commit's
	// diff to correct it with, because after the merge the diff is gone.
	Tree string `json:"tree"`
	// Components is the counts for each component that ran to the end, and
	// presence in it or in IncompleteComponents is the whole "did this run at
	// all" signal.
	//
	// A component that did not run is absent, never present with zeros.
	// Untouched by the diff, declared `mutation: false`, or in a shard that was
	// interrupted before reaching it — all three are the same answer, which is
	// that nothing measured this component. A component that ran and killed
	// every mutant is present with a survived count of nought: a measured zero,
	// and a different fact from absence. Zeros standing in for an absence would
	// record a perfect suite into a permanent history, and win any fold they
	// were part of.
	Components map[string]MutantCounts `json:"components,omitempty"`
	// IncompleteComponents is the counts for each component that stopped before
	// every one of its mutants had a verdict, at a deadline or at an error: the
	// verdicts it did reach, and how many of how many that was. A component is in this or in
	// Components, never both.
	//
	// A key of its own rather than an entry under `components` carrying a
	// marker, because every reader of this document ignores keys it does not
	// know, and a reader older than the marker would read a partial count under
	// `components` as a complete score — folding it into a total, or landing it
	// in the quality history, where nothing ever corrects it. Under a key of its
	// own the same reader finds the component absent, which is the answer it
	// already gives a component nothing measured to completion.
	IncompleteComponents map[string]MutantCounts `json:"incomplete_components,omitempty"`
	// Ruleset names the rules these mutants were generated and judged under,
	// and is absent when the run could not resolve it. A fold carries it only
	// where every shard names the same one.
	Ruleset *Identity `json:"ruleset,omitempty"`
}

// Validate refuses a document whose incomplete entries are not where a reader
// unaware of them would miss them: a marked entry under `components` is a
// partial count every such reader takes for a complete one, and an unmarked
// entry under `incomplete_components` is a partial count that says nothing of
// how partial it is.
func (d Mutants) Validate() error {
	for name, c := range d.Components {
		if c.Incomplete != nil {
			return fmt.Errorf("%s is marked incomplete among the complete components", name)
		}
		if _, both := d.IncompleteComponents[name]; both {
			return fmt.Errorf("%s is both complete and incomplete", name)
		}
	}
	for name, c := range d.IncompleteComponents {
		if c.Incomplete == nil {
			return fmt.Errorf("%s is among the incomplete components and says nothing of how far it got", name)
		}
	}
	return nil
}

// MutantCounts is what became of one component's mutants, and how long that
// took.
//
// It mirrors mutation.Summary rather than serialising it. Summary is the
// in-process tally and carries no JSON tags at all; this is a stored shape its
// readers depend on, and the two have different lifetimes — a rename inside the
// mutation package must not rewrite the keys of every document already on disk.
type MutantCounts struct {
	Killed       int `json:"killed"`
	TimedOut     int `json:"timed_out"`
	OutOfMemory  int `json:"out_of_memory"`
	Survived     int `json:"survived"`
	Unviable     int `json:"unviable"`
	Acknowledged int `json:"acknowledged"`
	// ElapsedSeconds is how long the component took to say all that: its
	// baseline suite and every mutant after it, the same span its row renders.
	//
	// It is data here because the fold and the ledger both need the number, and
	// the only other place it exists is a sentence the row happens to word this
	// way today. Seconds as a float rather than a count of some unit a reader
	// has to guess at, and never a duration string: a stored shape is parsed by
	// readers this document outlives.
	//
	// Nought means no elapsed time was recorded, which is a document an older
	// lydite wrote. A component that ran cannot produce it — a baseline suite
	// and at least one mutant take a measurable time — so a reader may treat
	// the two as the same answer, and must not report nought as a run that
	// took no time.
	ElapsedSeconds float64 `json:"elapsed_seconds,omitempty"`
	// Reused is how many of those mutants were answered from verdicts a
	// previous run recorded rather than measured by this one, so a folded
	// report can say a resume happened. Nought is a run that measured every
	// mutant, and a document an older lydite wrote.
	Reused int `json:"reused,omitempty"`
	// Incomplete is how far a component that stopped part-way got, and is set
	// exactly on the entries under IncompleteComponents. Absent is a component
	// whose every mutant has a verdict, which is also every entry an older
	// lydite wrote, since no older lydite stopped a component part-way and kept
	// what it measured.
	Incomplete *IncompleteCounts `json:"incomplete,omitempty"`
}

// IncompleteCounts is how many of a component's mutants have a verdict, of how
// many the run wanted one for. The counts beside it are over the Measured
// alone.
type IncompleteCounts struct {
	Measured int `json:"measured"`
	Wanted   int `json:"wanted"`
}

// Elapsed is the stored seconds back as a duration, and false where the
// document recorded none.
func (c MutantCounts) Elapsed() (time.Duration, bool) {
	if c.ElapsedSeconds == 0 {
		return 0, false
	}
	return time.Duration(c.ElapsedSeconds * float64(time.Second)), true
}
