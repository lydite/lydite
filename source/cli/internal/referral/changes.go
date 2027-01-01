package referral

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"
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

// AnnotationDelta is an annotation one declaration of a Kotlin file carries more
// or fewer times at HEAD than at the base.
type AnnotationDelta struct {
	// Path is the file's path at HEAD.
	Path string
	treesitter.KotlinAnnotation
	// Delta is the count at HEAD less the count at the base, and is never zero.
	Delta int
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
	// TypeChanged is the subset of Paths whose entry is of another type at HEAD,
	// such as a file replaced by a symlink or a submodule.
	TypeChanged []string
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
	// Annotations is every annotation whose count, or whose standing, changed on a
	// declaration of a Kotlin file. In a file the grammar cannot read at one of the
	// revisions no declaration is known, and it is the file's names that changed.
	Annotations []AnnotationDelta
	// KotlinScopes is the scope at HEAD of every touched Kotlin file, by path,
	// whether or not the grammar can read it.
	KotlinScopes map[string]treesitter.KotlinScope
	// LostLocks is every Gradle lockfile that locks less at HEAD than at the base,
	// or that cannot be compared.
	LostLocks []LostLock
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
		"diff", "--ignore-submodules=none", "-M", "--text", "--unified=0", base+"..HEAD")
	patch := executil.RunQuiet(ctx, dir, "git", patchArgs...)
	if !patch.Ok() {
		return Change{}, fmt.Errorf("git diff --unified=0 %s..HEAD: %w", base, patch.Err)
	}
	added, removed, err := parseDiffLines(patch.Output)
	if err != nil {
		return Change{}, err
	}
	kotlin, err := compareKotlin(ctx, dir, base, touched)
	if err != nil {
		return Change{}, err
	}
	lostLocks, err := compareLockfiles(ctx, dir, base, touched)
	if err != nil {
		return Change{}, err
	}
	return Change{
		Paths: touched.All, Deleted: touched.Deleted, TypeChanged: touched.TypeChanged, Renamed: touched.Renamed,
		Added: added, Removed: removed,
		Unreadable: kotlin.unreadable, Annotations: kotlin.annotations, KotlinScopes: kotlin.scopes,
		LostLocks: lostLocks,
	}, nil
}

// kotlinComparison is what compareKotlin answers, each field as Change holds it.
type kotlinComparison struct {
	unreadable  []string
	annotations []AnnotationDelta
	scopes      map[string]treesitter.KotlinScope
}

// compareKotlin reads every touched Kotlin file at base and at HEAD, a renamed
// one at the path it was renamed from, and answers with the paths that parse at
// base and not at HEAD, with what changed in the annotations of the rest, and
// with the scopes the added lines are read in.
//
// A file unreadable at both, or new and unreadable, is not in the first: the
// change took nothing out of the gates that was in them. A submodule or a
// symlink is not a Kotlin file, whatever it is named, so one at HEAD is
// unreadable there and one at the base is no file at all. A file unreadable at
// either is compared by writtenAnnotations at both, and a new or a deleted one
// with an empty file.
func compareKotlin(ctx context.Context, dir, base string, touched gitdiff.Paths) (kotlinComparison, error) {
	out := kotlinComparison{scopes: map[string]treesitter.KotlinScope{}}
	renamedAway := map[string]bool{}
	from := map[string]string{}
	for _, r := range touched.Renamed {
		// Renamed to a name that is not Kotlin's, a file is a deleted one.
		renamedAway[r.From] = isKotlin(r.To)
		from[r.To] = r.From
	}
	var kotlin, before []string
	was := map[string]string{}
	for _, p := range touched.All {
		if renamedAway[p] || !isKotlin(p) {
			continue
		}
		kotlin = append(kotlin, p)
		old, renamed := from[p]
		if !renamed {
			old = p
		}
		if isKotlin(old) {
			was[p] = old
			before = append(before, old)
		}
	}
	head, err := readFiles(ctx, dir, "HEAD", kotlin)
	if err != nil {
		return kotlinComparison{}, err
	}
	atBase, err := readFiles(ctx, dir, base, before)
	if err != nil {
		return kotlinComparison{}, err
	}
	for _, p := range kotlin {
		// A parse takes no context, so it is asked between files.
		if err := ctx.Err(); err != nil {
			return kotlinComparison{}, err
		}
		now, kept := head[p]
		old := atBase[was[p]]
		annotated, scope, unread := treesitter.KotlinAnnotations(p, now.content)
		annotatedBefore, scopeBefore, unreadBefore := treesitter.KotlinAnnotations(was[p], old.content)
		if !kept {
			if unreadBefore != nil {
				annotatedBefore = writtenAnnotations(old.content, scopeBefore)
			}
			out.annotations = append(out.annotations, annotationDeltas(p, annotatedBefore, nil)...)
			continue
		}
		out.scopes[p] = scope
		if now.file && old.file && (unread != nil || unreadBefore != nil) {
			annotated = writtenAnnotations(now.content, scope)
			annotatedBefore = writtenAnnotations(old.content, scopeBefore)
			out.annotations = append(out.annotations, annotationDeltas(p, annotatedBefore, annotated)...)
		}
		switch {
		case !now.file || unread != nil:
			if old.file && unreadBefore == nil {
				out.unreadable = append(out.unreadable, p)
			}
		case unreadBefore == nil:
			out.annotations = append(out.annotations, annotationDeltas(p, annotatedBefore, annotated)...)
		}
	}
	return out, nil
}

// writtenAnnotations is what each annotation name on a line of src, and each
// `typealias` written on one, stands for in scope, once however often it is
// written. It is how two revisions are compared when one has no tree, and shows an
// import that gives a name another meaning.
func writtenAnnotations(src []byte, scope treesitter.KotlinScope) map[treesitter.KotlinAnnotation]int {
	found := map[treesitter.KotlinAnnotation]int{}
	for text := range strings.Lines(string(src)) {
		for _, name := range kotlinNamesIn(text) {
			found[treesitter.KotlinAnnotation{KotlinStanding: scope.Standing(name)}] = 1
		}
		if m := kotlinAlias.FindStringSubmatch(text); m != nil {
			found[treesitter.KotlinAnnotation{
				Declaration: "typealias " + kotlinPlain(m[1]), KotlinStanding: scope.Standing(kotlinPlain(m[2])), Aliases: true,
			}] = 1
		}
	}
	return found
}

// annotationDeltas is every annotation the counts of p differ over, in a fixed
// order.
func annotationDeltas(p string, before, after map[treesitter.KotlinAnnotation]int) []AnnotationDelta {
	changed := map[treesitter.KotlinAnnotation]int{}
	for a, n := range after {
		changed[a] += n
	}
	for a, n := range before {
		changed[a] -= n
	}
	var out []AnnotationDelta
	for a, n := range changed {
		if n != 0 {
			out = append(out, AnnotationDelta{Path: p, KotlinAnnotation: a, Delta: n})
		}
	}
	slices.SortFunc(out, func(a, b AnnotationDelta) int {
		return cmp.Or(cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Declaration, b.Declaration), cmp.Compare(a.Name, b.Name),
			cmp.Compare(a.Test, b.Test), cmp.Compare(a.Unsure, b.Unsure), cmp.Compare(a.Delta, b.Delta))
	})
	return out
}

func isKotlin(p string) bool {
	_, ok := treesitter.GrammarFor(runner.Kotlin, p)
	return ok
}

// heldFile is what a revision holds at a path. file is false for an entry that
// is not a regular file, which is a submodule or a symlink, and content is then
// nil.
type heldFile struct {
	file    bool
	content []byte
}

// readFiles is what rev holds at each of paths, which are repository-root-
// relative. A path rev does not hold has no entry in the answer.
//
// It runs one git process to list the tree and one to read the blobs, however
// many paths there are: a process per file makes a repository-wide reformat
// cost thousands of them.
func readFiles(ctx context.Context, dir, rev string, paths []string) (map[string]heldFile, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	listed := executil.RunQuiet(ctx, dir, "git", "ls-tree", "-r", "-z", "--full-tree", rev)
	if !listed.Ok() {
		return nil, fmt.Errorf("git ls-tree %s: %w", rev, listed.Err)
	}
	type entry struct{ mode, id string }
	tree := map[string]entry{}
	for _, record := range strings.Split(strings.TrimSuffix(listed.Output, "\x00"), "\x00") {
		if record == "" {
			continue
		}
		// "<mode> <type> <id>\t<path>"
		meta, p, ok := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 {
			return nil, fmt.Errorf("reading git ls-tree %s: malformed record %q", rev, record)
		}
		tree[p] = entry{mode: fields[0], id: fields[2]}
	}
	held := map[string]heldFile{}
	var blobs []string
	var ids strings.Builder
	for _, p := range paths {
		e, ok := tree[p]
		switch {
		case !ok:
		// 100644 and 100755 are the regular files. A symlink is a blob too,
		// holding its target's path.
		case !strings.HasPrefix(e.mode, "100"):
			held[p] = heldFile{}
		default:
			blobs = append(blobs, p)
			ids.WriteString(e.id + "\n")
		}
	}
	if len(blobs) == 0 {
		return held, nil
	}
	read := executil.RunQuietInput(ctx, dir, strings.NewReader(ids.String()), "git", "cat-file", "--batch")
	if !read.Ok() {
		return nil, fmt.Errorf("git cat-file --batch at %s: %w", rev, read.Err)
	}
	rest := read.Output
	for _, p := range blobs {
		// "<id> blob <size>\n<contents>\n". git answers an object it cannot
		// read with "<id> missing" and a clean exit.
		header, body, _ := strings.Cut(rest, "\n")
		fields := strings.Fields(header)
		if len(fields) != 3 || fields[1] != "blob" {
			return nil, fmt.Errorf("git cat-file --batch %s:%s: unexpected answer %q", rev, p, header)
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size < 0 || size >= len(body) {
			return nil, fmt.Errorf("git cat-file --batch %s:%s: truncated answer %q", rev, p, header)
		}
		held[p] = heldFile{file: true, content: []byte(body[:size])}
		rest = body[size+1:]
	}
	return held, nil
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
//
// The lines of a file whose new side is /dev/null are not read. Its path is in
// Change's Deleted or TypeChanged, which says it is gone whatever it held.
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
			if file, err = gitdiff.HeaderPath(strings.TrimPrefix(line, "+++ ")); err != nil {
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
// code, by the naming conventions of Go, Rust and TypeScript, by pytest's for a
// Python file, and by Gradle's test source sets for a Kotlin file.
func IsTestPath(p string) bool {
	if g, ok := treesitter.GrammarFor(runner.Kotlin, p); ok && g.TestFile(p) {
		return true
	}
	// The extension guards the Python convention, which is a rule on the stem
	// alone and would otherwise claim test_data.json.
	if path.Ext(p) == ".py" {
		if g, ok := treesitter.GrammarFor(runner.Python, p); ok && g.TestFile(p) {
			return true
		}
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
