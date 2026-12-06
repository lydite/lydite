package ledger_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/ledger"
)

// writePartition writes recs verbatim, in the order given, as one partition
// file, followed by any raw lines — so a test controls file order and can
// place a line no writer would produce.
func writePartition(t *testing.T, root, name string, recs []contract.Record, raw ...string) {
	t.Helper()
	var b strings.Builder
	for _, rec := range recs {
		line, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	for _, line := range raw {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	path := filepath.Join(root, "history", "v1", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readHistory(t *testing.T, root, branch string) ledger.History {
	t.Helper()
	h, err := ledger.ReadHistory(root, branch)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func commits(points []ledger.Point) []string {
	out := make([]string, len(points))
	for i, p := range points {
		out[i] = p.Commit
	}
	return out
}

func gapRecord(at time.Time, commit, from, reason string) contract.Record {
	return contract.Record{
		Kind: contract.KindGap, At: at, Commit: commit, Branch: "main",
		Gap: &contract.Gap{From: from, Reason: reason},
	}
}

func TestDerivations(t *testing.T) {
	base := time.Date(2026, time.September, 1, 9, 0, 0, 0, time.UTC)
	gapReason := "3 commits between the previous recording and this one were never recorded"
	gapOnlyReason := "no earlier recording within the lookback window, so the width of the break is unknown"

	tests := []struct {
		name string
		// golden names a scenario under testdata/golden; empty builds one.
		golden string
		build  func(t *testing.T, root string)
		branch string

		series  []string
		breaks  []ledger.Break
		open    []string
		skipped int
	}{
		{
			name:   "out-of-order timestamps are read in time order",
			golden: "out-of-order-resolve",
			branch: "main",
			series: []string{sha(1), sha(2), sha(3)},
			open:   []string{fingerprint(2)},
		},
		{
			name: "sub-second order wins over file order",
			build: func(t *testing.T, root string) {
				writePartition(t, root, "2026-09.ndjson", []contract.Record{
					entry(base.Add(900*time.Millisecond), sha(3), sha(2), "main", 730, event(contract.FindingResolved, 1)),
					entry(base.Add(100*time.Millisecond), sha(1), sha(0), "main", 710, event(contract.FindingAppeared, 1)),
					entry(base.Add(500*time.Millisecond), sha(2), sha(1), "main", 720),
				})
			},
			branch: "main",
			series: []string{sha(1), sha(2), sha(3)},
			open:   []string{},
		},
		{
			name: "records at one instant are ordered by commit",
			build: func(t *testing.T, root string) {
				// sha(1) sorts before sha(2) as a string, so it is first
				// whatever the file says.
				writePartition(t, root, "2026-09.ndjson", []contract.Record{
					entry(base, sha(2), sha(1), "main", 720),
					entry(base, sha(1), sha(0), "main", 710),
				})
			},
			branch: "main",
			series: []string{sha(1), sha(2)},
		},
		{
			name:   "a rolled partition is read across its parts",
			golden: "rolled-partition",
			branch: "main",
			series: []string{sha(1), sha(2), sha(3)},
		},
		{
			name:   "a gap beside its entry and a gap-only day",
			golden: "gap-and-gap-only-day",
			branch: "main",
			series: []string{sha(1), sha(5), sha(7)},
			breaks: []ledger.Break{
				{At: "2026-09-02T09:00:00Z", Commit: sha(5), Previous: sha(1), Recorded: true, Mismatch: true, Reason: gapReason},
				{At: "2026-09-03T09:00:00Z", Commit: sha(6), Previous: sha(5), Recorded: true, Reason: gapOnlyReason},
				{At: "2026-09-04T09:00:00Z", Commit: sha(7), Previous: sha(5), Mismatch: true},
			},
		},
		{
			name: "a parent mismatch with no gap record is a break",
			build: func(t *testing.T, root string) {
				appendAll(t, root,
					entry(day(time.September, 1, 9), sha(1), sha(0), "main", 700),
					entry(day(time.September, 2, 9), sha(2), sha(1), "main", 710),
					entry(day(time.September, 3, 9), sha(4), sha(3), "main", 720),
				)
			},
			branch: "main",
			series: []string{sha(1), sha(2), sha(4)},
			breaks: []ledger.Break{
				{At: "2026-09-03T09:00:00Z", Commit: sha(4), Previous: sha(2), Mismatch: true},
			},
		},
		{
			name: "the first record is never a break",
			build: func(t *testing.T, root string) {
				writePartition(t, root, "2026-09.ndjson", []contract.Record{
					gapRecord(day(time.September, 1, 9), sha(1), "", gapOnlyReason),
					entry(day(time.September, 1, 9), sha(1), sha(0), "main", 700),
					entry(day(time.September, 2, 9), sha(2), sha(1), "main", 710),
				})
			},
			branch: "main",
			series: []string{sha(1), sha(2)},
		},
		{
			name:    "a garbage line is skipped and counted",
			golden:  "unparseable-line",
			branch:  "main",
			series:  []string{sha(1), sha(2)},
			skipped: 1,
		},
		{
			name: "garbage lines are counted across every part",
			build: func(t *testing.T, root string) {
				writePartition(t, root, "2026-09.ndjson",
					[]contract.Record{entry(day(time.September, 1, 9), sha(1), sha(0), "main", 700)},
					"not json", `{"kind":"entry","at":"yesterday"}`)
				writePartition(t, root, "2026-09.1.ndjson",
					[]contract.Record{entry(day(time.September, 2, 9), sha(2), sha(1), "main", 710)},
					"{")
			},
			branch:  "main",
			series:  []string{sha(1), sha(2)},
			skipped: 3,
		},
		{
			name:   "another branch's records are not this branch's",
			golden: "release-branch",
			branch: "release/1.x",
			series: []string{sha(1), sha(3)},
			open:   []string{fingerprint(1)},
		},
		{
			name:   "no history is an empty answer",
			build:  func(t *testing.T, root string) {},
			branch: "main",
			series: []string{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(goldenDir, tc.golden)
			if tc.golden == "" {
				root = t.TempDir()
				tc.build(t, root)
			}
			h := readHistory(t, root, tc.branch)

			if got := commits(h.Series()); !reflect.DeepEqual(got, tc.series) {
				t.Errorf("series commits = %v, want %v", got, tc.series)
			}
			if got := h.Breaks(); !reflect.DeepEqual(got, tc.breaks) {
				t.Errorf("breaks = %+v, want %+v", got, tc.breaks)
			}
			if tc.open != nil {
				var got []string
				for _, c := range h.OpenFindings() {
					got = append(got, c.Fingerprint)
				}
				if got == nil {
					got = []string{}
				}
				if !reflect.DeepEqual(got, tc.open) {
					t.Errorf("open = %v, want %v", got, tc.open)
				}
			}
			if h.Skipped != tc.skipped {
				t.Errorf("skipped = %d, want %d", h.Skipped, tc.skipped)
			}
		})
	}
}

// TestRolledPartitionReplaysAcrossParts reads the resolutions in the second
// part against the appearances in the first.
func TestRolledPartitionReplaysAcrossParts(t *testing.T) {
	h := readHistory(t, filepath.Join(goldenDir, "rolled-partition"), "main")
	open := map[string]bool{}
	for _, c := range h.OpenFindings() {
		open[c.Fingerprint] = true
	}
	if open[fingerprint(0)] || open[fingerprint(299)] {
		t.Error("a fingerprint the second part resolved is still open")
	}
	if !open[fingerprint(300)] {
		t.Error("a fingerprint the first part opened and nothing resolved is not open")
	}
}

// TestBranchStateAgreesWithHistory holds the writer's answer to the reader's:
// the open set replayed for the next commit is History.OpenFindings, and the
// previous entry is the one History.Breaks compares the next parent against.
func TestBranchStateAgreesWithHistory(t *testing.T) {
	base := time.Date(2026, time.September, 1, 9, 0, 0, 0, time.UTC)
	root := t.TempDir()
	writePartition(t, root, "2026-09.ndjson", []contract.Record{
		entry(base.Add(3*time.Second), sha(4), sha(3), "main", 740, event(contract.FindingResolved, 1)),
		entry(base, sha(1), sha(0), "main", 710, event(contract.FindingAppeared, 1), event(contract.FindingAppeared, 2)),
		entry(base.Add(time.Second+500*time.Millisecond), sha(3), sha(2), "main", 730, event(contract.FindingAppeared, 3)),
		entry(base.Add(time.Second+500*time.Millisecond), sha(2), sha(1), "main", 720),
	})
	h := readHistory(t, root, "main")

	open, previous, ok := ledger.BranchState(root, "main", base.Add(time.Hour))
	if !ok {
		t.Fatal("BranchState found no previous entry")
	}
	series := h.Series()
	if last := series[len(series)-1].Commit; previous.Commit != last {
		t.Errorf("BranchState previous = %s, History's last entry = %s", previous.Commit, last)
	}
	want := map[ledger.FindingBucket]map[string]bool{}
	for _, c := range h.OpenFindings() {
		b := ledger.FindingBucket{Gate: c.Gate, Component: c.Component}
		if want[b] == nil {
			want[b] = map[string]bool{}
		}
		want[b][c.Fingerprint] = true
	}
	if !reflect.DeepEqual(open, want) {
		t.Errorf("BranchState open = %v, History.OpenFindings = %v", open, want)
	}

	// At one instant, the writer's previous is the last in History's order.
	_, previous, _ = ledger.BranchState(root, "main", base.Add(2*time.Second))
	if want := commits(series)[2]; previous.Commit != want {
		t.Errorf("BranchState previous at a tie = %s, want %s", previous.Commit, want)
	}
}

// TestSeriesAbsentIsNotZero pins the series on the wire: a measured zero is
// written, an unmeasured metric is not, and neither a mutation run's elapsed
// time nor CRAP's worst score appears.
func TestSeriesAbsentIsNotZero(t *testing.T) {
	root := t.TempDir()
	writePartition(t, root, "2026-09.ndjson", []contract.Record{{
		Kind: contract.KindEntry, At: time.Date(2026, time.September, 1, 9, 0, 0, 123456789, time.UTC),
		Commit: sha(1), Parent: sha(0), Branch: "main",
		Components: map[string]contract.Component{
			"api": {
				CRAP:     &contract.CRAP{Above: 0, Worst: 12.5},
				Findings: map[string]int{"gosec": 0},
				Mutation: &contract.Mutation{Killed: 4, Survived: 0, ElapsedSeconds: 61.25},
				Producer: "go-test",
			},
			"docs": {Producer: "vitest"},
			"web":  {Coverage: &contract.Lines{Covered: 0, Total: 10}, Tests: &contract.Counts{}},
		},
		RootFindings: map[string]int{"semgrep": 0},
	}})
	got, err := json.Marshal(readHistory(t, root, "main").Series())
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"at":"2026-09-01T09:00:00.123456789Z","commit":"` + sha(1) + `",` +
		`"components":{` +
		`"api":{"crap_above":0,"mutation":{"killed":4,"timed_out":0,"out_of_memory":0,"survived":0,"unviable":0,"acknowledged":0},"findings":{"gosec":0}},` +
		`"web":{"coverage":{"covered":0,"total":10},"tests":{"total":0,"failed":0,"skipped":0}}},` +
		`"root_findings":{"semgrep":0}}]`
	if string(got) != want {
		t.Errorf("series =\n%s\nwant\n%s", got, want)
	}
}

func TestAgainstBase(t *testing.T) {
	lines := func(covered, total int) ledger.Side[contract.Lines] {
		return ledger.Side[contract.Lines]{Present: true, Counts: contract.Lines{Covered: covered, Total: total}}
	}
	crap := func(above int) ledger.Side[ledger.CRAPCount] {
		return ledger.Side[ledger.CRAPCount]{Present: true, Counts: ledger.CRAPCount{Above: above}}
	}
	tests := func(total, failed, skipped int) ledger.Side[contract.Counts] {
		return ledger.Side[contract.Counts]{Present: true, Counts: contract.Counts{Total: total, Failed: failed, Skipped: skipped}}
	}
	measurement := func(covered, total int) contract.ComponentMeasurement {
		return contract.ComponentMeasurement{Entry: contract.Entry{LineCount: contract.LineCount{Covered: covered, Total: total}}}
	}

	cases := []struct {
		name string
		run  contract.Measurements
		base contract.Record
		want map[string]ledger.Comparison
	}{
		{
			name: "both sides measured",
			run: contract.Measurements{
				Components: map[string]contract.ComponentMeasurement{"api": func() contract.ComponentMeasurement {
					m := measurement(80, 100)
					m.CRAP = &contract.CRAPEntry{Above: 1, Worst: 40}
					return m
				}()},
				Tests: map[string]contract.Counts{"api": {Total: 12, Failed: 1}},
			},
			base: contract.Record{Components: map[string]contract.Component{"api": {
				Coverage: &contract.Lines{Covered: 70, Total: 90},
				CRAP:     &contract.CRAP{Above: 2, Worst: 50},
				Tests:    &contract.Counts{Total: 10, Skipped: 2},
			}}},
			want: map[string]ledger.Comparison{"api": {
				Coverage: ledger.Pair[contract.Lines]{Base: lines(70, 90), Run: lines(80, 100)},
				CRAP:     ledger.Pair[ledger.CRAPCount]{Base: crap(2), Run: crap(1)},
				Tests:    ledger.Pair[contract.Counts]{Base: tests(10, 0, 2), Run: tests(12, 1, 0)},
			}},
		},
		{
			name: "a component in either side alone",
			run: contract.Measurements{
				Components: map[string]contract.ComponentMeasurement{"new": measurement(5, 10)},
			},
			base: contract.Record{Components: map[string]contract.Component{"gone": {
				Tests: &contract.Counts{Total: 3},
			}}},
			want: map[string]ledger.Comparison{
				"new":  {Coverage: ledger.Pair[contract.Lines]{Run: lines(5, 10)}},
				"gone": {Tests: ledger.Pair[contract.Counts]{Base: tests(3, 0, 0)}},
			},
		},
		{
			name: "an anchored dip compares the unanchored counts",
			run: contract.Measurements{
				Components: map[string]contract.ComponentMeasurement{"api": func() contract.ComponentMeasurement {
					m := measurement(80, 100)
					m.Unanchored = &contract.LineCount{Covered: 79, Total: 100}
					return m
				}()},
			},
			want: map[string]ledger.Comparison{"api": {
				Coverage: ledger.Pair[contract.Lines]{Run: lines(79, 100)},
			}},
		},
		{
			name: "a report with no line is unmeasured, and a measured zero is present",
			run: contract.Measurements{
				Components: map[string]contract.ComponentMeasurement{"api": measurement(0, 0)},
				Tests:      map[string]contract.Counts{"api": {}},
			},
			base: contract.Record{Components: map[string]contract.Component{"api": {
				Coverage: &contract.Lines{Covered: 0, Total: 4},
				CRAP:     &contract.CRAP{Above: 0},
			}}},
			want: map[string]ledger.Comparison{"api": {
				Coverage: ledger.Pair[contract.Lines]{Base: lines(0, 4)},
				CRAP:     ledger.Pair[ledger.CRAPCount]{Base: crap(0)},
				Tests:    ledger.Pair[contract.Counts]{Run: tests(0, 0, 0)},
			}},
		},
		{
			name: "nothing on either side",
			want: map[string]ledger.Comparison{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ledger.AgainstBase(tc.run, tc.base); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("AgainstBase = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestRecordsTiedOnEveryKeyKeepFileOrder pins the order of records that agree on
// timestamp, commit and kind: they stay as written, so two readers of the same
// partition list them in the same order.
func TestRecordsTiedOnEveryKeyKeepFileOrder(t *testing.T) {
	at := time.Date(2026, time.September, 1, 9, 0, 0, 0, time.UTC)
	root := t.TempDir()
	writePartition(t, root, "2026-09.ndjson", []contract.Record{
		entry(at, sha(1), sha(10), "main", 730),
		entry(at, sha(1), sha(11), "main", 730),
	})
	got := readHistory(t, root, "main").Records
	if len(got) != 2 || got[0].Parent != sha(10) || got[1].Parent != sha(11) {
		t.Errorf("records = %+v, want the two tied records in file order", got)
	}
}

// TestSeriesLeavesAnEmptyCountMapAbsent pins that a record carrying an empty
// count map measured nothing there: the point has no such key, and a component
// with nothing else measured has no entry.
func TestSeriesLeavesAnEmptyCountMapAbsent(t *testing.T) {
	h := ledger.History{Branch: "main", Records: []contract.Record{{
		Kind: contract.KindEntry, At: time.Date(2026, time.September, 1, 9, 0, 0, 0, time.UTC),
		Commit: sha(1), Parent: sha(0), Branch: "main",
		Components:   map[string]contract.Component{"api": {Findings: map[string]int{}}},
		RootFindings: map[string]int{},
	}}}
	got := h.Series()
	if len(got) != 1 {
		t.Fatalf("series has %d points, want 1", len(got))
	}
	if got[0].RootFindings != nil {
		t.Errorf("root findings = %v, want absent", got[0].RootFindings)
	}
	if got[0].Components != nil {
		t.Errorf("components = %v, want none", got[0].Components)
	}
}
