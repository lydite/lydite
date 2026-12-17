package gitstate

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/ledger"
)

// snapshotDir is where the open-findings snapshots sit beside the ledger.
const snapshotDir = "snapshot/v1"

// LocalHistory is what a checkout's own copy of the lydite branch holds for
// one branch name. State says which outcome it is; History and Open are only
// meaningful when State is contract.HistoryRead, and Detail only when it is
// contract.HistoryUnavailable.
type LocalHistory struct {
	State   contract.HistoryState
	Detail  string
	History ledger.History
	// Open is the branch's open-findings snapshot, and HasOpen whether one
	// was recorded.
	Open    ledger.OpenFindings
	HasOpen bool
}

// ReadLocalHistory reads branch's history from the checkout's refs/heads/lydite,
// else refs/remotes/origin/lydite, and never touches the network: a ref the
// checkout did not fetch reads as no ref. A ref with no history directory is
// no history, and any other failure is unavailable, never an empty history.
func ReadLocalHistory(ctx context.Context, dir, branch string) LocalHistory {
	for _, ref := range []string{"refs/heads/" + BranchName, "refs/remotes/origin/" + BranchName} {
		r := executil.RunQuiet(ctx, dir, "git", "show-ref", "--verify", "--quiet", ref)
		if code, ok := r.ExitStatus(); ok && code == 1 {
			continue
		}
		if !r.Ok() {
			return unavailable(r.Err, r.Stderr)
		}
		return readRef(ctx, dir, ref, branch)
	}
	return LocalHistory{State: contract.HistoryNoRef}
}

func unavailable(err error, detail string) LocalHistory {
	if d := strings.TrimSpace(detail); d != "" {
		return LocalHistory{State: contract.HistoryUnavailable, Detail: d}
	}
	return LocalHistory{State: contract.HistoryUnavailable, Detail: err.Error()}
}

func readRef(ctx context.Context, dir, ref, branch string) LocalHistory {
	// git archive errors on a pathspec the tree lacks, so the paths are
	// tested first.
	r := executil.RunQuiet(ctx, dir, "git", "ls-tree", "--name-only", ref, ledger.Dir, snapshotDir)
	if !r.Ok() {
		return unavailable(r.Err, r.Stderr)
	}
	var paths []string
	hasHistory := false
	for _, p := range strings.Fields(r.Output) {
		paths = append(paths, p)
		hasHistory = hasHistory || p == ledger.Dir
	}
	if !hasHistory {
		return LocalHistory{State: contract.HistoryNoHistory}
	}

	tmp, err := os.MkdirTemp("", "lydite-history-")
	if err != nil {
		return unavailable(err, "")
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	archive := filepath.Join(tmp, "history.tar")
	root := filepath.Join(tmp, "tree")
	if err := os.Mkdir(root, 0o700); err != nil {
		return unavailable(err, "")
	}
	args := append([]string{"archive", "--format=tar", "-o", archive, ref}, paths...)
	if r := executil.RunQuiet(ctx, dir, "git", args...); !r.Ok() {
		return unavailable(r.Err, r.Stderr)
	}
	if err := extract(archive, root); err != nil {
		return unavailable(err, "")
	}

	h, err := ledger.ReadHistory(root, branch)
	if err != nil {
		return unavailable(err, "")
	}
	open, hasOpen, err := ledger.ReadOpenFindings(root, branch)
	if err != nil {
		return unavailable(err, "")
	}
	return LocalHistory{State: contract.HistoryRead, History: h, Open: open, HasOpen: hasOpen}
}

// extract unpacks the tar at archive under dir, refusing any entry that
// resolves outside it.
func extract(archive, dir string) error {
	f, err := os.Open(filepath.Clean(archive))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	tr := tar.NewReader(f)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := path.Clean(hdr.Name)
		switch hdr.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o700)
		case tar.TypeReg:
			if err = root.MkdirAll(path.Dir(name), 0o700); err != nil {
				return err
			}
			err = copyEntry(root, name, tr)
		case tar.TypeXGlobalHeader:
		default:
			err = fmt.Errorf("unexpected archive entry %q", hdr.Name)
		}
		if err != nil {
			return err
		}
	}
}

func copyEntry(root *os.Root, name string, r io.Reader) error {
	out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, r); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
