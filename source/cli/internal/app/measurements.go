package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/gitstate"
	"lydite/lydite/internal/ruleset"
	teststages "lydite/lydite/internal/stages/test"
)

// measurementsName is the file a run writes what it measured to, inside the
// reports directory.
//
// A flat file and not a directory: readDocuments skips directories, so a
// component named `measurements` writing `.lydite-reports/measurements/test.log`
// cannot collide with this. readDocuments does read every *.json it finds, so
// this one name is skipped there — it is data a later command consumes, not a
// report anything renders.
const measurementsName = "measurements.json"

// measurementsPath is where a run writes what it measured, under root.
func measurementsPath(root string) string {
	return filepath.Join(reportsDir(root), measurementsName)
}

// writeMeasurements saves the document beside the run's report.
//
// Unconditionally, exactly as saveDocument writes the report: a measurement
// that reaches the recording step only when somebody remembered a flag records
// nothing when they forget.
//
// The document is stamped with the identity of the ruleset under root, which
// is the ruleset the run that measured it read.
func writeMeasurements(root string, doc contract.Measurements) error {
	doc.Ruleset = rulesetIdentity(root, os.Stderr)
	if err := os.MkdirAll(reportsDir(root), 0o750); err != nil {
		return err
	}
	ignoreReports(reportsDir(root))
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(measurementsPath(root), append(data, '\n'), 0o600)
}

// readMeasurements loads one run's measurements from a reports directory.
func readMeasurements(dir string) (contract.Measurements, error) {
	path := filepath.Join(dir, measurementsName)
	data, err := os.ReadFile(path) // #nosec G304 -- the path is a reports directory the caller named
	if err != nil {
		return contract.Measurements{}, err
	}
	var doc contract.Measurements
	if err := json.Unmarshal(data, &doc); err != nil {
		return contract.Measurements{}, fmt.Errorf("%s: %w", path, err)
	}
	// A document naming no tree cannot be bound to a checkout, so it cannot
	// be recorded at all. Refused here rather than defaulted, for the reason
	// ReadDocument refuses a document with no command: this is not a newer
	// shape, it is not a measurement.
	if doc.Tree == "" {
		return contract.Measurements{}, fmt.Errorf("%s: names no tree, so there is nothing it can be recorded against", path)
	}
	return doc, nil
}

// shardMeasurements is teststages.MeasurementsReader over the measurements
// documents a matrix of `lydite test` shards wrote.
//
// Each is read by readMeasurements and its error returned unchanged, so the
// text a shard's row shows is the text that code wrote. It keeps every document
// it read, keyed by the directory it was read from: the fold composes from what
// the reads returned, through the document's own fields and the functions over
// them, which no stage boundary carries — rather than reading a directory a second time.
type shardMeasurements struct {
	docs map[string]contract.Measurements
}

var _ teststages.MeasurementsReader = (*shardMeasurements)(nil)

func (s *shardMeasurements) ReadMeasurements(dir string) error {
	doc, err := readMeasurements(dir)
	if err != nil {
		return err
	}
	if s.docs == nil {
		s.docs = map[string]contract.Measurements{}
	}
	s.docs[dir] = doc
	return nil
}

// foldMeasurements merges the documents of a sharded run into one.
//
// Every document must describe the same tree. Shards that measured different
// trees are not parts of one run, and folding them would record a baseline no
// tree ever had — the numbers would each be right and the entry wrong.
//
// A measured entry beats a carried one, whichever order the documents arrive
// in, so a component appearing in several documents is recorded from the run
// that actually measured it. Two measured entries for one component mean two
// runs measured it; the first is kept and the fold does not pretend to
// arbitrate.
//
// The folded ruleset is the one every shard names, and absent when any shard
// names none or two disagree. A disagreement does not refuse the fold: the
// numbers are each still what their shard measured, and only the claim that
// one ruleset measured them all is withdrawn.
func foldMeasurements(docs []contract.Measurements) (contract.Measurements, error) {
	if len(docs) == 0 {
		return contract.Measurements{}, fmt.Errorf("no measurements were found in any of the named report directories")
	}
	out := contract.Measurements{Tree: docs[0].Tree, Components: map[string]contract.ComponentMeasurement{}}
	var reasons []string
	ids := make([]*contract.Identity, 0, len(docs))
	for _, doc := range docs {
		ids = append(ids, doc.Ruleset)
		if doc.Tree != out.Tree {
			return contract.Measurements{}, fmt.Errorf(
				"the measurements describe different trees (%s and %s), so they are not shards of one run",
				shortSHA(out.Tree), shortSHA(doc.Tree))
		}
		// Gated if any shard was. Every shard of one run passes the same
		// flags, so a mix means one of them could not reach a baseline at all
		// — and a figure composed over the rest is still a comparison for the
		// components that have one, which composedRow reports per component.
		if doc.Gated {
			out.Gated = true
		}
		if doc.Reason != "" {
			reasons = append(reasons, doc.Reason)
		}
		for name, counts := range doc.Tests {
			if out.Tests == nil {
				out.Tests = map[string]contract.Counts{}
			}
			// First wins, for the reason a measured entry beats a carried
			// one: every declared component belongs to exactly one shard, so
			// a second answer means two jobs ran the same work and the fold
			// does not pretend to arbitrate between them.
			if _, seen := out.Tests[name]; !seen {
				out.Tests[name] = counts
			}
		}
		for name, files := range doc.PatchSkipped {
			if out.PatchSkipped == nil {
				out.PatchSkipped = map[string]int{}
			}
			if _, seen := out.PatchSkipped[name]; !seen {
				out.PatchSkipped[name] = files
			}
		}
		for name, e := range doc.Components {
			if have, ok := out.Components[name]; ok && (!have.Carried || e.Carried) {
				continue
			}
			out.Components[name] = e
		}
	}
	if len(out.Components) == 0 {
		out.Reason = firstNonEmpty(reasons...)
		if out.Reason == "" {
			out.Reason = "no component produced a measurement"
		}
	}
	out.Ruleset = ruleset.Agree(ids...)
	return out, nil
}

// snapshot is the fold d as the documents the lydite branch stores, dropping
// everything that says how an entry was arrived at in one run rather than what
// is true of the tree.
func snapshot(d contract.Measurements) gitstate.Snapshot {
	snap := gitstate.Snapshot{Coverage: gitstate.Baseline{}, CRAP: gitstate.CRAPBaseline{}}
	for name, e := range d.Components {
		snap.Coverage[name] = e.Entry
		if e.CRAP != nil {
			snap.CRAP[name] = *e.CRAP
		}
	}
	return snap
}

// measurementsFrom builds the document a run hands on: what it would record,
// what it actually measured, which entries it carried forward rather than
// measured, and what each was gated against.
func measurementsFrom(tree string, record, measured gitstate.Baseline, carried map[string]bool, scores gitstate.CRAPBaseline, functions map[string][]contract.CRAPFunction, baseline gitstate.Baseline, gated bool, parts []patchPart, tests map[string]contract.Counts) contract.Measurements {
	doc := contract.Measurements{Tree: tree, Gated: gated, Components: make(map[string]contract.ComponentMeasurement, len(record)), Tests: tests}
	patch := make(map[string]contract.PatchCount, len(parts))
	for _, p := range parts {
		patch[p.Name] = contract.PatchCount{Hit: p.Hit, Total: p.Total, Skipped: p.Skipped}
		if _, ok := record[p.Name]; !ok {
			if doc.PatchSkipped == nil {
				doc.PatchSkipped = map[string]int{}
			}
			doc.PatchSkipped[p.Name] = p.Skipped
		}
	}
	for name, e := range record {
		m := contract.ComponentMeasurement{Entry: e, Carried: carried[name]}
		if raw, ok := measured[name]; ok && raw.LineCount != e.LineCount {
			lines := raw.LineCount
			m.Unanchored = &lines
		}
		if p, ok := patch[name]; ok {
			m.Patch = &p
		}
		// Only a baseline the same instrument produced. `patch(repo)` is
		// composed straight from these counts, so an entry stored without
		// that check would have the fold compare across a change of
		// instrument — the comparison ADR 0025 exists to prevent, and one the
		// shard's own `patch(<name>)` row already refused.
		if b, ok := baseline[name]; ok && b.Measured() && b.Producer == e.Producer {
			m.Base = &b
		}
		if c, ok := scores[name]; ok {
			m.CRAP = &c
		}
		m.CRAPFunctions = functions[name]
		doc.Components[name] = m
	}
	return doc
}

// asMeasurement is one folded entry e as the value the composition reads: the
// counts the run measured, never the anchored ones it would record.
//
// A carried entry has no measurement of its own and contributes the baseline's
// counts, which is exactly what an unsharded run composes for it.
func asMeasurement(e contract.ComponentMeasurement, c component.Component) measurement {
	lines := e.LineCount
	if e.Unanchored != nil {
		lines = *e.Unanchored
	}
	return measurement{Name: c.Name, Dir: c.Dir, Lang: langOf(c), Lines: lines, Producer: e.Producer}
}

// patchPartOf is entry e's contribution to `patch(repo)`, and false when
// the change touched none of the component's measurable lines and no file in a
// coverage gap.
func patchPartOf(e contract.ComponentMeasurement, name string) (patchPart, bool) {
	if e.Patch == nil {
		return patchPart{}, false
	}
	var base contract.LineCount
	if e.Base != nil {
		base = e.Base.LineCount
	}
	return patchPart{Name: name, Hit: e.Patch.Hit, Total: e.Patch.Total, Skipped: e.Patch.Skipped, Base: base}, true
}
