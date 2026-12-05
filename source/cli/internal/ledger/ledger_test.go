package ledger

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lydite/lydite/internal/contract"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t.UTC()
}

func entry(commit, parent, branch, when string) contract.Record {
	return contract.Record{
		Kind: contract.KindEntry, At: at(when), Commit: commit, Parent: parent, Branch: branch,
		Components: map[string]contract.Component{"cli": {Coverage: &contract.Lines{Covered: 8, Total: 10}}},
	}
}

// lines reads a partition back as the records it holds, so an assertion is
// about the file on the branch rather than about what Append returned.
func lines(t *testing.T, root, path string) []contract.Record {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	var recs []contract.Record
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var rec contract.Record
		// Skipped rather than fatal, the way the package itself reads a
		// partition: a test that plants an unreadable line is asserting the
		// append beneath it, not the helper's own parser.
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		recs = append(recs, rec)
	}
	return recs
}

// The partition is named by the COMMIT's date, never by the clock at append
// time. A CI job that runs hours late — or a re-run days later — must land in
// the file the first attempt would have used, or the deduplication below looks
// in the wrong month and writes the record twice.
func TestARecordLandsInTheMonthItsCommitBelongsTo(t *testing.T) {
	root := t.TempDir()
	if _, _, err := Append(root, []contract.Record{entry("a", "", "main", "2026-03-15T10:00:00Z")}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	recs := lines(t, root, "history/v1/2026-03.ndjson")
	if len(recs) != 1 || recs[0].Commit != "a" {
		t.Fatalf("2026-03.ndjson = %+v, want the one record for commit a", recs)
	}
}

// A repeated recording leaves one line. A retried push, a re-run workflow and
// a second `record` invocation all describe the same commit, and a ledger that
// double-counted them would show a day with twice the recordings it had.
func TestARecordAlreadyPresentIsNotAppendedAgain(t *testing.T) {
	root := t.TempDir()
	rec := entry("a", "", "main", "2026-03-15T10:00:00Z")
	for range 3 {
		if _, _, err := Append(root, []contract.Record{rec}); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	if got := lines(t, root, "history/v1/2026-03.ndjson"); len(got) != 1 {
		t.Errorf("the partition holds %d records, want 1", len(got))
	}
	rollup := readRollupOrFail(t, root, "history/v1/daily/main/2026.ndjson")
	if len(rollup) != 1 || rollup[0].Entries != 1 {
		t.Errorf("the projection = %+v, want one row counting one entry", rollup)
	}
}

// A gap and an entry for the same commit are two different records, so the
// deduplication must separate them by kind: the gap the next successful append
// writes always names the very commit whose entry sits beside it.
func TestAGapAndAnEntryForOneCommitAreBothKept(t *testing.T) {
	root := t.TempDir()
	gap := contract.Record{Kind: contract.KindGap, At: at("2026-03-15T10:00:00Z"), Commit: "b", Branch: "main",
		Gap: &contract.Gap{From: "a", Missing: 2, Reason: "two were never recorded"}}
	if _, _, err := Append(root, []contract.Record{gap, entry("b", "x", "main", "2026-03-15T10:00:00Z")}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	recs := lines(t, root, "history/v1/2026-03.ndjson")
	if len(recs) != 2 || recs[0].Kind != contract.KindGap || recs[1].Kind != contract.KindEntry {
		t.Fatalf("the partition = %+v, want the gap then the entry", recs)
	}
	if recs[0].Gap == nil || recs[0].Gap.Missing != 2 {
		t.Errorf("the gap record = %+v, want it to carry its width", recs[0].Gap)
	}
}

// The month is the partition ADR 0009 chose and a busier repository grows
// parts within it rather than a finer granularity, so that every file stays
// independently fetchable under the Contents API's 1 MB cap.
func TestAFullMonthRollsToTheNextPart(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "history", "v1", "2026-03.ndjson")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	// Just under the cap, so the next record cannot fit.
	filler := strings.Repeat("{}\n", (maxPartitionBytes-10)/3)
	if err := os.WriteFile(path, []byte(filler), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Append(root, []contract.Record{entry("a", "", "main", "2026-03-15T10:00:00Z")}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if recs := lines(t, root, "history/v1/2026-03.1.ndjson"); len(recs) != 1 || recs[0].Commit != "a" {
		t.Fatalf("2026-03.1.ndjson = %+v, want the record that did not fit", recs)
	}
	// Rolled BEFORE the write, never after: a part that goes over the cap and
	// is only rolled next time is a file the Contents API refuses to serve for
	// as long as it is the newest one.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > maxPartitionBytes {
		t.Errorf("the first part is %d bytes, over the %d cap", info.Size(), maxPartitionBytes)
	}
}

func TestARecordIsFoundInALaterPartOfTheSameMonth(t *testing.T) {
	root := t.TempDir()
	write(t, root, "history/v1/2026-03.ndjson", "{}\n")
	rec := entry("a", "", "main", "2026-03-15T10:00:00Z")
	line, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "history/v1/2026-03.1.ndjson", string(line)+"\n")
	if _, _, err := Append(root, []contract.Record{rec}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if got := lines(t, root, "history/v1/2026-03.1.ndjson"); len(got) != 1 {
		t.Errorf("the record was appended again into part 1: %+v", got)
	}
}

// The projection is what the dashboard reads instead of walking every
// partition, so a day's row must be the state at the end of that day and must
// say how many records it is standing in for.
func TestTheProjectionKeepsTheLastRecordOfEachDay(t *testing.T) {
	root := t.TempDir()
	morning := entry("a", "", "main", "2026-03-15T08:00:00Z")
	morning.RootFindings = map[string]int{"semgrep": 5}
	evening := entry("b", "a", "main", "2026-03-15T20:00:00Z")
	evening.Components = map[string]contract.Component{"cli": {Coverage: &contract.Lines{Covered: 9, Total: 10}}}
	evening.RootFindings = map[string]int{"semgrep": 2}
	next := entry("c", "b", "main", "2026-03-16T09:00:00Z")
	if _, _, err := Append(root, []contract.Record{morning, evening, next}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	rows := readRollupOrFail(t, root, "history/v1/daily/main/2026.ndjson")
	if len(rows) != 2 {
		t.Fatalf("the projection has %d rows, want one per day", len(rows))
	}
	if rows[0].Day != "2026-03-15" || rows[0].Commit != "b" || rows[0].Entries != 2 {
		t.Errorf("the first day = %+v, want the evening record and a count of 2", rows[0])
	}
	if rows[0].Components["cli"].Coverage.Covered != 9 {
		t.Errorf("the first day kept %+v, want the evening record's coverage", rows[0].Components["cli"].Coverage)
	}
	// The root-scoped counts travel with the components, because they are
	// what the dashboard reads and a scalar the rollup drops is one no chart
	// can draw without walking every partition.
	if got := rows[0].RootFindings["semgrep"]; got != 2 {
		t.Errorf("the first day kept semgrep = %d, want the evening record's 2", got)
	}
}

// A recording that arrives out of order must not overwrite a newer one with an
// older commit's numbers: the row says what the repository looked like when
// the day ended, and the order records are written in is the order jobs
// happened to finish.
func TestALaterRecordIsNotOverwrittenByAnEarlierOne(t *testing.T) {
	root := t.TempDir()
	later := entry("b", "a", "main", "2026-03-15T20:00:00Z")
	later.RootFindings = map[string]int{"semgrep": 2}
	earlier := entry("a", "", "main", "2026-03-15T08:00:00Z")
	earlier.RootFindings = map[string]int{"semgrep": 5}
	if _, _, err := Append(root, []contract.Record{later}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if _, _, err := Append(root, []contract.Record{earlier}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	rows := readRollupOrFail(t, root, "history/v1/daily/main/2026.ndjson")
	if len(rows) != 1 || rows[0].Commit != "b" {
		t.Fatalf("the day's row = %+v, want the later commit b", rows)
	}
	if rows[0].Entries != 2 {
		t.Errorf("the day counted %d entries, want both", rows[0].Entries)
	}
	// Every field the row carries, and not only the commit it is named by: a
	// scalar written outside the ordering check is one an out-of-order job
	// overwrites with an older commit's number while the name stays right.
	if got := rows[0].RootFindings["semgrep"]; got != 2 {
		t.Errorf("the day's row kept semgrep = %d, want the later record's 2", got)
	}
}

// A gap is counted separately from an entry, so a downsampled row still says a
// break happened inside the day it summarises.
func TestTheProjectionCountsGapsApartFromEntries(t *testing.T) {
	root := t.TempDir()
	gap := contract.Record{Kind: contract.KindGap, At: at("2026-03-15T10:00:00Z"), Commit: "b", Branch: "main",
		Gap: &contract.Gap{From: "a", Reason: "unknown"}}
	if _, _, err := Append(root, []contract.Record{gap, entry("b", "x", "main", "2026-03-15T10:00:00Z")}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	rows := readRollupOrFail(t, root, "history/v1/daily/main/2026.ndjson")
	if len(rows) != 1 || rows[0].Entries != 1 || rows[0].Gaps != 1 {
		t.Fatalf("the day's row = %+v, want one entry and one gap", rows)
	}
}

// Each branch is its own line, so two branches recording on one day are two
// rows and neither hides the other.
// Each branch gets its own projection file. History is per branch, so a chart
// reads exactly the branch it is drawing — and a shared file would walk
// towards the same 1 MB cap the partitions have a roll rule for, since a day's
// row carries a scalar per component.
func TestTheProjectionKeepsABranchPerFile(t *testing.T) {
	root := t.TempDir()
	if _, _, err := Append(root, []contract.Record{
		entry("a", "", "main", "2026-03-15T08:00:00Z"),
		entry("b", "", "release/1.x", "2026-03-15T09:00:00Z"),
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	for _, tc := range []struct{ file, branch, commit string }{
		{"history/v1/daily/main/2026.ndjson", "main", "a"},
		{"history/v1/daily/release/1.x/2026.ndjson", "release/1.x", "b"},
	} {
		rows := readRollupOrFail(t, root, tc.file)
		if len(rows) != 1 || rows[0].Branch != tc.branch || rows[0].Commit != tc.commit {
			t.Errorf("%s = %+v, want the one row for %s", tc.file, rows, tc.branch)
		}
	}
}

func TestLatestIsTheNewestEntryForOneBranch(t *testing.T) {
	root := t.TempDir()
	if _, _, err := Append(root, []contract.Record{
		entry("a", "", "main", "2026-03-15T08:00:00Z"),
		entry("b", "a", "main", "2026-03-15T20:00:00Z"),
		entry("z", "", "release", "2026-03-16T09:00:00Z"),
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	got, ok := Latest(root, "main", at("2026-03-31T00:00:00Z"))
	if !ok || got.Commit != "b" {
		t.Errorf("Latest = %+v (%v), want commit b", got, ok)
	}
	// Another branch's records are not this branch's history: reading them
	// would make a gap appear whenever two branches recorded in turn.
	if got, ok := Latest(root, "unrecorded", at("2026-03-31T00:00:00Z")); ok {
		t.Errorf("Latest for a branch with no records = %+v, want a miss", got)
	}
}

// A branch that was quiet for a few months still has a history, and the
// previous record is what a gap is measured from — so the lookback has to
// cross the month boundary rather than treating the empty partition as the
// start of the line.
func TestLatestLooksBackIntoEarlierMonths(t *testing.T) {
	root := t.TempDir()
	if _, _, err := Append(root, []contract.Record{entry("a", "", "main", "2026-01-04T08:00:00Z")}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	got, ok := Latest(root, "main", at("2026-03-15T10:00:00Z"))
	if !ok || got.Commit != "a" {
		t.Errorf("Latest = %+v (%v), want the record from two months earlier", got, ok)
	}
}

// A gap record is not an entry, so it must never be mistaken for the commit
// the branch was last recorded at — a gap names the commit that DISCOVERED the
// break, and treating it as the previous record would make the next append see
// a contiguous chain that is not there.
func TestLatestIgnoresGapRecords(t *testing.T) {
	root := t.TempDir()
	if _, _, err := Append(root, []contract.Record{
		entry("a", "", "main", "2026-03-15T08:00:00Z"),
		{Kind: contract.KindGap, At: at("2026-03-15T20:00:00Z"), Commit: "c", Branch: "main", Gap: &contract.Gap{Reason: "unknown"}},
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	got, ok := Latest(root, "main", at("2026-03-31T00:00:00Z"))
	if !ok || got.Commit != "a" {
		t.Errorf("Latest = %+v (%v), want the entry a rather than the gap", got, ok)
	}
}

// A partition is append-only and nothing rewrites it, so a line this version
// cannot parse is one a future version wrote or one somebody hand-edited.
// Refusing the file over it would stop every later append to that month —
// permanently, and for a much larger span than the one line.
func TestALineThatWillNotParseDoesNotStopTheMonth(t *testing.T) {
	root := t.TempDir()
	write(t, root, "history/v1/2026-03.ndjson", "{\"kind\":\"entry\",\"at\":\"nonsense\"}\nnot json at all\n")
	if _, _, err := Append(root, []contract.Record{entry("a", "", "main", "2026-03-15T10:00:00Z")}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	recs := lines(t, root, "history/v1/2026-03.ndjson")
	if len(recs) != 1 || recs[0].Commit != "a" {
		t.Fatalf("the partition parsed back as %+v, want the appended record beneath the unreadable lines", recs)
	}
}

// A record naming no commit could never be found again — not by the
// deduplication, not by a gap check, not by a reader — so it is refused rather
// than written where nothing can act on it.
func TestARecordWithNoIdentityIsRefused(t *testing.T) {
	root := t.TempDir()
	for _, rec := range []contract.Record{
		{Kind: contract.KindEntry, At: at("2026-03-15T10:00:00Z"), Branch: "main"},
		{Kind: contract.KindEntry, At: at("2026-03-15T10:00:00Z"), Commit: "a"},
	} {
		if _, _, err := Append(root, []contract.Record{rec}); err == nil {
			t.Errorf("Append accepted %+v", rec)
		}
	}
}

// Append names the files it wrote so the caller stages exactly those, and a
// caller that staged a path Append did not touch would commit whatever else
// the worktree happened to hold.
func TestAppendNamesEveryFileItWrote(t *testing.T) {
	root := t.TempDir()
	written, _, err := Append(root, []contract.Record{entry("a", "", "main", "2026-03-15T10:00:00Z")})
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	want := []string{"history/v1/2026-03.ndjson", "history/v1/daily/main/2026.ndjson"}
	if len(written) != len(want) {
		t.Fatalf("Append wrote %v, want %v", written, want)
	}
	for i, path := range want {
		if written[i] != path {
			t.Errorf("Append wrote %v, want %v", written, want)
			break
		}
	}
}

// Every scalar is optional and absent is not zero: a component with no
// function above the CRAP threshold records zero, and one lydite scores none
// of records nothing, and a series that read the second as the first would
// draw a clean line through a metric nobody measured.
func TestAnAbsentScalarIsNotAZeroOne(t *testing.T) {
	root := t.TempDir()
	rec := entry("a", "", "main", "2026-03-15T10:00:00Z")
	rec.Components = map[string]contract.Component{
		"scored":   {CRAP: &contract.CRAP{Above: 0, Worst: 12.5}},
		"unscored": {Tests: &contract.Counts{Total: 4}},
	}
	if _, _, err := Append(root, []contract.Record{rec}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	got := lines(t, root, "history/v1/2026-03.ndjson")[0]
	if c := got.Components["scored"]; c.CRAP == nil || c.CRAP.Above != 0 {
		t.Errorf("the scored component = %+v, want a CRAP count of exactly zero", c.CRAP)
	}
	if c := got.Components["unscored"]; c.CRAP != nil {
		t.Errorf("the unscored component gained a CRAP score of %+v", c.CRAP)
	}
	if c := got.Components["unscored"]; c.Tests == nil || c.Tests.Total != 4 {
		t.Errorf("the unscored component's tests = %+v, want 4 of them", c.Tests)
	}
}

// A run that killed every mutant records a survived count of nought, and a
// component nothing mutated records no Mutation at all. Zeros standing in for
// the absence would write a perfect suite into a permanent history, and the
// ledger is append-only — after the merge the diff those mutants came from is
// gone, so nothing later corrects it.
func TestAnAbsentMutationIsNotAZeroedOne(t *testing.T) {
	root := t.TempDir()
	rec := entry("a", "", "main", "2026-03-15T10:00:00Z")
	rec.Components = map[string]contract.Component{
		"mutated":   {Mutation: &contract.Mutation{Killed: 4, Survived: 0}},
		"unmutated": {Tests: &contract.Counts{Total: 4}},
	}
	if _, _, err := Append(root, []contract.Record{rec}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	got := lines(t, root, "history/v1/2026-03.ndjson")[0]
	c := got.Components["mutated"]
	if c.Mutation == nil {
		t.Fatalf("the mutated component round-tripped to %+v, want the counts its run took", c)
	}
	if c.Mutation.Killed != 4 || c.Mutation.Survived != 0 {
		t.Errorf("the mutated component = %+v, want 4 killed and a measured nought survived", c.Mutation)
	}
	if c := got.Components["unmutated"]; c.Mutation != nil {
		t.Errorf("the unmutated component gained a mutation run of %+v", c.Mutation)
	}
}

// What a mutation run cost is recorded beside what it bought, because nothing
// can measure it again: the pins move, and after a squash merge the diff those
// mutants came from is gone. Sub-second precision survives the append, the span
// being the one a runtime budget is argued from rather than the one a row
// rounded for a reader.
func TestAMutationRecordCarriesTheTimeItCost(t *testing.T) {
	root := t.TempDir()
	rec := entry("a", "", "main", "2026-03-15T10:00:00Z")
	rec.Components = map[string]contract.Component{"svc": {Mutation: &contract.Mutation{Killed: 4, ElapsedSeconds: 90.5}}}
	if _, _, err := Append(root, []contract.Record{rec}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	got := lines(t, root, "history/v1/2026-03.ndjson")[0].Components["svc"].Mutation
	if got == nil {
		t.Fatal("the record carries no mutation at all")
	}
	if got.ElapsedSeconds != 90.5 {
		t.Errorf("the run took %v seconds in the record, want 90.5", got.ElapsedSeconds)
	}
}

// A record written before the elapsed time carries none, and reads back at
// nought. Nought is what "nobody recorded this" looks like here — a run that
// happened cannot produce it, since a baseline suite and a mutant after it take
// a measurable time — so a reader plotting the series skips the point rather
// than drawing a run that cost nothing.
func TestAMutationRecordWithNoTimeReadsBackAsUnrecorded(t *testing.T) {
	var rec contract.Record
	line := `{"kind":"entry","commit":"a","branch":"main","timestamp":"2026-03-15T10:00:00Z",` +
		`"components":{"svc":{"mutation":{"killed":4,"survived":0,"unviable":2,"acknowledged":1}}}}`
	if err := json.Unmarshal([]byte(line), &rec); err != nil {
		t.Fatalf("a record written before the elapsed time would not read: %v", err)
	}
	m := rec.Components["svc"].Mutation
	if m == nil {
		t.Fatal("the record's mutation was dropped")
	}
	if m.Killed != 4 || m.Unviable != 2 {
		t.Errorf("the counts read back as %+v, want the run's own", m)
	}
	if m.ElapsedSeconds != 0 {
		t.Errorf("a record carrying no elapsed time reported %v seconds", m.ElapsedSeconds)
	}
	// And a record holding no time writes none back out, so a reader cannot
	// tell a re-encoded old record from the original.
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "elapsed_seconds") {
		t.Errorf("an unrecorded time was written back as a measured one: %s", data)
	}
}

func write(t *testing.T, root, path, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readRollupOrFail(t *testing.T, root, path string) []contract.Rollup {
	t.Helper()
	rows, err := readRollup(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return rows
}

// One commit is a point on every branch that carries it. A release branch cut
// from the default one records the same commit again, and deduplicating it
// against the other line would leave that branch's history starting at
// whatever it did next — a hole nothing later fills, because every run would
// drop it the same way.
func TestOneCommitIsRecordedOnceForEachBranch(t *testing.T) {
	root := t.TempDir()
	if _, _, err := Append(root, []contract.Record{
		entry("a", "", "main", "2026-03-15T08:00:00Z"),
		entry("a", "", "release/1.x", "2026-03-15T08:00:00Z"),
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	recs := lines(t, root, "history/v1/2026-03.ndjson")
	if len(recs) != 2 {
		t.Fatalf("the partition holds %d records for one commit on two branches, want 2", len(recs))
	}
	if recs[0].Branch == recs[1].Branch {
		t.Errorf("both records name branch %q", recs[0].Branch)
	}
}

// A commit dated at month end must still look back the full lookback. AddDate
// normalises an out-of-range day, so stepping from the 31st lands on the same
// month again — and the branch's previous record, one month back, goes unseen.
func TestTheLookbackReachesAFullYearFromAMonthEndCommit(t *testing.T) {
	root := t.TempDir()
	// Eleven months before a 31st is exactly the entry an un-normalised walk
	// steps over.
	if _, _, err := Append(root, []contract.Record{entry("a", "", "main", "2025-04-10T08:00:00Z")}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	got, ok := Latest(root, "main", at("2026-03-31T10:00:00Z"))
	if !ok || got.Commit != "a" {
		t.Errorf("Latest from a month-end commit = %+v (%v), want the record eleven months back", got, ok)
	}
}

// A branch name becomes a path segment in the projection, and the claim that
// this is safe is a property of git's ref format rather than of this package's
// callers — so it is enforced here.
func TestABranchThatIsNotARefPathIsRefused(t *testing.T) {
	root := t.TempDir()
	for _, branch := range []string{"../escape", "a/../../b", "/absolute", "trailing/", "a//b", "."} {
		if _, _, err := Append(root, []contract.Record{entry("a", "", branch, "2026-03-15T10:00:00Z")}); err == nil {
			t.Errorf("Append accepted branch %q as a path segment", branch)
		}
	}
	// A perfectly ordinary namespaced branch is still accepted; the rule
	// rejects traversal, not slashes.
	if _, _, err := Append(root, []contract.Record{entry("a", "", "release/1.x", "2026-03-15T10:00:00Z")}); err != nil {
		t.Errorf("Append refused an ordinary namespaced branch: %v", err)
	}
}

// A record is one line, and a component-rich repository's line is far past the
// 64KB a bufio.Scanner reads by default. A partition whose lines cannot be read
// back is one every later append duplicates into and every reader truncates.
func TestAPartitionLineLongerThanTheScannerDefaultIsStillRead(t *testing.T) {
	root := t.TempDir()
	big := entry("a", "", "main", "2026-03-15T08:00:00Z")
	big.Components = map[string]contract.Component{}
	for i := range 900 {
		big.Components[fmt.Sprintf("component-with-a-long-name-%03d", i)] = contract.Component{
			Coverage: &contract.Lines{Covered: i, Total: i * 2},
			Producer: "go 1.26.6, a producer string long enough to matter to the line length",
		}
	}
	if _, _, err := Append(root, []contract.Record{big}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "history", "v1", "2026-03.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) <= 64*1024 {
		t.Fatalf("the fixture's line is %d bytes, which does not exceed the scanner default", len(data))
	}
	// Read back through the package's own reader: the deduplication is what
	// depends on it, and a line it cannot read is a record it appends twice.
	if _, _, err := Append(root, []contract.Record{big}); err != nil {
		t.Fatalf("Append over a long line: %v", err)
	}
	if got := lines(t, root, "history/v1/2026-03.ndjson"); len(got) != 1 {
		t.Errorf("the partition holds %d records, want 1 — the long line was not read back", len(got))
	}

	// And the projection, which carries the same components on its row. A
	// second record on that day is what makes the rollup be read back rather
	// than only written, and a reader stuck at the scanner's default drops
	// the day it is meant to be updating.
	second := big
	second.Commit = "b"
	second.Parent = "a"
	second.At = at("2026-03-15T20:00:00Z")
	if _, _, err := Append(root, []contract.Record{second}); err != nil {
		t.Fatalf("appending a second record on a day whose rollup row is long: %v", err)
	}
	rows := readRollupOrFail(t, root, "history/v1/daily/main/2026.ndjson")
	if len(rows) != 1 || rows[0].Entries != 2 {
		t.Fatalf("the projection = %+v, want one day counting both records", rows)
	}
	if rows[0].Commit != "b" {
		t.Errorf("the day's row names %q, want the later commit — the long row was not read back", rows[0].Commit)
	}
}

// The projection is read in file order, so its rows are written in day order
// whatever order the records arrived in — a run that records two days out of
// order must not leave a file a reader has to sort for itself.
func TestTheProjectionIsWrittenInDayOrder(t *testing.T) {
	root := t.TempDir()
	for _, day := range []string{"2026-03-17", "2026-03-15", "2026-03-16"} {
		if _, _, err := Append(root, []contract.Record{entry("c"+day, "", "main", day+"T08:00:00Z")}); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	rows := readRollupOrFail(t, root, "history/v1/daily/main/2026.ndjson")
	var got []string
	for _, r := range rows {
		got = append(got, r.Day)
	}
	want := []string{"2026-03-15", "2026-03-16", "2026-03-17"}
	if len(got) != len(want) {
		t.Fatalf("the projection has %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("the projection is ordered %v, want %v", got, want)
		}
	}
}

// Append names its files in the order it wrote them — each month's partition
// ahead of the projection it feeds — so what a caller stages, and therefore
// the commit it builds, is the same for the same records.
func TestAppendNamesItsFilesInWriteOrder(t *testing.T) {
	root := t.TempDir()
	written, _, err := Append(root, []contract.Record{
		entry("a", "", "main", "2026-03-15T08:00:00Z"),
		entry("b", "a", "release", "2026-03-16T08:00:00Z"),
	})
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	want := []string{
		"history/v1/2026-03.ndjson",
		"history/v1/daily/main/2026.ndjson",
		"history/v1/daily/release/2026.ndjson",
	}
	if len(written) != len(want) {
		t.Fatalf("Append named %v, want %v", written, want)
	}
	for i := range want {
		if written[i] != want[i] {
			t.Fatalf("Append named %v, want %v", written, want)
		}
	}
	// The month is named once even though two records landed in it: a caller
	// staging the same path twice is harmless, and a list that repeats it is
	// one nobody can compare against an expectation.
	if got := len(written); got != 3 {
		t.Errorf("Append named %d files for two records in one month, want 3", got)
	}
}

// A record that does not match is skipped, never a reason to stop reading: the
// newest entry for one branch can sit behind any number of records belonging
// to another.
func TestLatestReadsPastRecordsThatDoNotMatch(t *testing.T) {
	root := t.TempDir()
	if _, _, err := Append(root, []contract.Record{
		// Another branch's record, and a gap, both ahead of the one wanted.
		entry("x", "", "release", "2026-03-15T08:00:00Z"),
		{Kind: contract.KindGap, At: at("2026-03-15T09:00:00Z"), Commit: "g", Branch: "main", Gap: &contract.Gap{Reason: "unknown"}},
		entry("a", "", "main", "2026-03-15T10:00:00Z"),
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	got, ok := Latest(root, "main", at("2026-03-31T00:00:00Z"))
	if !ok || got.Commit != "a" {
		t.Errorf("Latest = %+v (%v), want the main entry that sits behind two records it must skip", got, ok)
	}
}

// A part that would land exactly on the cap is not rolled: the rule is that no
// part goes over, and a file of exactly the cap is servable.
func TestAPartitionIsRolledOnlyWhenTheRecordWouldTakeItOver(t *testing.T) {
	root := t.TempDir()
	rec := entry("a", "", "main", "2026-03-15T10:00:00Z")
	line, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	// Exactly enough room for the record and its newline, and not a byte more:
	// appendRecord weighs the line with its newline already on it.
	filler := strings.Repeat("x", maxPartitionBytes-len(line)-2) + "\n"
	write(t, root, "history/v1/2026-03.ndjson", filler)
	if _, _, err := Append(root, []contract.Record{rec}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "history", "v1", "2026-03.1.ndjson")); err == nil {
		t.Error("a record that fits exactly rolled to a new part")
	}
	info, err := os.Stat(filepath.Join(root, "history", "v1", "2026-03.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != int64(maxPartitionBytes) {
		t.Errorf("the part is %d bytes, want exactly the cap", info.Size())
	}
}

// A write the ledger could not make is an error, never a silent success. The
// caller stages what Append names, so a path it reported writing and did not
// is a commit that lands without the record it claims to carry.
func TestAppendReportsAWriteItCouldNotMake(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0o500); err != nil {
		t.Skipf("cannot make the root read-only here: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o750) })

	written, landed, err := Append(root, []contract.Record{entry("a", "", "main", "2026-03-15T10:00:00Z")})
	if err == nil {
		t.Fatalf("Append reported success on a read-only root, naming %v", written)
	}
	if written != nil || landed != nil {
		t.Errorf("Append named %v / %v alongside its error, want nothing at all", written, landed)
	}
}

// A partition that cannot be read is an error rather than a miss. A miss would
// append the record a second time, which is the one thing the deduplication
// exists to prevent — and it would do it silently, every run.
func TestAnUnreadablePartitionIsAnErrorRatherThanAMiss(t *testing.T) {
	root := t.TempDir()
	rec := entry("a", "", "main", "2026-03-15T10:00:00Z")
	if _, _, err := Append(root, []contract.Record{rec}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	part := filepath.Join(root, "history", "v1", "2026-03.ndjson")
	if err := os.Chmod(part, 0o000); err != nil {
		t.Skipf("cannot make the partition unreadable here: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(part, 0o600) })

	if _, _, err := Append(root, []contract.Record{rec}); err == nil {
		t.Error("Append treated an unreadable partition as a miss and would have written the record twice")
	}
}

// A projection that cannot be written fails the append that produced it. It is
// derived and rebuildable, but a caller told the file was written stages a
// path that is not there.
func TestAProjectionThatCannotBeWrittenFailsTheAppend(t *testing.T) {
	root := t.TempDir()
	// A file where the projection's directory belongs, so creating it fails.
	if err := os.MkdirAll(filepath.Join(root, "history", "v1", "daily"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "history", "v1", "daily", "main"), []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Append(root, []contract.Record{entry("a", "", "main", "2026-03-15T10:00:00Z")}); err == nil {
		t.Error("Append reported success though the projection could not be written")
	}
}

// Everything that fails hands back the zero value beside its error, never a
// plausible-looking one. The three matter for different reasons and the rule
// is the same: a caller that reads the value without the error must not be
// told something it would act on.
//
//   - Recorded answering true would have Append skip the record entirely, so
//     the append this deduplication protects would never happen.
//   - project and scan answer with a path and a found-flag their callers
//     stage and branch on.
func TestAFailedReadHandsBackTheZeroValueBesideItsError(t *testing.T) {
	root := t.TempDir()
	rec := entry("a", "", "main", "2026-03-15T10:00:00Z")
	if _, _, err := Append(root, []contract.Record{rec}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	part := filepath.Join(root, "history", "v1", "2026-03.ndjson")
	if err := os.Chmod(part, 0o000); err != nil {
		t.Skipf("cannot make a file unreadable here: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(part, 0o600) })
	if _, err := os.ReadFile(part); err == nil { // #nosec G304 -- the path this test just wrote
		t.Skip("this user can read a file with no permission bits, so the failure cannot be provoked")
	}

	// scan: the visitor never ran, so nothing was found.
	found, err := scan(part, func(contract.Record) bool { return true })
	if err == nil {
		t.Fatal("scan read a file with no permission bits")
	}
	if found {
		t.Error("scan reported a match from a file it could not open")
	}

	// Recorded: a read that failed is not a record that is present. Answering
	// true here would have Append silently skip the record.
	have, err := Recorded(root, rec)
	if err == nil {
		t.Fatal("Recorded read a partition it has no permission for")
	}
	if have {
		t.Error("Recorded reported the record present after failing to look, so the append would be skipped")
	}

	// project: the path is what the caller stages, so an unwritable
	// projection must name none.
	dir := filepath.Join(root, "history", "v1", "daily", "release")
	if err := os.MkdirAll(filepath.Dir(dir), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("a file where the branch's directory belongs"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := project(root, entry("b", "", "release", "2026-03-15T10:00:00Z"))
	if err == nil {
		t.Fatal("project wrote a rollup into a path that is a file")
	}
	if file != "" {
		t.Errorf("project named %q alongside its error, which a caller would stage", file)
	}
}

func appeared(fingerprint, gate, component string) contract.FindingEvent {
	return contract.FindingEvent{Transition: contract.FindingAppeared, Fingerprint: fingerprint, Gate: gate, Component: component, Path: "internal/foo.go", Rule: "G101"}
}

func resolved(fingerprint, gate, component string) contract.FindingEvent {
	return contract.FindingEvent{Transition: contract.FindingResolved, Fingerprint: fingerprint, Gate: gate, Component: component, Path: "internal/foo.go", Rule: "G101"}
}

func withEvents(rec contract.Record, events ...contract.FindingEvent) contract.Record {
	rec.FindingEvents = events
	return rec
}

// A branch with nothing recorded has nothing open, so every finding its first
// recording holds reads as newly appeared rather than as something the ledger
// claims to have seen before.
func TestBranchStateOnAnUnrecordedBranchIsEmpty(t *testing.T) {
	root := t.TempDir()
	if _, _, err := Append(root, []contract.Record{
		withEvents(entry("x", "", "release", "2026-03-15T08:00:00Z"), appeared("v1:aaaa", "gosec", "cli")),
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	open, _, hasPrevious := BranchState(root, "main", at("2026-03-31T00:00:00Z"))
	if len(open) != 0 {
		t.Errorf("BranchState open for a branch with no records = %v, want nothing open", open)
	}
	if hasPrevious {
		t.Error("BranchState found a previous record for a branch with none of its own")
	}
}

// A resolution closes the finding it names. A replay that only ever added
// would report every finding the branch has ever had as open forever.
func TestAResolvedFindingIsNoLongerOpen(t *testing.T) {
	root := t.TempDir()
	if _, _, err := Append(root, []contract.Record{
		withEvents(entry("a", "", "main", "2026-01-10T08:00:00Z"),
			appeared("v1:aaaa", "gosec", "cli"), appeared("v1:bbbb", "gosec", "cli")),
		withEvents(entry("b", "a", "main", "2026-03-15T08:00:00Z"), resolved("v1:aaaa", "gosec", "cli")),
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	got, _, _ := BranchState(root, "main", at("2026-03-31T00:00:00Z"))
	bucket := got[FindingBucket{Gate: "gosec", Component: "cli"}]
	if bucket["v1:aaaa"] {
		t.Errorf("v1:aaaa is still open after the record that resolved it: %v", got)
	}
	// The appearance two months earlier is read too: the replay crosses the
	// month boundary the way Latest's own walk does.
	if !bucket["v1:bbbb"] {
		t.Errorf("v1:bbbb, which never resolved, is not open: %v", got)
	}
}

// A fingerprint is open within its gate and component and nowhere else. A
// resolution in one bucket that closed the same string in another would mark
// a finding resolved by a scan that never measured it.
func TestAFindingIsOpenOnlyInItsOwnBucket(t *testing.T) {
	root := t.TempDir()
	if _, _, err := Append(root, []contract.Record{
		withEvents(entry("a", "", "main", "2026-03-10T08:00:00Z"),
			appeared("v1:aaaa", "gosec", "cli"), appeared("v1:aaaa", "semgrep", "")),
		withEvents(entry("b", "a", "main", "2026-03-15T08:00:00Z"), resolved("v1:aaaa", "gosec", "cli")),
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	got, _, _ := BranchState(root, "main", at("2026-03-31T00:00:00Z"))
	if got[FindingBucket{Gate: "gosec", Component: "cli"}]["v1:aaaa"] {
		t.Errorf("v1:aaaa is still open for gosec(cli) after resolving there: %v", got)
	}
	if !got[FindingBucket{Gate: "semgrep"}]["v1:aaaa"] {
		t.Errorf("resolving v1:aaaa for gosec(cli) closed it for semgrep too: %v", got)
	}
	if _, ok := got[FindingBucket{Gate: "semgrep", Component: "cli"}]; ok {
		t.Errorf("a bucket no event named appeared in the result: %v", got)
	}
}

// Recordings can land out of order, and the replay follows the commits' own
// dates rather than the file: applied in file order here, the resolution would
// run ahead of the appearance it resolves and leave the finding open forever.
func TestBranchStateReplaysInTimestampOrderNotFileOrder(t *testing.T) {
	root := t.TempDir()
	later := withEvents(entry("b", "a", "main", "2026-03-15T20:00:00Z"), resolved("v1:aaaa", "gosec", "cli"))
	earlier := withEvents(entry("a", "", "main", "2026-03-15T08:00:00Z"), appeared("v1:aaaa", "gosec", "cli"))
	if _, _, err := Append(root, []contract.Record{later}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if _, _, err := Append(root, []contract.Record{earlier}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if recs := lines(t, root, "history/v1/2026-03.ndjson"); len(recs) != 2 || recs[0].Commit != "b" {
		t.Fatalf("the partition = %+v, want the later record written first", recs)
	}
	if got, _, _ := BranchState(root, "main", at("2026-03-31T00:00:00Z")); len(got) != 0 {
		t.Errorf("BranchState open = %v, want v1:aaaa resolved by the later commit", got)
	}
}

// before is exclusive, so a writer asking what was open ahead of the commit it
// is recording never reads that commit's own events back as history.
func TestBranchStateExcludesARecordAtBefore(t *testing.T) {
	root := t.TempDir()
	if _, _, err := Append(root, []contract.Record{
		withEvents(entry("a", "", "main", "2026-03-15T08:00:00Z"), appeared("v1:aaaa", "gosec", "cli")),
		withEvents(entry("b", "a", "main", "2026-03-15T20:00:00Z"),
			resolved("v1:aaaa", "gosec", "cli"), appeared("v1:bbbb", "gosec", "cli")),
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	got, previous, hasPrevious := BranchState(root, "main", at("2026-03-15T20:00:00Z"))
	bucket := got[FindingBucket{Gate: "gosec", Component: "cli"}]
	if !bucket["v1:aaaa"] || bucket["v1:bbbb"] {
		t.Errorf("BranchState open before commit b = %v, want only a's v1:aaaa — b's own events excluded", got)
	}
	// previous is not exclusive the same way: a record at exactly before is
	// still a legitimate "previous" for gap detection, the same tie Latest
	// tolerates.
	if !hasPrevious || previous.Commit != "b" {
		t.Errorf("BranchState previous = %+v, hasPrevious = %v, want commit b at exactly before", previous, hasPrevious)
	}
}

// A line written without a ruleset reads back as naming none, never as a zero
// identity a reader could mistake for one the run named.
func TestARecordWithNoRulesetReadsBackAsNone(t *testing.T) {
	var rec contract.Record
	line := `{"kind":"entry","at":"2026-03-15T10:00:00Z","commit":"a","branch":"main",` +
		`"components":{"cli":{"coverage":{"covered":8,"total":10}}}}`
	if err := json.Unmarshal([]byte(line), &rec); err != nil {
		t.Fatalf("a record without a ruleset would not read: %v", err)
	}
	if rec.Ruleset != nil {
		t.Errorf("a record naming no ruleset read back as %+v", rec.Ruleset)
	}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "ruleset") {
		t.Errorf("a record naming no ruleset wrote a key for it: %s", data)
	}
}

// The ruleset an entry names survives the partition it is appended to.
func TestARecordsRulesetRoundTripsThroughThePartition(t *testing.T) {
	root := t.TempDir()
	rec := entry("a", "", "main", "2026-03-15T10:00:00Z")
	rec.Ruleset = &contract.Identity{Version: "v1.2.3", Hash: "sha256:abc"}
	if _, _, err := Append(root, []contract.Record{rec}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	recs := lines(t, root, "history/v1/2026-03.ndjson")
	if len(recs) != 1 || recs[0].Ruleset == nil || *recs[0].Ruleset != *rec.Ruleset {
		t.Fatalf("the partition read back as %+v, want the entry naming %+v", recs, rec.Ruleset)
	}
}

// A fix is advice for the snapshot's reader; the append-only history records
// what happened, never what to do about it.
func TestTheHistoryCarriesNoFixKey(t *testing.T) {
	rec := entry("c1", "", "main", "2026-01-02T03:04:05Z")
	rec.FindingEvents = []contract.FindingEvent{
		{Transition: contract.FindingAppeared, Fingerprint: "v1:a", Gate: "govulncheck", Component: "cli", Path: "go.mod", Rule: "GO-1"},
		{Transition: contract.FindingResolved, Fingerprint: "v1:b", Gate: "govulncheck", Component: "cli"},
	}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"fix"`) {
		t.Errorf("record carries a fix key: %s", data)
	}
}
