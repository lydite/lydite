package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/crap"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/gitstate"
	"lydite/lydite/internal/runner"
	teststages "lydite/lydite/internal/stages/test"
	testmeasure "lydite/lydite/internal/test/measure"
)

// producing builds a measured entry attributed to one instrument.
func producing(covered, total int, producer string) contract.Entry {
	return contract.Entry{LineCount: contract.LineCount{Covered: covered, Total: total}, Producer: producer}
}

// selfBasedRepo is a repository holding files whose one commit is its origin's
// main, so HEAD is its own merge-base and a gated run over it proposes this
// tree without measuring another.
func selfBasedRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root, origin := gitRepo(t, files), t.TempDir()
	gitIn(t, origin, "init", "--quiet", "--bare", "-b", "main")
	gitIn(t, root, "-c", "user.email=t@e.com", "-c", "user.name=t", "commit", "--quiet", "-m", "base")
	gitIn(t, root, "branch", "-M", "main")
	gitIn(t, root, "remote", "add", "origin", origin)
	gitIn(t, root, "push", "--quiet", "-u", "origin", "main")
	return root
}

// proposed is what a gated run over root proposes from ms: the document the
// candidate is saved as, and what the record row says of it.
func proposed(t *testing.T, stderr io.Writer, root string, decl component.File, ms []measurement) (contract.Measurements, string) {
	t.Helper()
	out, err := teststages.Coverage(context.Background(), teststages.CoverageIn{
		Dir: root, Decl: decl, Own: decl.Components,
		Measurements: ms, Config: config.Default(),
		Instrument: true, Gate: true, Concurrency: 1,
		Logs: componentLogs, Stderr: stderr,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Candidate == nil {
		t.Fatalf("no candidate proposed: %v", out.Rows)
	}
	return candidateDoc(*out.Candidate), out.Candidate.Value
}

// A coverage figure is comparable only to one the same instrument produced. A
// runner or provider bump changes what a line is — vitest 3.2.7 to 4.1.11 took
// one workspace from 345 lines to 152 over an identical tree — and reporting
// that fall as a regression bills it to whoever bumped the tool, whose only
// ways out are widening the tolerance for every future change or merging red.
func TestAChangedProducerIsNewRatherThanRegressed(t *testing.T) {
	m := measured("web", "typescript", 142, 152)
	m.Producer = "vitest 4.1.11, @vitest/coverage-v8 4.1.11"
	baseline := gitstate.Baseline{"web": producing(327, 345, "vitest 3.2.7, @vitest/coverage-v8 3.2.7")}

	row := testmeasure.ComponentRow(m, baseline, 0.1)
	if row.Status != "new" {
		t.Errorf("coverage(web) = %+v, want new — the two sides were measured by different instruments", row)
	}
	if !strings.Contains(row.Value, "vitest 4.1.11") || !strings.Contains(row.Value, "vitest 3.2.7") {
		t.Errorf("row = %q, want both instruments named so a reader can act on it", row.Value)
	}
	if strings.Contains(row.Value, "regressed") {
		t.Errorf("row = %q, want no regression claimed across a change of instrument", row.Value)
	}
}

// The same producer gates normally. Without this the rule above is satisfied by
// an implementation that never compares anything.
func TestAnUnchangedProducerStillGates(t *testing.T) {
	m := measured("web", "typescript", 50, 100)
	m.Producer = "vitest 4.1.11, @vitest/coverage-v8 4.1.11"
	baseline := gitstate.Baseline{"web": producing(80, 100, m.Producer)}

	if row := testmeasure.ComponentRow(m, baseline, 0.1); row.Status != "fail" {
		t.Errorf("coverage(web) = %+v, want a failure — same instrument, real regression", row)
	}
}

// An unidentified instrument compares equal to an unidentified one, so a
// component lydite cannot introspect — a Yarn PnP workspace, an install that
// wrote no node_modules — is still compared rather than permanently reported
// new. Refusing to compare there would silently stop gating a whole
// repository.
func TestAnUnidentifiedProducerGatesAsBefore(t *testing.T) {
	m := measured("web", "typescript", 50, 100)
	baseline := gitstate.Baseline{"web": producing(80, 100, "")}

	if row := testmeasure.ComponentRow(m, baseline, 0.1); row.Status != "fail" {
		t.Errorf("coverage(web) = %+v, want the comparison to happen when neither side names an instrument", row)
	}
}

// A carried entry keeps the producer that measured it, not this run's. Under
// affected selection an entry rides forward across many trees, and for Go and
// Rust the instrument is lydite's own pinned tool — so a consumer upgrading
// lydite changes it with nothing in the repository's diff to signal it.
func TestACarriedEntryKeepsItsOwnProducer(t *testing.T) {
	m := measurement{Name: "web", Dir: "web", Lang: "typescript", Why: "not affected"}
	carried := testmeasure.FromEntry(m, producing(80, 100, "vitest 3.2.7, @vitest/coverage-v8 3.2.7"))

	if carried.Producer != "vitest 3.2.7, @vitest/coverage-v8 3.2.7" {
		t.Errorf("producer = %q, want the one that measured the entry", carried.Producer)
	}
	if carried.Entry().Producer != carried.Producer {
		t.Error("the recorded entry lost the producer it was carried with")
	}
}

// Shards fold into one candidate, and a measured entry beats a carried one
// whichever order the documents arrive in. Each shard carries forward every
// component it did not run, so most components appear in every document and
// only one copy came from a suite that executed — taking the last would record
// the base tree's number for a component this change rewrote.
func TestFoldingPrefersAMeasuredEntryOverACarriedOne(t *testing.T) {
	carriedWeb := contract.Measurements{Tree: "t1", Components: map[string]contract.ComponentMeasurement{
		"api": {Entry: producing(50, 100, "go 1.26.6")},
		"web": {Entry: producing(10, 100, "vitest 4.1.11"), Carried: true},
	}}
	measuredWeb := contract.Measurements{Tree: "t1", Components: map[string]contract.ComponentMeasurement{
		"api": {Entry: producing(50, 100, "go 1.26.6"), Carried: true},
		"web": {Entry: producing(90, 100, "vitest 4.1.11")},
	}}

	for _, order := range [][]contract.Measurements{{carriedWeb, measuredWeb}, {measuredWeb, carriedWeb}} {
		got, err := foldMeasurements(order)
		if err != nil {
			t.Fatalf("foldMeasurements: %v", err)
		}
		if got.Components["web"].Covered != 90 {
			t.Errorf("web = %+v, want the shard that measured it to win", got.Components["web"])
		}
		if got.Components["api"].Covered != 50 {
			t.Errorf("api = %+v, want the shard that measured it to win", got.Components["api"])
		}
	}
}

// Shards of different trees are not shards of one run. Folding them would
// record a baseline no tree ever had: each number right, the entry wrong.
func TestFoldingRefusesCandidatesOfDifferentTrees(t *testing.T) {
	_, err := foldMeasurements([]contract.Measurements{{Tree: "aaaaaaaaaaaa"}, {Tree: "bbbbbbbbbbbb"}})
	if err == nil {
		t.Fatal("foldMeasurements accepted documents describing different trees")
	}
	if !strings.Contains(err.Error(), "different trees") {
		t.Errorf("error = %q, want it to say the trees disagree", err)
	}
}

// A candidate naming no tree cannot be bound to a checkout, so it is refused
// rather than defaulted — the reason ReadDocument refuses a document with no
// command. It is not a newer shape; it is not a candidate.
func TestACandidateWithoutATreeIsRefused(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".lydite-reports/"+measurementsName, `{"components":{"api":{"covered":1,"total":2}}}`)
	if _, err := readMeasurements(root + "/.lydite-reports"); err == nil {
		t.Fatal("readMeasurements accepted a document naming no tree")
	}
}

// The binding. A candidate names the tree it measured, and recording it
// anywhere else is refused: without this a mis-wired workflow lands one tree's
// numbers under another tree's key, silently, and that entry then gates every
// later change whose merge-base is that tree.
func TestRecordRefusesACandidateMeasuredOnAnotherTree(t *testing.T) {
	root := gateRepo(t)
	if _, errOut, err := runTestCmdStreams(t, root, "--gate-coverage", "--json"); err != nil {
		t.Fatalf("measuring: %v\n%s", err, errOut)
	}
	// The tree moves after the measurement, exactly as it does when a job
	// records from a checkout that is not the one it measured.
	write(t, root, "svc/extra.go", "package svc\n\n// Extra moves the tree.\nfunc Extra() int { return 3 }\n")
	if r := executil.RunQuiet(context.Background(), root, "git", "add", "-A"); !r.Ok() {
		t.Fatal(r.Err)
	}
	if r := executil.RunQuiet(context.Background(), root, "git", "-c", "user.email=t@t", "-c", "user.name=t",
		"commit", "-m", "move the tree"); !r.Ok() {
		t.Fatal(r.Err)
	}

	out, _, err := runRecordCmd(t, root, "--json")
	if err == nil {
		t.Fatalf("record accepted a candidate measured on another tree\n%s", out)
	}
	row := jsonRows(t, out)["record"]
	if row.Status != "fail" || !strings.Contains(row.Value, "is checked out") {
		t.Errorf("record = %+v, want a refusal naming both trees", row)
	}
}

// A baseline missing a declared component gates on nothing: ReadBaseline reports
// a hit for any non-empty entry, so the missing component reads as new on every
// later change, and every composed figure it belongs to stops comparing too.
// Recording nothing leaves the next change a clean miss, which is slower and
// correct — and the fold is where a sharded run's completeness can be judged at
// all, since each shard is missing most components until they are put together.
func TestRecordRefusesAFoldMissingADeclaredComponent(t *testing.T) {
	root := gateRepo(t)
	decl, err := component.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	full := contract.Measurements{Components: map[string]contract.ComponentMeasurement{"svc": {Entry: producing(2, 4, "go 1.26")}}}
	if gap, blocked := missingFromRecord(decl, full); blocked {
		t.Errorf("a complete fold was blocked by %q", gap)
	}
	empty := contract.Measurements{Components: map[string]contract.ComponentMeasurement{}}
	gap, blocked := missingFromRecord(decl, empty)
	if !blocked || gap != "svc" {
		t.Errorf("missingFromRecord = (%q, %v), want svc named as the gap", gap, blocked)
	}
}

// A component nothing could ever measure is not a gap. Its absence is permanent
// and expected rather than something one run created, so it must not block every
// recording forever — the same rule `lydite test` applies, asked here from the
// declaration alone because this command runs none of it.
func TestRecordIsNotBlockedByAComponentNothingCanMeasure(t *testing.T) {
	decl := component.File{Components: []component.Component{
		{Name: "docs", Dir: "docs", Command: []string{"make", "docs"}},
	}}
	if gap, blocked := missingFromRecord(decl, contract.Measurements{}); blocked {
		t.Errorf("a component declaring a raw command blocked recording as %q", gap)
	}
}

// Recording the same measurement twice does not push twice. The branch is
// shared and busy, so a run that would rewrite an entry byte for byte is a
// wasted fetch-commit-push against a ref other jobs are reading.
func TestRecordingATreeTwiceIsIdempotent(t *testing.T) {
	root := gateRepo(t)
	if _, errOut, err := runTestCmdStreams(t, root, "--gate-coverage", "--json"); err != nil {
		t.Fatalf("measuring: %v\n%s", err, errOut)
	}
	if out, errOut, err := runRecordCmd(t, root, "--json"); err != nil {
		t.Fatalf("first recording: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	out, errOut, err := runRecordCmd(t, root, "--json")
	if err != nil {
		t.Fatalf("second recording: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if got := jsonRows(t, out)["record"]; !strings.Contains(got.Value, "already holds") {
		t.Errorf("record = %q, want the second recording to find its own entry", got.Value)
	}
}

// A directory holding no candidate is named and skipped rather than failing the
// command, since a --no-coverage run writes none and a caller may reasonably
// pass `record` the same directory list it passes `publish`. With no candidate
// anywhere there is nothing to do, and that is an error: the command was asked
// to record and could not reach an answer.
func TestRecordSaysWhenNoDirectoryHoldsACandidate(t *testing.T) {
	root := gateRepo(t)
	if err := os.MkdirAll(filepath.Join(root, runner.ReportDir), 0o750); err != nil {
		t.Fatal(err)
	}
	out, _, err := runRecordCmd(t, root)
	if err == nil {
		t.Fatalf("record succeeded with no candidate anywhere\n%s", out)
	}
	if !strings.Contains(err.Error(), measurementsName) {
		t.Errorf("error = %q, want the missing document named", err)
	}
}

// A run that measured nothing establishes no candidate, and says which of the
// reasons it was. A document that simply omitted its components would be
// indistinguishable from one describing a repository that declares none.
func TestACandidateSaysWhyItIsEmpty(t *testing.T) {
	root := selfBasedRepo(t, map[string]string{"api/x.go": "package api\n"})
	decl := component.File{Components: []component.Component{{Name: "api", Dir: "api", Runner: "go-test"}}}
	ms := []measurement{unmeasuredComponent(decl.Components[0], "the suite failed")}

	doc, value := proposed(t, os.Stderr, root, decl, ms)
	if len(doc.Components) != 0 || doc.Reason == "" {
		t.Errorf("doc = %+v, want no components and a reason", doc)
	}
	if !strings.Contains(value, "nothing to record") {
		t.Errorf("row = %q, want it to say nothing was established", value)
	}
}

// A component the declaration no longer holds does not survive in the entry.
// Otherwise a baseline accumulates a tail of components nobody can measure, and
// each one blocks nothing while quietly widening what a composed figure sums.
func TestRecordingDropsAComponentTheDeclarationLost(t *testing.T) {
	decl := component.File{Components: []component.Component{{Name: "svc", Dir: "svc", Runner: "go-test"}}}
	if !declares(decl, "svc") {
		t.Error("declares says a declared component is absent")
	}
	if declares(decl, "gone") {
		t.Error("declares says an undeclared component is present")
	}
}

// Folding nothing is an error rather than an empty baseline. An empty entry,
// once written, reads as a hit for every later change and gates nothing.
func TestFoldingNothingIsAnError(t *testing.T) {
	if _, err := foldMeasurements(nil); err == nil {
		t.Fatal("foldMeasurements accepted an empty set")
	}
}

// A fold in which no shard established anything carries a shard's own reason
// forward, so the row says why rather than reporting an absence.
func TestFoldingKeepsAShardsReason(t *testing.T) {
	got, err := foldMeasurements([]contract.Measurements{
		{Tree: "aaaaaaaaaaaa", Reason: "the suite failed"},
		{Tree: "aaaaaaaaaaaa"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Reason != "the suite failed" {
		t.Errorf("reason = %q, want the shard's own reason kept", got.Reason)
	}
}

// The patch gate holds new code to the component's own aggregate baseline
// percentage, so it is as incomparable across a change of instrument as the
// aggregate is — and refuses for the same reason. Without this the producer
// rule holds at two altitudes and silently lapses at the third.
func TestThePatchGateWillNotCompareAcrossAChangeOfInstrument(t *testing.T) {
	m := measured("web", "typescript", 90, 100)
	m.Producer = "vitest 4.1.11, @vitest/coverage-v8 4.1.11"
	baseline := gitstate.Baseline{"web": producing(80, 100, "vitest 3.2.7, @vitest/coverage-v8 3.2.7")}

	base, ok := testmeasure.ComparableBase(m, baseline)
	if ok || base.Measured() {
		t.Fatalf("comparableBase = (%+v, %v), want no baseline to gate against", base, ok)
	}
	if row := testmeasure.PatchRow("patch(web)", 5, 10, base.LineCount, 0.1); row.Status != "new" {
		t.Errorf("patch(web) = %+v, want new — the baseline percentage came from another instrument", row)
	}

	// And still gates when the instrument is unchanged, so the rule above is
	// not satisfied by a patch gate that compares against nothing.
	same := gitstate.Baseline{"web": producing(80, 100, m.Producer)}
	base, ok = testmeasure.ComparableBase(m, same)
	if !ok {
		t.Fatal("comparableBase refused a baseline taken by the same instrument")
	}
	if row := testmeasure.PatchRow("patch(web)", 5, 10, base.LineCount, 0.1); row.Status != "fail" {
		t.Errorf("patch(web) = %+v, want a failure — 50%% of new lines against an 80%% baseline", row)
	}
}

// A candidate that exists but cannot be parsed is refused with the path named.
// It is not the same as an absent one: something wrote a document there, and a
// reader has to be told which one it could not use.
func TestAMalformedCandidateNamesThePathItCameFrom(t *testing.T) {
	root := t.TempDir()
	write(t, root, runner.ReportDir+"/"+measurementsName, `{"tree": "abc",`)
	_, err := readMeasurements(filepath.Join(root, runner.ReportDir))
	if err == nil {
		t.Fatal("readMeasurements accepted a truncated document")
	}
	if !strings.Contains(err.Error(), measurementsName) {
		t.Errorf("error = %q, want the path named", err)
	}
}

// Re-recording a tree does not lower the entry it already holds.
//
// The anchor is against what this tree already holds, not only against what
// the measuring run compared with: the same tree is the same content, so a
// difference between two measurements of it is the measurement noise the
// tolerance exists for. Without it a second recording replaces an anchored
// high-water entry with a raw dipped one, and the next change gates against
// the lowered number — a per-merge ratchet, one recording at a time.
//
// Driven through the command rather than through withToleratedDipsRestored,
// because the helper being correct says nothing about whether anything calls
// it: the anchoring lived in the measuring path before recording became a
// command of its own, and a unit test of the helper passed either way.
func TestRecordingATreeAgainDoesNotLowerItsAnchoredEntry(t *testing.T) {
	root := gateRepo(t)
	// A tolerance wide enough that the fixture's coarse profile can dip
	// inside it. The fixture measures two statements, so its only movements
	// are 50 points and 100; a realistic tolerance cannot absorb either, and
	// what is under test is the anchoring rather than the threshold.
	write(t, root, config.FileName, "coverage:\n  tolerance: 60\n")
	if r := executil.RunQuiet(context.Background(), root, "git", "add", "-A"); !r.Ok() {
		t.Fatal(r.Err)
	}
	if r := executil.RunQuiet(context.Background(), root, "git", "-c", "user.email=t@t", "-c", "user.name=t",
		"commit", "-m", "widen the tolerance"); !r.Ok() {
		t.Fatal(r.Err)
	}
	if _, errOut, err := runTestCmdStreams(t, root, "--gate-coverage", "--json"); err != nil {
		t.Fatalf("measuring: %v\n%s", err, errOut)
	}

	// What the run measured is in the candidate, not on the branch: the
	// measuring command writes nothing there, which is the split this whole
	// change is about.
	candidate, err := readMeasurements(filepath.Join(root, runner.ReportDir))
	if err != nil {
		t.Fatal(err)
	}
	measured := candidate.Components["svc"]
	if !measured.Measured() {
		t.Fatalf("the run measured nothing for svc: %+v", candidate)
	}

	// An earlier recording of this same tree that measured higher. Written
	// directly, because reproducing it needs a second suite the fixture does
	// not have — what is under test is what happens to it, not how it arose.
	higher := contract.Entry{
		LineCount: contract.LineCount{Covered: measured.Total, Total: measured.Total},
		Producer:  measured.Producer,
	}
	tree := candidate.Tree
	if _, err := gitstate.Write(context.Background(), root, tree, gitstate.Snapshot{Coverage: gitstate.Baseline{"svc": higher}}, nil); err != nil {
		t.Fatal(err)
	}

	if out, errOut, err := runRecordCmd(t, root); err != nil {
		t.Fatalf("recording again: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	got := previousOrCurrentBaseline(t, root, "HEAD")["svc"]
	if got.Percent() != higher.Percent() {
		t.Errorf("svc = %+v (%.1f%%), want the anchored %+v (%.1f%%) kept — a tolerated dip must not lower the entry",
			got, got.Percent(), higher, higher.Percent())
	}
}

// `patch(repo)` is composed straight from the stored baseline counts, so an
// entry a different instrument produced would have the fold compare across a
// change of instrument — the comparison the shard's own patch row refused.
func TestMeasurementsStoreOnlyAComparableBaseline(t *testing.T) {
	record := gitstate.Baseline{
		"same":  {LineCount: contract.LineCount{Covered: 1, Total: 2}, Producer: "go 1.26.5"},
		"moved": {LineCount: contract.LineCount{Covered: 1, Total: 2}, Producer: "vitest 4.1.11"},
	}
	baseline := gitstate.Baseline{
		"same":  {LineCount: contract.LineCount{Covered: 2, Total: 2}, Producer: "go 1.26.5"},
		"moved": {LineCount: contract.LineCount{Covered: 2, Total: 2}, Producer: "vitest 3.2.7"},
	}
	doc := measurementsFrom("tree", record, record, nil, nil, nil, baseline, true, nil, nil)
	if doc.Components["same"].Base == nil {
		t.Error("a baseline the same instrument produced was not stored, so the fold has nothing to compare against")
	}
	if got := doc.Components["moved"].Base; got != nil {
		t.Errorf("moved carries a baseline from another instrument: %+v", got)
	}
}

// A run responsible for part of the declaration establishes part of a
// candidate, which is expected — completeness is the fold's question. A row
// saying only how many entries it holds announces a recording `lydite test
// record` may then refuse, so it says how many the tree declares as well.
func TestTheRecordRowSaysHowMuchOfTheDeclarationItCovers(t *testing.T) {
	decl := component.File{Components: []component.Component{
		{Name: "api", Dir: "api", Runner: "go-test"},
		{Name: "web", Dir: "web", Runner: "vitest"},
	}}
	// A real tree, because the row names the one it would be recorded for.
	root := selfBasedRepo(t, map[string]string{"api/x.go": "package api\n"})
	// One component measured, the other never reached: the shape a shard, and
	// an --affected run over a newly declared component, both produce.
	unrun := unmeasuredComponent(decl.Components[1], "the component was not selected for this run")
	unrun.Unselected = true
	_, value := proposed(t, os.Stderr, root, decl, []measurement{measured("api", runner.Go, 1, 2), unrun})
	if !strings.HasPrefix(value, "1 of 2 component(s)") {
		t.Errorf("record row = %q, want it to name the declaration's count as well as its own", value)
	}
}

// The anchored entry and what was measured are different quantities, and the
// fold needs both: `record` lands the anchored one, because a dipped number
// recorded verbatim turns the tolerance into an unbounded downward ratchet,
// and `coverage(repo)` sums what was measured, because that is what an
// unsharded run composes. Composing from the anchor gives a sharded run
// headroom it did not earn, and prints a total nobody can reach by adding up
// the rows above it.
func TestMeasurementsKeepWhatWasMeasuredBesideWhatIsRecorded(t *testing.T) {
	record := gitstate.Baseline{"api": producing(90, 100, "go")}
	measured := gitstate.Baseline{"api": producing(89, 100, "go")}
	doc := measurementsFrom("tree", record, measured, nil, nil, nil, nil, true, nil, nil)

	e := doc.Components["api"]
	if e.LineCount != (contract.LineCount{Covered: 90, Total: 100}) {
		t.Errorf("the recorded entry is %+v, want the anchored counts", e.LineCount)
	}
	if e.Unanchored == nil || *e.Unanchored != (contract.LineCount{Covered: 89, Total: 100}) {
		t.Fatalf("unanchored = %+v, want the counts the run measured", e.Unanchored)
	}
	if got := asMeasurement(e, component.Component{Name: "api", Dir: "api", Runner: "go-test"}); got.Lines != *e.Unanchored {
		t.Errorf("the composition reads %+v, want the measured counts", got.Lines)
	}
	// An entry that never dipped carries nothing extra: the two agree, and a
	// second copy of one number is one that can disagree with the first.
	plain := measurementsFrom("tree", record, record, nil, nil, nil, nil, true, nil, nil)
	if plain.Components["api"].Unanchored != nil {
		t.Error("an entry that was not anchored still carries a second copy of its counts")
	}
}

// A partial candidate is worse than none: any non-empty entry reads as a cache
// hit, so the missing component is new on every later change and every composed
// figure it belongs to stops comparing, silently. What enforces that is the
// fold, against the declaration of the tree being recorded — never the run,
// which sees only its own slice.
//
// So a run that could not measure one component still hands on every component
// it did measure, and says why it must not be landed. The document is the only
// channel by which a shard's counts reach `lydite test merge`, and emptying it
// loses them for good: one unreadable report would drop every other component
// of that shard out of `coverage(repo)`, which is then composed over a strict
// subset and rendered as a pass.
func TestABlockedRunHandsOnItsMeasurementsAndTheFoldRefusesThem(t *testing.T) {
	root := selfBasedRepo(t, map[string]string{"api/x.go": "package api\n"})
	decl := component.File{Components: []component.Component{
		{Name: "api", Dir: "api", Runner: "go-test"},
		{Name: "web", Dir: "web", Runner: "vitest"},
	}}
	// api measured; web ran and its report could not be read, which is what
	// blocks the recording.
	ms := []measurement{
		measured("api", runner.Go, 9, 10),
		unmeasuredComponent(decl.Components[1], "the coverage report lists no coverable line"),
	}

	doc, value := proposed(t, io.Discard, root, decl, ms)

	if _, ok := doc.Components["api"]; !ok {
		t.Errorf("the run discarded the component it measured: %+v", doc)
	}
	// The refusal reaches a reader through the row, not through a field on the
	// document: foldMeasurements surfaces a reason only when the fold holds no
	// component, and this document holds one.
	if !strings.Contains(value, "not recorded") || !strings.Contains(value, "web") {
		t.Errorf("row = %q, want it to say the tree was not recorded and name the component", value)
	}
	// And the fold refuses it, which is where the refusal belongs.
	if gap, blocked := missingFromRecord(decl, doc); !blocked || !strings.Contains(gap, "web") {
		t.Errorf("missingFromRecord = (%q, %v), want the fold to refuse the partial document", gap, blocked)
	}
}

// Recording a tree whose state is already exactly what would be written must
// not push. The branch is shared and busy, and a commit that changes nothing is
// a commit every concurrent run then has to fetch past.
func TestRecordingIdenticalStateTwicePushesOnce(t *testing.T) {
	root := gateRepo(t)
	if _, errOut, err := runTestCmdStreams(t, root, "--gate-coverage", "--json"); err != nil {
		t.Fatalf("measuring: %v\n%s", err, errOut)
	}
	if out, errOut, err := runRecordCmd(t, root, "--json"); err != nil {
		t.Fatalf("first recording: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	before := stateCommits(t, root)

	out, errOut, err := runRecordCmd(t, root, "--json")
	if err != nil {
		t.Fatalf("second recording: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if got := jsonRows(t, out)["record"]; !strings.Contains(got.Value, "already holds") {
		t.Errorf("record = %q, want the second recording to find its own entry", got.Value)
	}
	if after := stateCommits(t, root); after != before {
		t.Errorf("the %s branch gained %d commit(s) for a measurement it already held", gitstate.BranchName, after-before)
	}
}

// stateCommits is how many commits the state branch carries, which is what says
// a recording that changed nothing wrote nothing.
func stateCommits(t *testing.T, dir string) int {
	t.Helper()
	ctx := context.Background()
	if r := executil.RunQuiet(ctx, dir, "git", "fetch", "origin", gitstate.BranchName); !r.Ok() {
		t.Fatalf("fetch: %v", r.Err)
	}
	r := executil.RunQuiet(ctx, dir, "git", "rev-list", "--count", "origin/"+gitstate.BranchName)
	if !r.Ok() {
		t.Fatalf("rev-list: %v", r.Err)
	}
	n := 0
	if _, err := fmt.Sscanf(strings.TrimSpace(r.Output), "%d", &n); err != nil {
		t.Fatalf("rev-list output %q: %v", r.Output, err)
	}
	return n
}

// A report that was asked for and did not arrive is named on stderr. A
// component contributing no counts is indistinguishable, in a history, from
// one that ran no tests — and the commonest cause is a repository whose own
// runner configuration sent the report somewhere lydite does not look, which
// is a thing its author can fix once they are told.
func TestAMissingTestReportIsNamedOnStderr(t *testing.T) {
	var errOut bytes.Buffer
	ms := []measurement{
		{Name: "api", Tests: &contract.Counts{Total: 12}},
		{Name: "web", TestsWhy: "the test report was not written: no such file"},
		// A runner that writes no report at all says nothing: nothing was
		// expected, so nothing is missing, and a line per such component on
		// every run is how a diagnostic teaches its reader to skim past it.
		{Name: "docs"},
	}
	counts := testmeasure.TestCounts(&errOut, ms)
	if len(counts) != 1 || counts["api"].Total != 12 {
		t.Errorf("testCounts = %+v, want only the component that reported", counts)
	}
	got := errOut.String()
	if !strings.Contains(got, "web") || !strings.Contains(got, "not written") {
		t.Errorf("stderr = %q, want it to name web and why", got)
	}
	if strings.Contains(got, "docs") {
		t.Errorf("stderr = %q, want nothing about a runner that writes no report", got)
	}
}

// Every declared component belongs to exactly one shard, so two documents
// reporting test counts for one component mean two jobs ran the same work.
// The fold keeps the first and does not pretend to arbitrate, the rule a
// measured entry beating a carried one already follows.
func TestFoldingKeepsOneShardsTestCountsPerComponent(t *testing.T) {
	first := contract.Measurements{Tree: "t1", Tests: map[string]contract.Counts{
		"api": {Total: 12, Failed: 1},
	}}
	second := contract.Measurements{Tree: "t1", Tests: map[string]contract.Counts{
		"api": {Total: 99, Failed: 0},
		"web": {Total: 7},
	}}
	got, err := foldMeasurements([]contract.Measurements{first, second})
	if err != nil {
		t.Fatalf("foldMeasurements: %v", err)
	}
	if got.Tests["api"] != (contract.Counts{Total: 12, Failed: 1}) {
		t.Errorf("api = %+v, want the first shard's counts", got.Tests["api"])
	}
	// A component only one shard ran still contributes: the counts are a union
	// across shards, not an intersection.
	if got.Tests["web"] != (contract.Counts{Total: 7}) {
		t.Errorf("web = %+v, want the one shard that ran it to contribute", got.Tests["web"])
	}
}

// A fold of documents that carry no counts leaves none, rather than an empty
// map that would render as a run in which every component reported nought
// tests.
func TestFoldingCarriesNoTestCountsWhenNoShardReported(t *testing.T) {
	got, err := foldMeasurements([]contract.Measurements{
		{Tree: "t1", Components: map[string]contract.ComponentMeasurement{"api": {Entry: producing(5, 10, "go 1.26")}}},
	})
	if err != nil {
		t.Fatalf("foldMeasurements: %v", err)
	}
	if got.Tests != nil {
		t.Errorf("Tests = %+v, want nothing at all", got.Tests)
	}
}

// measurementsGolden is the document measurementsGoldenRun writes, byte for
// byte, with the ruleset identity it is stamped with filled in last.
// `lydite test merge` and `lydite test record` read it, in a later job and from
// a binary that may be built from another commit, so its shape is a contract
// rather than an implementation detail. The identity is a format verb because
// its version is the running binary's own.
const measurementsGolden = `{
  "tree": "4b8e9bc",
  "components": {
    "api": {
      "covered": 91,
      "total": 100,
      "producer": "go 1.26.6",
      "unanchored": {
        "covered": 90,
        "total": 100
      },
      "patch": {
        "hit": 3,
        "total": 4
      },
      "base": {
        "covered": 91,
        "total": 100,
        "producer": "go 1.26.6"
      },
      "crap": {
        "above": 1,
        "worst": 41.5,
        "producer": "go 1.26.6"
      }
    },
    "sdk": {
      "covered": 30,
      "total": 40,
      "producer": "go 1.26.6",
      "carried": true,
      "base": {
        "covered": 30,
        "total": 40,
        "producer": "go 1.26.6"
      },
      "crap": {
        "above": 0,
        "worst": 12,
        "producer": "go 1.26.6"
      }
    },
    "web": {
      "covered": 45,
      "total": 60,
      "producer": "vitest 4.1.11, @vitest/coverage-v8 4.1.11"
    }
  },
  "gated": true,
  "tests": {
    "api": {
      "total": 12,
      "failed": 0,
      "skipped": 1
    },
    "web": {
      "total": 7,
      "failed": 2,
      "skipped": 0
    }
  },
  "ruleset": {
    "version": "%s",
    "hash": "%s"
  }
}
`

// measurementsGoldenRun is one run's measurements, and what it would record,
// covering every field the document can carry: a measured entry anchored
// back to a tolerated dip, a measured entry whose baseline another instrument
// took, a carried entry and its carried score, a patch count, and the test
// counts of a suite that failed.
func measurementsGoldenRun() contract.Measurements {
	ms := []measurement{
		{Name: "api", Dir: "api", Lang: runner.Go, Lines: contract.LineCount{Covered: 90, Total: 100},
			Producer: "go 1.26.6", CRAP: crap.Report{Scored: 4, Over: []crap.Function{{Name: "Parse"}}, Worst: 41.5},
			Tests: &contract.Counts{Total: 12, Skipped: 1}},
		{Name: "web", Dir: "web", Lang: runner.TypeScript, Lines: contract.LineCount{Covered: 45, Total: 60},
			Producer: "vitest 4.1.11, @vitest/coverage-v8 4.1.11", CRAPWhy: "the coverage report describes no function to score",
			Tests: &contract.Counts{Total: 7, Failed: 2}},
		{Name: "sdk", Dir: "sdk", Lang: runner.Go, Why: "the component was not selected for this run",
			CRAPWhy: "the component was not selected for this run", Carryable: true, Unselected: true},
	}
	anchor := gitstate.Snapshot{
		Coverage: gitstate.Baseline{
			"api": producing(91, 100, "go 1.26.6"),
			"web": producing(40, 60, "vitest 3.2.7, @vitest/coverage-v8 3.2.7"),
			"sdk": producing(30, 40, "go 1.26.6"),
		},
		CRAP: gitstate.CRAPBaseline{"sdk": {Above: 0, Worst: 12, Producer: "go 1.26.6"}},
	}
	record := gitstate.Baseline{"api": ms[0].Entry(), "web": ms[1].Entry(), "sdk": anchor.Coverage["sdk"]}
	carried := map[string]bool{"sdk": true}
	scores := testmeasure.CRAPRecord(ms, record, carried, anchor.CRAP)
	anchored := withToleratedDipsRestored(record, anchor.Coverage, 2)
	parts := []patchPart{{Name: "api", Lang: runner.Go, Hit: 3, Total: 4, Base: anchor.Coverage["api"].LineCount}}
	return measurementsFrom("4b8e9bc", anchored, record, carried, scores, nil, anchor.Coverage, true, parts, testmeasure.TestCounts(io.Discard, ms))
}

// The document a run writes is the one merge and record parse, and it is
// built from what internal/test/measure computes: each entry, each score, the
// anchoring and the test counts. Pinned byte for byte, so a change to any of
// them that moves the file fails here rather than in a later job parsing it.
func TestTheMeasurementsDocumentKeepsTheShapeItsReadersParse(t *testing.T) {
	root := t.TempDir()
	doc := measurementsGoldenRun()
	if err := writeMeasurements(root, doc); err != nil {
		t.Fatalf("writeMeasurements: %v", err)
	}
	id := rulesetIdentity(root, io.Discard)
	if id == nil {
		t.Fatal("the ruleset identity of the run's root did not resolve")
	}
	doc.Ruleset = id
	got, err := os.ReadFile(measurementsPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf(measurementsGolden, id.Version, id.Hash); string(got) != want {
		t.Errorf("measurements.json =\n%s\nwant\n%s", got, want)
	}
	read, err := readMeasurements(reportsDir(root))
	if err != nil {
		t.Fatalf("readMeasurements: %v", err)
	}
	if !reflect.DeepEqual(read, doc) {
		t.Errorf("read back %+v, want %+v", read, doc)
	}
}

// A run's measurements name the ruleset of the root they were taken under,
// whatever the document handed to the writer said.
func TestWrittenMeasurementsNameTheRulesetOfTheirRoot(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".lydite/components.yml", "components:\n  - name: api\n    dir: api\n    runner: go-test\n")
	write(t, root, "api/.keep", "")
	doc := contract.Measurements{Tree: "deadbeef", Ruleset: &contract.Identity{Version: "v0", Hash: "sha256:stale"}}
	if err := writeMeasurements(root, doc); err != nil {
		t.Fatal(err)
	}
	read, err := readMeasurements(reportsDir(root))
	if err != nil {
		t.Fatal(err)
	}
	want := rulesetIdentity(root, io.Discard)
	if want == nil {
		t.Fatal("the ruleset identity of the run's root did not resolve")
	}
	if !reflect.DeepEqual(read.Ruleset, want) {
		t.Errorf("ruleset = %+v, want %+v", read.Ruleset, want)
	}
}

// The fold names a ruleset only where every shard names the same one. Shards
// that disagree, or one that names none, still fold — each number is still
// what its shard measured — and the fold names no ruleset at all.
func TestTheMeasurementsFoldCarriesTheRulesetOnlyWhereEveryShardAgrees(t *testing.T) {
	id := &contract.Identity{Version: "v1.2.3", Hash: "sha256:abc"}
	other := &contract.Identity{Version: "v1.2.4", Hash: "sha256:abc"}
	for _, c := range []struct {
		name string
		ids  []*contract.Identity
		want *contract.Identity
	}{
		{"agreeing", []*contract.Identity{id, {Version: id.Version, Hash: id.Hash}}, id},
		{"disagreeing", []*contract.Identity{id, other}, nil},
		{"one absent", []*contract.Identity{nil, id}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := foldMeasurements([]contract.Measurements{
				{Tree: "t1", Ruleset: c.ids[0], Components: map[string]contract.ComponentMeasurement{"api": {Entry: producing(5, 10, "go 1.26")}}},
				{Tree: "t1", Ruleset: c.ids[1], Components: map[string]contract.ComponentMeasurement{"web": {Entry: producing(1, 2, "go 1.26")}}},
			})
			if err != nil {
				t.Fatalf("the fold refused: %v", err)
			}
			if !reflect.DeepEqual(got.Ruleset, c.want) {
				t.Errorf("ruleset = %+v, want %+v", got.Ruleset, c.want)
			}
			if len(got.Components) != 2 {
				t.Errorf("the fold holds %+v, want both shards' entries", got.Components)
			}
		})
	}
}

// A component's functions above the gate ride on its entry beside the score,
// and the baseline entry stays what it was without them: only a measured
// component with something above the gate has a list.
func TestMeasurementsCarryTheFunctionsAboveTheGateBesideTheScore(t *testing.T) {
	record := gitstate.Baseline{"over": producing(1, 2, "go 1.26.6"), "clean": producing(1, 2, "go 1.26.6"), "kept": producing(1, 2, "go 1.26.6")}
	scores := gitstate.CRAPBaseline{
		"over":  {Above: 1, Worst: 30, Producer: "go 1.26.6"},
		"clean": {Above: 0, Worst: 3, Producer: "go 1.26.6"},
		"kept":  {Above: 2, Worst: 9, Producer: "go 1.26.6"},
	}
	fns := map[string][]contract.CRAPFunction{"over": {{Name: "Parse", File: "a.go", Line: 3, Complexity: 9, Covered: 1, Total: 8, Score: 30}}}
	withList := measurementsFrom("tree", record, record, map[string]bool{"kept": true}, scores, fns, nil, true, nil, nil)
	without := measurementsFrom("tree", record, record, map[string]bool{"kept": true}, scores, nil, nil, true, nil, nil)

	if got := withList.Components["over"].CRAPFunctions; !reflect.DeepEqual(got, fns["over"]) {
		t.Errorf("over lists %+v, want %+v", got, fns["over"])
	}
	for _, name := range []string{"clean", "kept"} {
		if got := withList.Components[name].CRAPFunctions; got != nil {
			t.Errorf("%s lists %+v, want none", name, got)
		}
	}
	for name, e := range withList.Components {
		if !reflect.DeepEqual(*e.CRAP, *without.Components[name].CRAP) {
			t.Errorf("%s: the baseline entry moved with the list: %+v vs %+v", name, *e.CRAP, *without.Components[name].CRAP)
		}
	}
	if !reflect.DeepEqual(snapshot(withList).CRAP, snapshot(without).CRAP) {
		t.Error("the stored CRAP baseline differs once the list is present")
	}
}

// Folding two shards keeps each component's list.
func TestTheFoldKeepsEachShardsCRAPFunctions(t *testing.T) {
	a := contract.CRAPFunction{Name: "A"}
	b := contract.CRAPFunction{Name: "B"}
	one := contract.Measurements{Tree: "t", Components: map[string]contract.ComponentMeasurement{
		"api": {Entry: producing(1, 2, "go 1.26.6"), CRAPFunctions: []contract.CRAPFunction{a}}}}
	two := contract.Measurements{Tree: "t", Components: map[string]contract.ComponentMeasurement{
		"web": {Entry: producing(1, 2, "go 1.26.6"), CRAPFunctions: []contract.CRAPFunction{b}}}}
	got, err := foldMeasurements([]contract.Measurements{one, two})
	if err != nil {
		t.Fatalf("foldMeasurements: %v", err)
	}
	if !reflect.DeepEqual(got.Components["api"].CRAPFunctions, []contract.CRAPFunction{a}) ||
		!reflect.DeepEqual(got.Components["web"].CRAPFunctions, []contract.CRAPFunction{b}) {
		t.Errorf("fold = %+v", got.Components)
	}
}
