package ledger

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"lydite/lydite/internal/contract"
)

// The read side of the ledger: what a reader derives from one branch's
// records, written once here so a reader in another language has an oracle to
// agree with. The writer reaches the same answers through the same functions —
// BranchState orders and replays with exactly what History does — so the two
// cannot disagree about what the history says.
//
// Every derived value carries integers, booleans and strings only. A ratio's
// float text differs between Go and JavaScript, so a percentage or a CRAP score
// is something a reader computes from the counts here, never something an
// expectation states.

// partitionFile matches a month's partition and its numbered parts, and nothing
// else under Dir — the daily projection lives in a subdirectory of its own.
var partitionFile = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}(\.[0-9]+)?\.ndjson$`)

// History is one branch's records, in order, and how many lines of the
// partitions could not be parsed.
type History struct {
	Branch string
	// Records is every entry and gap recorded for Branch, in the order
	// orderRecords defines.
	Records []contract.Record
	// Skipped is how many lines, across every partition and every branch,
	// would not parse. A line that does not parse names no branch, so it
	// cannot be attributed to one.
	Skipped int
}

// ReadHistory reads every partition under root and keeps branch's records.
//
// Every part of every month is read, whatever its number: a reader has no
// writer's reason to stop at a missing part, and a record it did not read is a
// record it would report as absent.
func ReadHistory(root, branch string) (History, error) {
	h := History{Branch: branch}
	entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(Dir)))
	if errors.Is(err, os.ErrNotExist) {
		return h, nil
	}
	if err != nil {
		return History{}, err
	}
	for _, e := range entries {
		if e.IsDir() || !partitionFile.MatchString(e.Name()) {
			continue
		}
		_, err := scanCounting(filepath.Join(root, filepath.FromSlash(Dir), e.Name()), func(rec contract.Record) bool {
			if rec.Branch == branch {
				h.Records = append(h.Records, rec)
			}
			return false
		}, &h.Skipped)
		if err != nil {
			return History{}, err
		}
	}
	orderRecords(h.Records)
	return h, nil
}

// orderRecords sorts records by their own timestamp, then by commit, then a
// gap ahead of the entry it sits beside.
//
// The timestamp and never the position in a file, because two recordings can
// land out of order. The commit breaks a tie at the same instant, so two
// commits recorded in the same nanosecond come out in one order wherever they
// are read. A gap names the very commit whose entry it sits beside and says
// the break lies before that entry, so it sorts first.
func orderRecords(recs []contract.Record) {
	sort.SliceStable(recs, func(i, j int) bool {
		a, b := recs[i], recs[j]
		if !a.At.Equal(b.At) {
			return a.At.Before(b.At)
		}
		if a.Commit != b.Commit {
			return a.Commit < b.Commit // [lydite:exclude_from_mutation][the guard above holds a.Commit != b.Commit, so < and <= agree on every input that reaches here]
		}
		return kindRank(a.Kind) < kindRank(b.Kind)
	})
}

func kindRank(k contract.Kind) int {
	if k == contract.KindGap {
		return 0
	}
	return 1
}

// replay applies the finding events of recs, already in order, and answers the
// fingerprints still open in each bucket, each with the event that opened it.
// A bucket whose every fingerprint has resolved is absent.
func replay(recs []contract.Record) map[FindingBucket]map[string]contract.FindingEvent {
	open := map[FindingBucket]map[string]contract.FindingEvent{}
	for _, rec := range recs {
		if rec.Kind != contract.KindEntry {
			continue
		}
		for _, ev := range rec.FindingEvents {
			bucket := FindingBucket{Gate: ev.Gate, Component: ev.Component}
			switch ev.Transition {
			case contract.FindingAppeared:
				if open[bucket] == nil {
					open[bucket] = map[string]contract.FindingEvent{}
				}
				open[bucket][ev.Fingerprint] = ev
			case contract.FindingResolved:
				delete(open[bucket], ev.Fingerprint)
				if len(open[bucket]) == 0 {
					delete(open, bucket)
				}
			}
		}
	}
	return open
}

// Break is a point in the history where records are missing.
type Break struct {
	// At and Commit are the record the break lies before.
	At     string `json:"at"`
	Commit string `json:"commit"`
	// Previous is the entry ordered before the break, and is empty when none
	// is.
	Previous string `json:"previous,omitempty"`
	// Recorded says a gap record names this break.
	Recorded bool `json:"recorded"`
	// Mismatch says the entry at Commit names a parent that is not Previous.
	Mismatch bool `json:"mismatch"`
	// Reason is the gap record's own explanation, empty when none was
	// recorded.
	Reason string `json:"reason,omitempty"`
}

// Breaks is every break in the history, in order.
//
// A break is a gap record, or an entry whose parent is not the previous
// entry's commit. The first record is never one: there is nothing before it to
// be missing. A gap and the entry beside it, naming one commit, are one break
// that is both recorded and a mismatch when both hold; a gap with no entry
// beside it, and an entry whose parent the history never recorded, are a break
// each.
func (h History) Breaks() []Break {
	var out []Break
	var previous string
	hasPrevious := false
	for i, rec := range h.Records {
		if i == 0 {
			if rec.Kind == contract.KindEntry {
				previous, hasPrevious = rec.Commit, true
			}
			continue
		}
		last := len(out) - 1
		joins := last >= 0 && out[last].Commit == rec.Commit && out[last].At == rec.At.Format(timeFormat)
		switch rec.Kind {
		case contract.KindGap:
			b := Break{At: rec.At.Format(timeFormat), Commit: rec.Commit, Previous: previous, Recorded: true}
			if rec.Gap != nil {
				b.Reason = rec.Gap.Reason
			}
			out = append(out, b)
		case contract.KindEntry:
			if hasPrevious && rec.Parent != previous {
				if joins {
					out[last].Mismatch = true
				} else {
					out = append(out, Break{At: rec.At.Format(timeFormat), Commit: rec.Commit, Previous: previous, Mismatch: true})
				}
			}
			previous, hasPrevious = rec.Commit, true
		}
	}
	return out
}

// timeFormat is how a derived value writes a record's timestamp: the format
// encoding/json writes the record's own `at` in, so a reader can carry the
// string it read across unchanged.
const timeFormat = time.RFC3339Nano

// OpenClaim is one fingerprint open at the end of the history, with what the
// event that opened it said about where it is.
type OpenClaim struct {
	Gate        string `json:"gate"`
	Component   string `json:"component,omitempty"`
	Fingerprint string `json:"fingerprint"`
	Path        string `json:"path"`
	Rule        string `json:"rule,omitempty"`
}

// OpenFindings is every fingerprint the history's finding events leave open,
// replayed in order, sorted by gate, component and fingerprint.
func (h History) OpenFindings() []OpenClaim {
	out := []OpenClaim{}
	for bucket, fps := range replay(h.Records) {
		for fp, ev := range fps {
			out = append(out, OpenClaim{Gate: bucket.Gate, Component: bucket.Component, Fingerprint: fp, Path: ev.Path, Rule: ev.Rule})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Gate != b.Gate {
			return a.Gate < b.Gate
		}
		if a.Component != b.Component {
			return a.Component < b.Component
		}
		return a.Fingerprint < b.Fingerprint // [lydite:exclude_from_mutation][a bucket and a fingerprint are map keys, so two claims never tie on all three fields and < and <= order the same]
	})
	return out
}

// Point is one entry's measurements in the series.
type Point struct {
	At     string `json:"at"`
	Commit string `json:"commit"`
	// Components holds every component the entry measured something for.
	Components map[string]PointComponent `json:"components,omitempty"`
	// RootFindings is the entry's root-scoped finding counts, by gate.
	RootFindings map[string]int `json:"root_findings,omitempty"`
}

// PointComponent is one component's metrics at one point.
//
// Each metric is absent when the entry did not measure it, never zero: a zero
// is a measurement. A mutation run's elapsed time and a gap's width are not
// here, because the wire omits them at zero and a reader cannot tell a zero
// from an absence. CRAP's worst score is not here because it is a float.
type PointComponent struct {
	Coverage  *contract.Lines  `json:"coverage,omitempty"`
	CRAPAbove *int             `json:"crap_above,omitempty"`
	Tests     *contract.Counts `json:"tests,omitempty"`
	Mutation  *MutationCounts  `json:"mutation,omitempty"`
	// Findings is each scanner gate's count; a gate that did not run is not
	// a key.
	Findings map[string]int `json:"findings,omitempty"`
}

// MutationCounts is a mutation run's six outcomes.
type MutationCounts struct {
	Killed       int `json:"killed"`
	TimedOut     int `json:"timed_out"`
	OutOfMemory  int `json:"out_of_memory"`
	Survived     int `json:"survived"`
	Unviable     int `json:"unviable"`
	Acknowledged int `json:"acknowledged"`
}

// Series is one point per entry, in order. A gap measured nothing, so it is
// not a point; Breaks is where a reader finds it.
func (h History) Series() []Point {
	out := []Point{}
	for _, rec := range h.Records {
		if rec.Kind != contract.KindEntry {
			continue
		}
		p := Point{At: rec.At.Format(timeFormat), Commit: rec.Commit}
		if len(rec.RootFindings) > 0 {
			p.RootFindings = rec.RootFindings
		}
		for name, c := range rec.Components {
			pc := PointComponent{Coverage: c.Coverage, Tests: c.Tests}
			if c.CRAP != nil {
				above := c.CRAP.Above
				pc.CRAPAbove = &above
			}
			if c.Mutation != nil {
				m := c.Mutation
				pc.Mutation = &MutationCounts{
					Killed: m.Killed, TimedOut: m.TimedOut, OutOfMemory: m.OutOfMemory,
					Survived: m.Survived, Unviable: m.Unviable, Acknowledged: m.Acknowledged,
				}
			}
			if len(c.Findings) > 0 {
				pc.Findings = c.Findings
			}
			if pc.Coverage == nil && pc.CRAPAbove == nil && pc.Tests == nil && pc.Mutation == nil && pc.Findings == nil {
				continue
			}
			if p.Components == nil {
				p.Components = map[string]PointComponent{}
			}
			p.Components[name] = pc
		}
		out = append(out, p)
	}
	return out
}

// Side is one side of a comparison: whether it was measured, and its counts.
// The counts are zero when Present is false, and mean nothing then.
type Side[T any] struct {
	Present bool `json:"present"`
	Counts  T    `json:"counts"`
}

// Pair is a recorded base beside a run.
type Pair[T any] struct {
	Base Side[T] `json:"base"`
	Run  Side[T] `json:"run"`
}

// CRAPCount is how many functions sit above the CRAP threshold.
type CRAPCount struct {
	Above int `json:"above"`
}

// Comparison is one component's run measured against a recorded base.
type Comparison struct {
	Coverage Pair[contract.Lines]  `json:"coverage"`
	CRAP     Pair[CRAPCount]       `json:"crap"`
	Tests    Pair[contract.Counts] `json:"tests"`
}

// AgainstBase compares a run's measurements with a recorded entry, for every
// component either names.
//
// The run's side is what a recording of it would hold: coverage is the
// unanchored count when the run anchored a dip, and present only when the
// report counted a line; CRAP is present when the run scored the component;
// tests when its suite reported counts.
func AgainstBase(run contract.Measurements, base contract.Record) map[string]Comparison {
	out := map[string]Comparison{}
	for name, m := range run.Components {
		c := out[name]
		lines := m.LineCount
		if m.Unanchored != nil {
			lines = *m.Unanchored
		}
		if lines.Measured() {
			c.Coverage.Run = Side[contract.Lines]{Present: true, Counts: contract.Lines(lines)}
		}
		if m.CRAP != nil {
			c.CRAP.Run = Side[CRAPCount]{Present: true, Counts: CRAPCount{Above: m.CRAP.Above}}
		}
		out[name] = c
	}
	for name, counts := range run.Tests {
		c := out[name]
		c.Tests.Run = Side[contract.Counts]{Present: true, Counts: counts}
		out[name] = c
	}
	for name, b := range base.Components {
		c := out[name]
		if b.Coverage != nil {
			c.Coverage.Base = Side[contract.Lines]{Present: true, Counts: *b.Coverage}
		}
		if b.CRAP != nil {
			c.CRAP.Base = Side[CRAPCount]{Present: true, Counts: CRAPCount{Above: b.CRAP.Above}}
		}
		if b.Tests != nil {
			c.Tests.Base = Side[contract.Counts]{Present: true, Counts: *b.Tests}
		}
		out[name] = c
	}
	return out
}
