package referral

import (
	"bufio"
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"

	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/treesitter"
)

// Rename is a path the change moves, from its old location to its new one.
type Rename = gitdiff.Rename

// DiffLine is one line the change introduces or removes, with the file it
// landed in.
type DiffLine struct {
	Path string
	Text string
}

// Change is everything about a diff that the referral decision reads.
//
// Paths are repository-root-relative, and cover the whole repository rather
// than only what is under --dir. That is deliberate and differs from
// internal/coverage, which scopes its diff to --dir with git's --relative:
// coverage measures what it can measure, so paths it cannot reach are
// legitimately outside its remit, whereas referral decides whether a *pull
// request* needs a human. A workflow edit sitting outside a monorepo's scan
// root is exactly the change that must not slip past, so the diff is taken
// whole and --dir serves only to locate the exemptions file.
type Change struct {
	// Paths is every path the change touches, both sides of a rename
	// included.
	Paths []string
	// Deleted is the subset of Paths the change removes outright.
	Deleted []string
	// Renamed carries both sides of each rename. A rename is how a file
	// leaves a tree without being deleted, so a veto that reads only
	// Deleted misses it entirely.
	Renamed []Rename
	// Added and Removed are the lines the change introduces and drops.
	// Both are needed: an added suppression is evidence that something tried
	// to make a verdict go away, and so is a deleted test.
	Added   []DiffLine
	Removed []DiffLine
	// Unreadable is every Kotlin file the grammar could read at the base and
	// cannot at HEAD, by its path at HEAD.
	Unreadable []string
}

// Changes reads the diff between base and HEAD.
//
// Working-tree state is deliberately excluded. The verdict has to be the same
// one CI will reach, and CI sees commits; a local run that quietly scored
// uncommitted edits would answer a different question from the one that
// decides the merge. Callers warn separately when the tree is dirty — see
// Dirty.
//
// base must already be a verified commit. Passing an unvalidated flag value
// here is how the gate reads a diff of nothing and passes everything; see
// internal/reviewdecision's ResolveBase.
func Changes(ctx context.Context, dir, base string) (Change, error) {
	touched, err := gitdiff.Changed(ctx, dir, base)
	if err != nil {
		return Change{}, err
	}

	// --text stops a "-diff" or "binary" gitattribute from replacing a
	// hunk body with "Binary files ... differ". Diff attributes are read
	// from the branch, so without this a change that adds its own
	// .gitattributes hides its own added lines — the same self-declaration
	// the merge-base read of the exemptions file exists to prevent.
	// .gitattributes is a disqualifier for the same reason.
	//
	// -U0 drops context lines, so every "+" line inside a hunk is one the
	// change actually introduced.
	patchArgs := append(gitdiff.Config(),
		"diff", "-M", "--text", "--unified=0", base+"..HEAD")
	patch := executil.RunQuiet(ctx, dir, "git", patchArgs...)
	if !patch.Ok() {
		return Change{}, fmt.Errorf("git diff --unified=0 %s..HEAD: %w", base, patch.Err)
	}
	added, removed, err := parseDiffLines(patch.Output)
	if err != nil {
		return Change{}, err
	}
	unreadable, err := becameUnreadable(ctx, dir, base, touched)
	if err != nil {
		return Change{}, err
	}
	return Change{
		Paths: touched.All, Deleted: touched.Deleted, Renamed: touched.Renamed,
		Added: added, Removed: removed, Unreadable: unreadable,
	}, nil
}

// becameUnreadable is every touched Kotlin file that parses at base and does
// not at HEAD. A renamed file is compared with the path it was renamed from.
//
// A file unreadable at both, or new and unreadable, is not one: the change took
// nothing out of the gates that was in them.
func becameUnreadable(ctx context.Context, dir, base string, touched gitdiff.Paths) ([]string, error) {
	gone := map[string]bool{}
	for _, p := range touched.Deleted {
		gone[p] = true
	}
	from := map[string]string{}
	for _, r := range touched.Renamed {
		gone[r.From] = true
		from[r.To] = r.From
	}
	var out []string
	for _, p := range touched.All {
		if gone[p] {
			continue
		}
		before, renamed := from[p]
		if !renamed {
			before = p
		}
		// The base is read only for a file that is unreadable at HEAD.
		if kotlin, readable, err := readableKotlin(ctx, dir, "HEAD", p); err != nil {
			return nil, err
		} else if !kotlin || readable {
			continue
		}
		_, readable, err := readableKotlin(ctx, dir, base, before)
		if err != nil {
			return nil, err
		}
		if readable {
			out = append(out, p)
		}
	}
	return out, nil
}

// readableKotlin reports whether p names a Kotlin file, and whether the grammar
// can read it at rev. A path rev does not hold is not readable there.
func readableKotlin(ctx context.Context, dir, rev, p string) (kotlin, readable bool, err error) {
	g, ok := treesitter.GrammarFor(runner.Kotlin, p)
	if !ok {
		return false, false, nil
	}
	// ls-tree answers an absent path with nothing and a clean exit, so every
	// failure of either command is a real one.
	listed := executil.RunQuiet(ctx, dir, "git", "ls-tree", "--full-tree", "--name-only", rev, "--", p)
	if !listed.Ok() {
		return true, false, fmt.Errorf("git ls-tree %s %s: %w", rev, p, listed.Err)
	}
	if listed.Output == "" {
		return true, false, nil
	}
	blob := executil.RunQuiet(ctx, dir, "git", "cat-file", "blob", rev+":"+p)
	if !blob.Ok() {
		return true, false, fmt.Errorf("git cat-file blob %s:%s: %w", rev, p, blob.Err)
	}
	_, _, unread := g.Parse(p, []byte(blob.Output))
	return true, unread == nil, nil
}

// parseDiffLines extracts the lines a patch adds and removes, and fails
// rather than returning a partial answer.
//
// bufio.Scanner stops at a line longer than its buffer, and a patch can
// legitimately contain one: --text renders a binary blob or a minified
// bundle as a single enormous line. Returning what was read so far would
// leave every content-based veto looking at an empty diff while Paths, read
// from a separate command, stays complete — so the run would look like a
// normal evaluation that found nothing. A gate that cannot read its evidence
// must say so, not pass.
//
// It tracks the diff's structure rather than trusting a line's prefix, and
// that is load-bearing: a "+++ " test alone is satisfied by an added source
// line whose own text is "++ /dev/null", which would set the current file to
// nothing and silently drop every remaining added line in it. Content can
// only appear after an "@@" header, and a "+++" header can only appear
// before one, so the hunk flag makes the two unambiguous — and it also lets
// an added line beginning with "++" be read as content, which a bare "+++"
// prefix test discards.
func parseDiffLines(patch string) (added, removed []DiffLine, err error) {
	var file string
	inHunk := false
	scanner := bufio.NewScanner(strings.NewReader(patch))
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "diff --git "):
			file, inHunk = "", false
		case strings.HasPrefix(line, "@@ "):
			inHunk = true
		case !inHunk && strings.HasPrefix(line, "+++ "):
			if file, err = headerPath(strings.TrimPrefix(line, "+++ ")); err != nil {
				return nil, nil, err
			}
		case inHunk && file != "" && strings.HasPrefix(line, "+"):
			added = append(added, DiffLine{Path: file, Text: strings.TrimPrefix(line, "+")})
		case inHunk && file != "" && strings.HasPrefix(line, "-"):
			removed = append(removed, DiffLine{Path: file, Text: strings.TrimPrefix(line, "-")})
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, nil, fmt.Errorf("reading git diff: %w", err)
	}
	return added, removed, nil
}

// headerPath is the path a "+++ " header names, "" for /dev/null.
//
// git pads the header with a tab when the path contains a space, and C-quotes
// the whole "b/…" name when it holds a double quote, a backslash or a control
// character. Read raw, a quoted name ends in a quote, so its extension matches
// no language and every content veto on the file is skipped.
func headerPath(name string) (string, error) {
	name = strings.TrimRight(name, "\t")
	if strings.HasPrefix(name, `"`) {
		unquoted, err := strconv.Unquote(name)
		if err != nil {
			return "", fmt.Errorf("reading git diff: unquoting path %s: %w", name, err)
		}
		name = unquoted
	}
	if name == "/dev/null" {
		return "", nil
	}
	return strings.TrimPrefix(name, "b/"), nil
}

// Dirty reports whether the working tree has changes Changes did not see.
//
// It exists so a local run can say so out loud. Silently deciding on HEAD
// while the developer is looking at edited files is the one way this command
// gives a confidently wrong answer.
func Dirty(ctx context.Context, dir string) bool {
	r := executil.RunQuiet(ctx, dir, "git", "status", "--porcelain")
	return r.Ok() && strings.TrimSpace(r.Output) != ""
}

// RootRelative returns dir's path from the repository root, "" when dir is
// the root itself. It is what turns --dir into the location of the
// exemptions file inside a commit, for reading the file out of the
// merge-base rather than out of the working tree.
func RootRelative(ctx context.Context, dir string) (string, error) {
	r := executil.RunQuiet(ctx, dir, "git", "rev-parse", "--show-prefix")
	if !r.Ok() {
		return "", fmt.Errorf("git rev-parse --show-prefix: %w", r.Err)
	}
	return strings.TrimSpace(r.Output), nil
}

// IsTestPath reports whether p looks like a file whose job is to test other
// code, by the naming conventions of the three ecosystems lydite gates.
func IsTestPath(p string) bool {
	if g, ok := treesitter.GrammarFor(runner.Kotlin, p); ok && g.TestFile(p) {
		return true
	}
	base := path.Base(p)
	switch {
	case strings.HasSuffix(base, "_test.go"):
		return true
	case strings.HasSuffix(base, "_test.rs"):
		return true
	}
	for _, infix := range []string{".test.", ".spec."} {
		if strings.Contains(base, infix) {
			return true
		}
	}
	for _, dir := range []string{"test/", "tests/", "__tests__/"} {
		if strings.HasPrefix(p, dir) || strings.Contains(p, "/"+dir) {
			return true
		}
	}
	return false
}
