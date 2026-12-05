package mutation

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/ruleset"
)

// CountsFileName is the file a mutation run writes its counts to, inside the
// reports directory.
//
// It is `mutants.json` and not anything with "mutation" in it. The mutation is
// the act and the mutant is the artefact, and this document counts artefacts —
// but the harder constraint is that the name has to survive being read beside
// `mutation.json` in a directory listing and matched beside it in a workflow's
// `find`, which a near-homograph would not.
//
// A flat file and not a directory: a component named `mutants` writes its logs
// under `mutants/`, and a file cannot collide with a directory. It carries no
// command and no verdict, because it is data a later command consumes rather
// than a report anything renders.
const CountsFileName = "mutants.json"

// SummaryOf is the stored counts back as the tally every score is taken from,
// so a folded document and a single run compute a figure through one
// implementation.
func SummaryOf(c contract.MutantCounts) Summary {
	return Summary{
		Killed:       c.Killed,
		TimedOut:     c.TimedOut,
		OutOfMemory:  c.OutOfMemory,
		Survived:     c.Survived,
		Unviable:     c.Unviable,
		Acknowledged: c.Acknowledged,
	}
}

// CountsOf is one component's summary and the time it took, as the document
// stores them.
func CountsOf(s Summary, elapsed time.Duration) contract.MutantCounts {
	return contract.MutantCounts{
		Killed:         s.Killed,
		TimedOut:       s.TimedOut,
		OutOfMemory:    s.OutOfMemory,
		Survived:       s.Survived,
		Unviable:       s.Unviable,
		Acknowledged:   s.Acknowledged,
		ElapsedSeconds: elapsed.Seconds(),
	}
}

// ReadCounts loads one run's counts from a reports directory.
func ReadCounts(reportsDir string) (contract.Mutants, error) {
	path := filepath.Join(reportsDir, CountsFileName)
	data, err := os.ReadFile(path) // #nosec G304 -- the path is a reports directory the caller named
	if err != nil {
		return contract.Mutants{}, err
	}
	var doc contract.Mutants
	if err := json.Unmarshal(data, &doc); err != nil {
		return contract.Mutants{}, fmt.Errorf("%s: %w", path, err)
	}
	// A document naming no tree cannot be bound to a checkout, so nothing can
	// be recorded against it. Refused here rather than defaulted: this is not a
	// newer document, it is not a measurement.
	if doc.Tree == "" {
		return contract.Mutants{}, fmt.Errorf("%s: names no tree, so there is nothing it can be recorded against", path)
	}
	if err := doc.Validate(); err != nil {
		return contract.Mutants{}, fmt.Errorf("%s: %w", path, err)
	}
	return doc, nil
}

// WriteCounts saves the document into a reports directory.
//
// Unconditionally: a measurement that reaches the write only when somebody
// remembered a flag records nothing when they forget.
func WriteCounts(reportsDir string, doc contract.Mutants) error {
	if err := os.MkdirAll(reportsDir, 0o750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(reportsDir, CountsFileName), append(data, '\n'), 0o600)
}

// FoldCounts merges the documents of a sharded run into one.
//
// Every document must describe the same tree. Shards that mutated different
// trees are not parts of one run, and folding them would report a score no
// tree ever had — the numbers each right and the total wrong.
//
// A component belongs to exactly one shard, so a second entry for one
// component means two jobs ran the same work: the first is kept and the fold
// does not pretend to arbitrate between them. A shard that ran nothing
// contributes no entry rather than a zeroed one, so it cannot win that
// arbitration for a component another shard actually mutated.
//
// The one exception is an incomplete entry, which wins over a complete one
// wherever either shard stands: two jobs that disagree about whether a
// component finished are a run that cannot claim it did. The first incomplete
// entry is kept whole rather than summed with another, because two entries for
// one component are the same mutants measured twice, and a sum would count
// them twice.
//
// The folded ruleset is the one every shard names, and absent when any shard
// names none or two disagree. A disagreement does not refuse the fold: the
// counts are each still what their shard measured, and only the claim that
// one ruleset measured them all is withdrawn.
func FoldCounts(docs []contract.Mutants) (contract.Mutants, error) {
	if len(docs) == 0 {
		return contract.Mutants{}, fmt.Errorf("no mutant counts were found in any of the named report directories")
	}
	out := contract.Mutants{Tree: docs[0].Tree, Components: map[string]contract.MutantCounts{}}
	ids := make([]*contract.Identity, 0, len(docs))
	for _, doc := range docs {
		ids = append(ids, doc.Ruleset)
		if doc.Tree != out.Tree {
			return contract.Mutants{}, fmt.Errorf(
				"the mutant counts describe different trees (%s and %s), so they are not shards of one run",
				shortSHA(out.Tree), shortSHA(doc.Tree))
		}
		for name, counts := range doc.IncompleteComponents {
			if _, seen := out.IncompleteComponents[name]; seen {
				continue
			}
			if out.IncompleteComponents == nil {
				out.IncompleteComponents = map[string]contract.MutantCounts{}
			}
			out.IncompleteComponents[name] = counts
			delete(out.Components, name)
		}
		for name, counts := range doc.Components {
			if _, seen := out.Components[name]; seen {
				continue
			}
			if _, cut := out.IncompleteComponents[name]; cut {
				continue
			}
			out.Components[name] = counts
		}
	}
	out.Ruleset = ruleset.Agree(ids...)
	return out, nil
}

// shortSHA truncates a tree hash to what an error needs to name a disagreement
// without printing the whole thing.
func shortSHA(sha string) string {
	return sha[:min(len(sha), 12)]
}
