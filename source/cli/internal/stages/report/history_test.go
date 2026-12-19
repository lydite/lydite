package reportstages

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/ledger"
)

// records are n entries for main, a day apart from day0, each padded so its
// JSON is roughly size bytes.
func records(n, size int, day0 time.Time) []contract.Record {
	recs := make([]contract.Record, n)
	for i := range recs {
		recs[i] = contract.Record{
			Kind:   contract.KindEntry,
			At:     day0.AddDate(0, 0, i),
			Commit: fmt.Sprintf("%040d", i),
			Branch: "main",
			Tree:   strings.Repeat("t", size),
		}
	}
	return recs
}

func TestTheWindowIsTheNewestSuffixThatFitsTheBudget(t *testing.T) {
	day0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	recs := records(100, 10<<10, day0)
	kept, w := window(recs, WindowBudget)

	if len(kept) == 0 || len(kept) == len(recs) {
		t.Fatalf("kept %d of %d, want a strict suffix", len(kept), len(recs))
	}
	dropped := len(recs) - len(kept)
	if w.Kept != len(kept) || w.Dropped != dropped || !w.Truncated {
		t.Fatalf("window = %+v, want kept %d, dropped %d, truncated", w, len(kept), dropped)
	}
	if w.Start == nil || !w.Start.Equal(day0.AddDate(0, 0, dropped)) {
		t.Fatalf("start = %v, want the earliest kept record's time %v", w.Start, day0.AddDate(0, 0, dropped))
	}
	if kept[len(kept)-1].Commit != recs[len(recs)-1].Commit {
		t.Fatal("the newest record was not kept")
	}

	encoded, err := json.Marshal(kept)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > WindowBudget {
		t.Fatalf("the kept ledger is %d bytes, over the %d budget", len(encoded), WindowBudget)
	}
	with, err := json.Marshal(recs[dropped-1:])
	if err != nil {
		t.Fatal(err)
	}
	if len(with) <= WindowBudget {
		t.Fatalf("the next older record would still fit (%d bytes), so it was dropped for nothing", len(with))
	}
}

func TestAHistoryWithinTheBudgetIsKeptWhole(t *testing.T) {
	recs := records(3, 10, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	kept, w := window(recs, WindowBudget)
	if len(kept) != 3 || w.Truncated || w.Dropped != 0 || w.Start == nil || !w.Start.Equal(recs[0].At) {
		t.Fatalf("kept %d, window %+v", len(kept), w)
	}
}

func TestARecordOverTheBudgetIsDroppedNotCut(t *testing.T) {
	recs := records(1, WindowBudget, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	kept, w := window(recs, WindowBudget)
	if len(kept) != 0 || w.Start != nil || !w.Truncated || w.Dropped != 1 {
		t.Fatalf("kept %d, window %+v", len(kept), w)
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// repo is a repository on main with one commit and, when ledgerLines is not
// empty, a lydite branch whose ledger holds them.
func repo(t *testing.T, ledgerLines string) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main", ".")
	git(t, dir, "config", "user.email", "t@t")
	git(t, dir, "config", "user.name", "t")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "base")
	if ledgerLines != "" {
		git(t, dir, "checkout", "-q", "--orphan", "state")
		p := filepath.Join(dir, filepath.FromSlash(ledger.Dir), "2026-01.ndjson")
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(ledgerLines), 0o600); err != nil {
			t.Fatal(err)
		}
		git(t, dir, "add", "-A")
		git(t, dir, "commit", "-q", "-m", "state")
		git(t, dir, "branch", "-q", "-M", "lydite")
		git(t, dir, "checkout", "-q", "main")
	}
	return dir
}

func TestLocateReadsTheBranchAndBaseOffline(t *testing.T) {
	dir := repo(t, "")
	git(t, dir, "checkout", "-q", "-b", "feature")
	out, err := Locate(context.Background(), LocateIn{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if out.Branch != "feature" || out.Base != "main" || len(out.Commit) != 40 {
		t.Fatalf("located %+v", out)
	}
}

func TestAMissingRefIsItsOwnState(t *testing.T) {
	out, err := ReadHistory(context.Background(), ReadHistoryIn{Dir: repo(t, ""), Branch: "feature", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main", "feature"} {
		if b := out.Branches[name]; b.State != contract.HistoryNoRef || b.Window != nil || b.Ledger != nil {
			t.Errorf("%s = %+v, want no-ref with no window", name, b)
		}
	}
}

func TestAReadHistoryIsWindowed(t *testing.T) {
	dir := repo(t, `{"kind":"entry","at":"2026-01-02T00:00:00Z","commit":"b","branch":"main"}`+"\n"+
		`{"kind":"entry","at":"2026-01-01T00:00:00Z","commit":"a","branch":"main"}`+"\n")
	out, err := ReadHistory(context.Background(), ReadHistoryIn{Dir: dir, Branch: "main", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	b := out.Branches["main"]
	if len(out.Branches) != 1 || b.State != contract.HistoryRead || len(b.Ledger) != 2 || b.Window == nil || b.Window.Kept != 2 {
		t.Fatalf("branches = %+v", out.Branches)
	}
	if !b.Window.Start.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("start = %v", b.Window.Start)
	}
}

func TestTheBaseCommitIsResolvedOffline(t *testing.T) {
	dir := repo(t, "")
	ctx := context.Background()
	onBase, err := Locate(ctx, LocateIn{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if onBase.BaseCommit == "" || onBase.BaseCommit != onBase.Commit {
		t.Fatalf("on the base branch, base commit = %q, want its tip %q", onBase.BaseCommit, onBase.Commit)
	}
	git(t, dir, "checkout", "-q", "-b", "feature")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "change")
	onFeature, err := Locate(ctx, LocateIn{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if onFeature.BaseCommit != onBase.Commit || onFeature.Commit == onBase.Commit {
		t.Fatalf("on a feature branch, located %+v, want the merge-base %s", onFeature, onBase.Commit)
	}
	git(t, dir, "branch", "-q", "master")
	if both, _ := Locate(ctx, LocateIn{Dir: dir}); both.Base != "" || both.BaseCommit != "" {
		t.Fatalf("with main and master both held, located %+v, want no base", both)
	}
}

func TestTheComparisonIsItsOwnStateForEachOutcome(t *testing.T) {
	dir := repo(t, `{"kind":"entry","at":"2026-01-01T00:00:00Z","commit":"a","branch":"main"}`+"\n"+
		`{"kind":"gap","at":"2026-01-02T00:00:00Z","commit":"g","branch":"main"}`+"\n")
	for commit, want := range map[string]contract.ComparisonState{
		"a": contract.ComparisonRecorded,
		"g": contract.ComparisonNoRecord,
		"z": contract.ComparisonNoRecord,
		"":  contract.ComparisonUnresolved,
	} {
		out, err := ReadHistory(context.Background(), ReadHistoryIn{Dir: dir, Branch: "feature", Base: "main", BaseCommit: commit})
		if err != nil {
			t.Fatal(err)
		}
		if out.Comparison.State != want || out.Comparison.BaseCommit != commit {
			t.Errorf("base commit %q: comparison = %+v, want %s", commit, out.Comparison, want)
		}
	}
	out, err := ReadHistory(context.Background(), ReadHistoryIn{Dir: dir, Branch: "feature"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Comparison.State != contract.ComparisonUnresolved {
		t.Errorf("with no base branch, comparison = %+v, want unresolved", out.Comparison)
	}
}

func TestTheWindowKeepsWhatFitsTheBudgetExactlyAndDropsWhatExceedsItByOneByte(t *testing.T) {
	recs := records(3, 50, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	each := 0
	for _, r := range recs {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if each != 0 && len(data)+1 != each {
			t.Fatal("the records are not the same size")
		}
		each = len(data) + 1
	}
	for name, c := range map[string]struct{ budget, kept int }{
		"none fit":            {each - 1, 0},
		"exactly one":         {each, 1},
		"one byte short of 2": {2*each - 1, 1},
		"exactly two":         {2 * each, 2},
		"one byte short of 3": {3*each - 1, 2},
		"exactly all":         {3 * each, 3},
	} {
		t.Run(name, func(t *testing.T) {
			kept, w := window(recs, c.budget)
			if len(kept) != c.kept || w.Kept != c.kept || w.Dropped != 3-c.kept || w.Truncated != (c.kept < 3) {
				t.Fatalf("kept %d, window %+v, want %d kept", len(kept), w, c.kept)
			}
		})
	}
}

func TestAnOpenFindingsSnapshotIsInlinedWithTheBranch(t *testing.T) {
	dir := repo(t, `{"kind":"entry","at":"2026-01-01T00:00:00Z","commit":"a","branch":"main"}`+"\n")
	git(t, dir, "checkout", "-q", "lydite")
	p := filepath.Join(dir, "snapshot", "v1", "main", "findings.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	doc := `{"branch":"main","commit":"abc","at":"2026-01-01T00:00:00Z","part":0,"parts":1,"findings":[]}`
	if err := os.WriteFile(p, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "snapshot")
	git(t, dir, "checkout", "-q", "main")
	out, err := ReadHistory(context.Background(), ReadHistoryIn{Dir: dir, Branch: "main", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	f := out.Branches["main"].Findings
	if f == nil || f.Commit != "abc" || f.Parts != 1 {
		t.Fatalf("findings = %+v", f)
	}
}
