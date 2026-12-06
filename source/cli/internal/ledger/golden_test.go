package ledger_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/ledger"
)

// update rewrites testdata/golden and testdata/derived from the ledger's
// current output instead of comparing against them:
// go test ./internal/ledger -run Golden -update.
var update = flag.Bool("update", false, "rewrite testdata/golden and testdata/derived from the ledger's output")

const (
	goldenDir  = "testdata/golden"
	derivedDir = "testdata/derived"
)

// TestGoldenLedgerTrees pins the bytes ledger.Append and
// ledger.EncodeOpenFindings produce, and what the read side derives from them.
// Each subdirectory of testdata/golden is one scenario, a complete
// worktree-shaped tree, and testdata/derived/<scenario>.json is the answer
// ledger.ReadHistory, Breaks, OpenFindings, Series and AgainstBase give over
// it, with the run a scenario compares against its branch's latest entry.
// `@lydite/sdk`, the TypeScript reader in the source/web workspace, reads
// both as its fixtures and must reproduce every derived answer, so the trees
// are the writer's own output and never hand-written ledger lines. The one line
// not produced by Append is the garbage line the unparseable-line scenario
// appends to a partition Append wrote, since the writer cannot produce an
// unparseable line.
//
// The expectations live outside testdata/golden because -update deletes and
// rewrites that whole tree, and a run's measurements travel inside its
// scenario's expectation because a golden tree holds ledger files only —
// internal/contract decodes every file in one as the ledger type it is. The
// derived answers hold integers, booleans and strings only: a
// ratio's float text differs between Go and JavaScript, so a reader computes
// one from the counts rather than comparing it.
//
// Every input is fixed (UTC times, SHAs, fingerprints), so regenerating
// changes nothing unless the writer's or the reader's output did.
func TestGoldenLedgerTrees(t *testing.T) {
	built := t.TempDir()
	trees := filepath.Join(built, "golden")
	derived := filepath.Join(built, "derived")
	if err := os.MkdirAll(derived, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, sc := range goldenScenarios() {
		root := filepath.Join(trees, sc.name)
		if err := os.MkdirAll(root, 0o750); err != nil {
			t.Fatal(err)
		}
		sc.build(t, root)
		writeDerived(t, root, sc.run, filepath.Join(derived, sc.name+".json"))
	}

	if *update {
		for _, dir := range []string{goldenDir, derivedDir} {
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
		}
		copyTree(t, trees, goldenDir)
		copyTree(t, derived, derivedDir)
		return
	}
	compareTrees(t, goldenDir, trees)
	compareTrees(t, derivedDir, derived)
}

// derivedScenario is what testdata/derived/<scenario>.json holds.
type derivedScenario struct {
	// Skipped is how many partition lines would not parse, across every
	// branch.
	Skipped int `json:"skipped"`
	// Branches is each branch the partitions name a record for.
	Branches map[string]derivedBranch `json:"branches"`
	// Measurements is the run the scenario compares with the latest entry of
	// its only branch, and is absent when the scenario compares none. It is
	// the input AgainstBase answers over, not an answer.
	Measurements *contract.Measurements `json:"measurements,omitempty"`
	// AgainstBase is that comparison, absent beside an absent Measurements.
	AgainstBase map[string]ledger.Comparison `json:"against_base,omitempty"`
}

type derivedBranch struct {
	Breaks       []ledger.Break     `json:"breaks"`
	OpenFindings []ledger.OpenClaim `json:"open_findings"`
	Series       []ledger.Point     `json:"series"`
}

// writeDerived derives every answer the read side gives over the tree at root,
// and over run when there is one, and writes it to path.
func writeDerived(t *testing.T, root string, run *contract.Measurements, path string) {
	t.Helper()
	doc := derivedScenario{Branches: map[string]derivedBranch{}}
	var latest map[string]contract.Record
	for _, branch := range recordedBranches(t, root) {
		h, err := ledger.ReadHistory(root, branch)
		if err != nil {
			t.Fatal(err)
		}
		doc.Skipped = h.Skipped
		breaks := h.Breaks()
		if breaks == nil {
			breaks = []ledger.Break{}
		}
		doc.Branches[branch] = derivedBranch{Breaks: breaks, OpenFindings: h.OpenFindings(), Series: h.Series()}
		for i := len(h.Records) - 1; i >= 0; i-- {
			if h.Records[i].Kind == contract.KindEntry {
				if latest == nil {
					latest = map[string]contract.Record{}
				}
				latest[branch] = h.Records[i]
				break
			}
		}
	}

	if run != nil {
		if len(latest) != 1 {
			t.Fatalf("%s compares a run beside %d branches with an entry, want exactly 1", root, len(latest))
		}
		doc.Measurements = run
		for _, base := range latest {
			doc.AgainstBase = ledger.AgainstBase(*run, base)
		}
	}

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// recordedBranches is every branch a parseable partition line under root
// names, sorted.
func recordedBranches(t *testing.T, root string) []string {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(ledger.Dir))
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".ndjson") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range bytes.Split(data, []byte("\n")) {
			var rec struct {
				Branch string `json:"branch"`
			}
			if json.Unmarshal(line, &rec) == nil && rec.Branch != "" {
				seen[rec.Branch] = true
			}
		}
	}
	branches := make([]string, 0, len(seen))
	for b := range seen {
		branches = append(branches, b)
	}
	sort.Strings(branches)
	return branches
}

type goldenScenario struct {
	name  string
	build func(t *testing.T, root string)
	// run is the measurements the scenario compares with its branch's latest
	// entry, nil for a scenario that compares none.
	run *contract.Measurements
}

func goldenScenarios() []goldenScenario {
	return []goldenScenario{
		{name: "rolled-partition", build: buildRolledPartition},
		{name: "unparseable-line", build: buildUnparseableLine},
		{name: "out-of-order-resolve", build: buildOutOfOrderResolve},
		{name: "gap-and-gap-only-day", build: buildGap},
		{name: "release-branch", build: buildReleaseBranch},
		{name: "snapshot-complete", build: buildSnapshotComplete},
		{name: "snapshot-multipart", build: buildSnapshotMultipart},
		{name: "snapshot-lagging", build: buildSnapshotLagging},
		{name: "snapshot-identity-only", build: buildSnapshotIdentityOnly},
		{name: "ruleset-identity", build: buildRulesetIdentity},
		{name: "parent-mismatch", build: buildParentMismatch},
		{name: "run-against-base", build: buildRunAgainstBase, run: runAgainstBase()},
	}
}

func day(month time.Month, d, hour int) time.Time {
	return time.Date(2026, month, d, hour, 0, 0, 0, time.UTC)
}

func sha(n int) string { return fmt.Sprintf("%040x", n*7919+1) }

func fingerprint(n int) string { return fmt.Sprintf("%016x", uint64(n)*0x9e3779b97f4a7c15) }

func scalars(covered int) map[string]contract.Component {
	return map[string]contract.Component{
		"api": {
			Coverage: &contract.Lines{Covered: covered, Total: 1000},
			CRAP:     &contract.CRAP{Above: 2, Worst: 31.5},
			Tests:    &contract.Counts{Total: 120, Failed: 0, Skipped: 3},
			Findings: map[string]int{"gosec": 1, "govulncheck": 0},
			Producer: "go-test",
		},
		"web": {
			Coverage: &contract.Lines{Covered: covered / 2, Total: 400},
			Tests:    &contract.Counts{Total: 40},
			Findings: map[string]int{"biome": 2},
			Producer: "vitest",
		},
	}
}

func entry(at time.Time, commit, parent, branch string, covered int, events ...contract.FindingEvent) contract.Record {
	return contract.Record{
		Kind:          contract.KindEntry,
		At:            at,
		Commit:        commit,
		Parent:        parent,
		Tree:          "t" + commit[1:],
		Branch:        branch,
		Components:    scalars(covered),
		RootFindings:  map[string]int{"semgrep": 1},
		FindingEvents: events,
	}
}

func event(tr contract.FindingTransition, n int) contract.FindingEvent {
	return contract.FindingEvent{
		Transition:  tr,
		Fingerprint: fingerprint(n),
		Gate:        "gosec",
		Component:   "api",
		Path:        fmt.Sprintf("internal/handler/file%d.go", n),
		Rule:        "G104",
	}
}

func appendAll(t *testing.T, root string, recs ...contract.Record) {
	t.Helper()
	for _, rec := range recs {
		if _, _, err := ledger.Append(root, []contract.Record{rec}); err != nil {
			t.Fatal(err)
		}
	}
}

func writeSnapshot(t *testing.T, root string, o ledger.OpenFindings) int {
	t.Helper()
	parts, err := ledger.EncodeOpenFindings(o)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range parts {
		full := filepath.Join(root, filepath.FromSlash(p.Path))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, p.Data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return len(parts)
}

// buildRolledPartition fills September's first part so the next record rolls
// into 2026-09.1.ndjson, and a later one follows it there.
func buildRolledPartition(t *testing.T, root string) {
	const fill = 880 * 1024
	big := entry(day(time.September, 1, 9), sha(1), sha(0), "main", 700)
	for n := 0; ; n++ {
		b, err := json.Marshal(big)
		if err != nil {
			t.Fatal(err)
		}
		if len(b) >= fill {
			break
		}
		big.FindingEvents = append(big.FindingEvents, event(contract.FindingAppeared, n))
	}
	next := entry(day(time.September, 2, 9), sha(2), sha(1), "main", 710)
	for n := 0; n < 300; n++ {
		next.FindingEvents = append(next.FindingEvents, event(contract.FindingResolved, n))
	}
	appendAll(t, root, big, next,
		entry(day(time.September, 3, 9), sha(3), sha(2), "main", 720))
}

// buildUnparseableLine appends a line no reader can parse between two records
// Append wrote.
func buildUnparseableLine(t *testing.T, root string) {
	appendAll(t, root, entry(day(time.September, 1, 9), sha(1), sha(0), "main", 700))
	part := filepath.Join(root, "history", "v1", "2026-09.ndjson")
	f, err := os.OpenFile(part, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("{\"kind\":\"entry\",\"commit\":\"not a complete reco\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	appendAll(t, root, entry(day(time.September, 2, 9), sha(2), sha(1), "main", 710))
}

// buildOutOfOrderResolve appends a resolution before the appearance it
// resolves, and an older commit after a newer one on the same day.
func buildOutOfOrderResolve(t *testing.T, root string) {
	appendAll(t, root,
		entry(day(time.September, 5, 15), sha(3), sha(2), "main", 730, event(contract.FindingResolved, 1)),
		entry(day(time.September, 5, 9), sha(2), sha(1), "main", 720, event(contract.FindingAppeared, 1), event(contract.FindingAppeared, 2)),
		entry(day(time.September, 4, 9), sha(1), sha(0), "main", 710),
	)
}

// buildGap records a gap beside its entry, and a gap on a day that holds no
// entry at all.
func buildGap(t *testing.T, root string) {
	gap := func(at time.Time, commit string, from string, missing int, reason string) contract.Record {
		return contract.Record{
			Kind:   contract.KindGap,
			At:     at,
			Commit: commit,
			Branch: "main",
			Gap:    &contract.Gap{From: from, Missing: missing, Reason: reason},
		}
	}
	appendAll(t, root,
		entry(day(time.September, 1, 9), sha(1), sha(0), "main", 700),
		entry(day(time.September, 2, 9), sha(5), sha(4), "main", 720),
		gap(day(time.September, 2, 9), sha(5), sha(1), 3, "3 commits between the previous recording and this one were never recorded"),
		gap(day(time.September, 3, 9), sha(6), "", 0, "no earlier recording within the lookback window, so the width of the break is unknown"),
		entry(day(time.September, 4, 9), sha(7), sha(6), "main", 730),
	)
}

// buildReleaseBranch records the same month for a default and a nested branch,
// and snapshots the nested one.
func buildReleaseBranch(t *testing.T, root string) {
	appendAll(t, root,
		entry(day(time.September, 1, 9), sha(1), sha(0), "main", 700, event(contract.FindingAppeared, 1)),
		entry(day(time.September, 1, 9), sha(1), sha(0), "release/1.x", 690, event(contract.FindingAppeared, 1)),
		entry(day(time.September, 2, 9), sha(2), sha(1), "main", 710),
		entry(day(time.September, 2, 12), sha(3), sha(1), "release/1.x", 695),
	)
	writeSnapshot(t, root, ledger.OpenFindings{
		Branch: "release/1.x",
		Commit: sha(3),
		At:     day(time.September, 2, 12),
		Findings: []contract.OpenFinding{{
			Gate: "gosec", Component: "api", Path: "internal/handler/file1.go", Line: 12,
			Rule: "G104", Severity: "medium", Message: "errors unhandled", Fingerprint: fingerprint(1),
		}},
	})
}

func fullFinding(n int) contract.OpenFinding {
	return contract.OpenFinding{
		Gate:        "gosec",
		Component:   "api",
		Path:        fmt.Sprintf("internal/handler/file%d.go", n),
		Line:        10 + n,
		EndLine:     12 + n,
		Rule:        "G104",
		Severity:    "medium",
		Message:     "errors unhandled",
		Ordinal:     n % 3,
		Fingerprint: fingerprint(n),
	}
}

func buildSnapshotComplete(t *testing.T, root string) {
	appendAll(t, root, entry(day(time.September, 1, 9), sha(1), sha(0), "main", 700,
		event(contract.FindingAppeared, 1), event(contract.FindingAppeared, 2), event(contract.FindingAppeared, 3)))
	n := writeSnapshot(t, root, ledger.OpenFindings{
		Branch:   "main",
		Commit:   sha(1),
		At:       day(time.September, 1, 9),
		Findings: []contract.OpenFinding{fullFinding(3), fullFinding(1), fullFinding(2)},
	})
	if n != 1 {
		t.Fatalf("complete snapshot is %d parts, want 1", n)
	}
}

// buildSnapshotMultipart grows the open set until it no longer fits one part.
func buildSnapshotMultipart(t *testing.T, root string) {
	appendAll(t, root, entry(day(time.September, 1, 9), sha(1), sha(0), "main", 700))
	o := ledger.OpenFindings{Branch: "main", Commit: sha(1), At: day(time.September, 1, 9)}
	for {
		for range 200 {
			o.Findings = append(o.Findings, fullFinding(len(o.Findings)))
		}
		parts, err := ledger.EncodeOpenFindings(o)
		if err != nil {
			t.Fatal(err)
		}
		if len(parts) > 1 {
			break
		}
	}
	if n := writeSnapshot(t, root, o); n != 2 {
		t.Fatalf("multi-part snapshot is %d parts, want 2", n)
	}
}

// buildSnapshotLagging leaves the snapshot at a commit older than the newest
// ledger entry.
func buildSnapshotLagging(t *testing.T, root string) {
	appendAll(t, root,
		entry(day(time.September, 1, 9), sha(1), sha(0), "main", 700, event(contract.FindingAppeared, 1)),
		entry(day(time.September, 3, 9), sha(2), sha(1), "main", 710, event(contract.FindingAppeared, 2)),
	)
	writeSnapshot(t, root, ledger.OpenFindings{
		Branch:   "main",
		Commit:   sha(1),
		At:       day(time.September, 1, 9),
		Findings: []contract.OpenFinding{fullFinding(1)},
	})
}

// buildSnapshotIdentityOnly snapshots findings that carry fingerprint, gate and
// component and nothing else.
func buildSnapshotIdentityOnly(t *testing.T, root string) {
	appendAll(t, root, entry(day(time.September, 1, 9), sha(1), sha(0), "main", 700,
		event(contract.FindingAppeared, 1), event(contract.FindingAppeared, 2)))
	writeSnapshot(t, root, ledger.OpenFindings{
		Branch: "main",
		Commit: sha(1),
		At:     day(time.September, 1, 9),
		Findings: []contract.OpenFinding{
			{Gate: "gosec", Component: "api", Fingerprint: fingerprint(1)},
			{Gate: "biome", Component: "web", Fingerprint: fingerprint(2)},
		},
	})
}

// buildRulesetIdentity records entries naming the ruleset they were measured
// under — one ruleset, then another after a pin moved — beside a gap, which
// names none, and an entry whose documents agreed on none.
func buildRulesetIdentity(t *testing.T, root string) {
	measuredUnder := func(rec contract.Record, version, hash string) contract.Record {
		rec.Ruleset = &contract.Identity{Version: version, Hash: hash}
		return rec
	}
	appendAll(t, root,
		measuredUnder(entry(day(time.September, 1, 9), sha(1), sha(0), "main", 700),
			"v1.4.0", "sha256:"+strings.Repeat("ab", 32)),
		contract.Record{
			Kind: contract.KindGap, At: day(time.September, 3, 9), Commit: sha(4), Parent: sha(3), Branch: "main",
			Gap: &contract.Gap{From: sha(1), Missing: 2, Reason: "2 commit(s) between the last recorded one and this one were never recorded"},
		},
		measuredUnder(entry(day(time.September, 3, 9), sha(4), sha(3), "main", 710),
			"v1.5.0", "sha256:"+strings.Repeat("cd", 32)),
		entry(day(time.September, 4, 9), sha(5), sha(4), "main", 720),
	)
}

// buildParentMismatch records an entry whose parent is not the commit recorded
// before it, with no gap record naming the break.
func buildParentMismatch(t *testing.T, root string) {
	appendAll(t, root,
		entry(day(time.September, 1, 9), sha(1), sha(0), "main", 700, event(contract.FindingAppeared, 1)),
		entry(day(time.September, 2, 9), sha(2), sha(1), "main", 710, event(contract.FindingAppeared, 2)),
		entry(day(time.September, 4, 9), sha(5), sha(4), "main", 720, event(contract.FindingResolved, 1)),
		entry(day(time.September, 5, 9), sha(6), sha(5), "main", 730),
	)
}

// buildRunAgainstBase records a branch whose latest entry runAgainstBase is
// compared with. The entry records a component the run does not measure.
func buildRunAgainstBase(t *testing.T, root string) {
	base := entry(day(time.September, 2, 9), sha(2), sha(1), "main", 720)
	base.Components["cli"] = contract.Component{
		Coverage: &contract.Lines{Covered: 90, Total: 100},
		Producer: "go-test",
	}
	appendAll(t, root,
		entry(day(time.September, 1, 9), sha(1), sha(0), "main", 700),
		base,
	)
}

// runAgainstBase is a run measuring a component on both sides with an anchored
// dip, one whose report counted no line, and one the base never recorded. Every
// CRAP worst score is integral, so its text is the same in Go and JavaScript.
func runAgainstBase() *contract.Measurements {
	return &contract.Measurements{
		Tree: "t" + sha(3)[1:],
		Components: map[string]contract.ComponentMeasurement{
			"api": {
				Entry:      contract.Entry{LineCount: contract.LineCount{Covered: 715, Total: 1000}, Producer: "go-test"},
				Unanchored: &contract.LineCount{Covered: 712, Total: 1000},
				CRAP:       &contract.CRAPEntry{Above: 3, Worst: 42, Producer: "go-test"},
			},
			"web": {
				Entry: contract.Entry{Producer: "vitest"},
			},
			"worker": {
				Entry: contract.Entry{LineCount: contract.LineCount{Covered: 50, Total: 80}, Producer: "go-test"},
				CRAP:  &contract.CRAPEntry{Above: 0, Worst: 4, Producer: "go-test"},
			},
		},
		Tests: map[string]contract.Counts{
			"api":    {Total: 121, Failed: 1, Skipped: 3},
			"web":    {Total: 40},
			"worker": {Total: 9, Skipped: 1},
		},
	}
}

// listFiles returns every regular file under root, slash-separated and sorted.
func listFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	sort.Strings(files)
	return files
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	for _, rel := range listFiles(t, from) {
		data, err := os.ReadFile(filepath.Join(from, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(to, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func compareTrees(t *testing.T, want, got string) {
	t.Helper()
	const hint = "; regenerate with: go test ./internal/ledger -run Golden -update"
	wantFiles, gotFiles := listFiles(t, want), listFiles(t, got)
	wantSet := map[string]bool{}
	for _, f := range wantFiles {
		wantSet[f] = true
	}
	gotSet := map[string]bool{}
	for _, f := range gotFiles {
		gotSet[f] = true
		if !wantSet[f] {
			t.Errorf("the ledger produced %s, which %s does not hold%s", f, want, hint)
		}
	}
	for _, f := range wantFiles {
		if !gotSet[f] {
			t.Errorf("%s/%s is no longer produced by the ledger%s", want, f, hint)
			continue
		}
		a, err := os.ReadFile(filepath.Join(want, filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(got, filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a, b) {
			t.Errorf("%s differs from the ledger's output: %s%s", f, firstDifference(a, b), hint)
		}
	}
}

func firstDifference(want, got []byte) string {
	n := min(len(want), len(got))
	i := 0
	for i < n && want[i] == got[i] {
		i++
	}
	excerpt := func(b []byte) string {
		end := min(i+60, len(b))
		return strings.ReplaceAll(string(b[min(i, len(b)):end]), "\n", `\n`)
	}
	return fmt.Sprintf("%d bytes on disk, %d produced; first difference at byte %d: on disk %q, produced %q",
		len(want), len(got), i, excerpt(want), excerpt(got))
}
