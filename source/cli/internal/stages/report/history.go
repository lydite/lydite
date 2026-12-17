package reportstages

import (
	"context"
	"encoding/json"
	"strings"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/gitstate"
)

// WindowBudget is how many bytes of inlined JSON a branch's ledger may take on
// the page. It bounds the ledger alone, not the page as a whole.
const WindowBudget = 400 << 10

// remote is the remote whose refs name the base branch.
const remote = "origin"

// LocateIn is the checkout a report describes.
type LocateIn struct {
	Dir string
}

// LocateOut is the commit and branch the checkout is on, the branch it is
// measured against, and the base commit on that branch it is compared with.
// Each is empty when the checkout does not say.
type LocateOut struct {
	Commit     string
	Branch     string
	Base       string
	BaseCommit string
}

// Locate reads the checkout's commit, branch and base branch from refs it
// already holds.
//
// gitstate.ResolveBaseSHA is not used: it fetches the base branch and may ask
// the remote for its default, and a report never touches the network.
func Locate(ctx context.Context, in LocateIn) (LocateOut, error) {
	out := LocateOut{Branch: gitstate.CurrentBranch(ctx, in.Dir), Base: baseBranch(ctx, in.Dir)}
	if r := executil.RunQuiet(ctx, in.Dir, "git", "rev-parse", "--verify", "HEAD^{commit}"); r.Ok() {
		out.Commit = strings.TrimSpace(r.Output)
	}
	out.BaseCommit = baseCommit(ctx, in.Dir, out)
	return out, nil
}

// baseCommit is the base branch's tip when the checkout is on it, and
// otherwise the merge-base of HEAD with the base branch as the checkout
// already holds it, the remote's copy first. Empty when neither resolves.
func baseCommit(ctx context.Context, dir string, at LocateOut) string {
	if at.Base == "" || at.Commit == "" {
		return ""
	}
	if at.Branch == at.Base {
		return at.Commit
	}
	for _, ref := range []string{"refs/remotes/" + remote + "/" + at.Base, "refs/heads/" + at.Base} {
		if r := executil.RunQuiet(ctx, dir, "git", "merge-base", "HEAD", ref); r.Ok() {
			return strings.TrimSpace(r.Output)
		}
	}
	return ""
}

// baseBranch is the remote's default branch as the checkout records it, else
// whichever one of main and master the checkout holds, else empty: a checkout
// holding both has not said which is the default.
func baseBranch(ctx context.Context, dir string) string {
	if r := executil.RunQuiet(ctx, dir, "git", "symbolic-ref", "--short", "refs/remotes/"+remote+"/HEAD"); r.Ok() {
		if name := strings.TrimPrefix(strings.TrimSpace(r.Output), remote+"/"); name != "" {
			return name
		}
	}
	var found []string
	for _, name := range []string{"main", "master"} {
		for _, ref := range []string{"refs/remotes/" + remote + "/" + name, "refs/heads/" + name} {
			if executil.RunQuiet(ctx, dir, "git", "show-ref", "--verify", "--quiet", ref).Ok() {
				found = append(found, name)
				break
			}
		}
	}
	if len(found) == 1 {
		return found[0]
	}
	return ""
}

// Branch is one branch's history as the page inlines it.
type Branch struct {
	State contract.HistoryState
	// Detail says why the history is unavailable, when it can.
	Detail string
	// Ledger is the newest records that fit WindowBudget, oldest first, and
	// Window says which part of the history they are. Both are set only for
	// a history that was read.
	Ledger  []contract.Record
	Window  *contract.Window
	Skipped int
	// Findings is the branch's open-findings snapshot, nil when none was
	// recorded.
	Findings *contract.OpenDocument
}

// ReadHistoryIn is the checkout, the branches whose history is read, and the
// base commit looked up in the base branch's.
type ReadHistoryIn struct {
	Dir        string
	Branch     string
	Base       string
	BaseCommit string
}

// ReadHistoryOut is each branch's history, keyed by branch name, and whether
// the base commit is recorded.
type ReadHistoryOut struct {
	Branches   map[string]Branch
	Comparison contract.BaseComparison
}

// ReadHistory reads the base branch's history and, when it is another, the
// checked-out branch's, from the local lydite branch alone. Every way a
// history can be absent is a state, never an error.
func ReadHistory(ctx context.Context, in ReadHistoryIn) (ReadHistoryOut, error) {
	out := ReadHistoryOut{Branches: map[string]Branch{}}
	for _, name := range []string{in.Base, in.Branch} {
		if _, done := out.Branches[name]; name == "" || done {
			continue
		}
		h := gitstate.ReadLocalHistory(ctx, in.Dir, name)
		if name == in.Base {
			out.Comparison = comparison(in.BaseCommit, h)
		}
		b := Branch{State: h.State, Detail: h.Detail}
		if h.State == contract.HistoryRead {
			// The budget bounds each branch's ledger only; the open-findings snapshot and the run's documents are inlined whole.
			b.Ledger, b.Window = window(h.History.Records, WindowBudget)
			b.Skipped = h.History.Skipped
			if h.HasOpen {
				b.Findings = &contract.OpenDocument{
					OpenHeader: contract.OpenHeader{Branch: h.Open.Branch, Commit: h.Open.Commit, At: h.Open.At, Part: 0, Parts: 1},
					Findings:   h.Open.Findings,
				}
			}
		}
		out.Branches[name] = b
	}
	if in.Base == "" {
		out.Comparison = comparison("", gitstate.LocalHistory{})
	}
	return out, nil
}

// comparison says whether base's history holds an entry for commit, searched
// across the whole history rather than the window inlined. A gap names a
// commit too, but measured nothing to compare against, so it is no record.
func comparison(commit string, base gitstate.LocalHistory) contract.BaseComparison {
	if commit == "" {
		return contract.BaseComparison{State: contract.ComparisonUnresolved}
	}
	for _, rec := range base.History.Records {
		if rec.Commit == commit && rec.Kind == contract.KindEntry {
			return contract.BaseComparison{BaseCommit: commit, State: contract.ComparisonRecorded}
		}
	}
	return contract.BaseComparison{BaseCommit: commit, State: contract.ComparisonNoRecord}
}

// window keeps the newest suffix of records whose JSON fits budget, dropping
// whole records from the oldest end and never truncating one. Each record is
// counted as encoding/json writes it, with the comma separating it from the
// next.
func window(records []contract.Record, budget int) ([]contract.Record, *contract.Window) {
	used, first := 0, len(records)
	for first > 0 {
		data, err := json.Marshal(records[first-1])
		if err != nil || used+len(data)+1 > budget {
			break
		}
		used += len(data) + 1
		first--
	}
	kept := records[first:]
	w := &contract.Window{Truncated: first > 0, Kept: len(kept), Dropped: first}
	if len(kept) > 0 {
		start := kept[0].At
		w.Start = &start
	}
	return kept, w
}
