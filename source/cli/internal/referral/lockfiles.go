package referral

import (
	"context"
	"fmt"
	"strings"

	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/gradle"
)

// LostLock is a Gradle lockfile whose change takes dependencies out of what the
// advisory check reads, or may.
type LostLock struct {
	// Path is the lockfile's path, at the base where HEAD does not hold it.
	Path string
	// Reason says what was lost, worded to follow the path.
	Reason string
}

// compareLockfiles reads every touched Gradle lockfile whole at base and at HEAD,
// and answers with those that lost a lock or cannot be compared.
//
// Each path is compared with itself and never across a rename: Gradle finds a
// lockfile by its directory and name, so one that moved locks nothing where it
// was. A lockfile the base does not hold has no lock to lose, and is answered
// only when it cannot be read.
func compareLockfiles(ctx context.Context, dir, base string, touched gitdiff.Paths) ([]LostLock, error) {
	var locks []string
	for _, p := range touched.All {
		if gradle.IsLockfile(p) {
			locks = append(locks, p)
		}
	}
	atBase, err := readFiles(ctx, dir, base, locks)
	if err != nil {
		return nil, err
	}
	head, err := readFiles(ctx, dir, "HEAD", locks)
	if err != nil {
		return nil, err
	}
	renamedTo := map[string]string{}
	for _, r := range touched.Renamed {
		renamedTo[r.From] = r.To
	}
	var out []LostLock
	for _, p := range locks {
		old, existed := atBase[p]
		now, kept := head[p]
		reason := ""
		switch to, renamed := renamedTo[p]; {
		case renamed:
			reason = "renamed to " + to
		case !kept:
			reason = "deleted"
		default:
			reason = lostLock(p, old, existed, now)
		}
		if reason != "" {
			out = append(out, LostLock{Path: p, Reason: reason})
		}
	}
	return out, nil
}

// lostLock is why the lockfile HEAD holds at p locks less than the one at the
// base, or cannot be compared with it, and empty when it locks as much.
func lostLock(p string, old heldFile, existed bool, now heldFile) string {
	// A symlink or a submodule is never read as a lockfile, whatever it leads to.
	switch {
	case existed && old.file != now.file:
		return "replaced by an entry of another type"
	case !now.file:
		return "is not a regular file"
	}
	// A base without the file parses as an empty lockfile, which names nothing.
	before, err := gradle.Parse(p, old.content)
	if err != nil {
		return fmt.Sprintf("cannot be read at the merge-base: %v", err)
	}
	after, err := gradle.Parse(p, now.content)
	if err != nil {
		return fmt.Sprintf("cannot be read at HEAD: %v", err)
	}
	if unlocked := before.Unlocked(after); len(unlocked) > 0 {
		// The count comes first, so a long list cut short does not hide it.
		return fmt.Sprintf("at HEAD does not lock %d checked configuration(s) the merge-base locks: %s", len(unlocked), strings.Join(unlocked, ", "))
	}
	return ""
}
