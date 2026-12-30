// Package gitdiff reads paths out of git: the ones a change touches, and the
// ones the work tree holds.
//
// One implementation rather than two that agree today. internal/referral asks
// what a change touches to decide whether it may merge unread, and
// internal/affected asks the same question to decide which components run —
// both consequential, and a second reader would agree with this one until it
// learned about a git setting or a rename form this one already knew.
//
// Only the path half lives here. referral additionally parses the patch body
// for the lines a change adds and removes, which selection never reads and
// must not pay for: that parse deliberately fails closed on a line longer than
// its buffer, so a diff carrying a minified bundle would abort a selection that
// had no interest in its contents.
package gitdiff

import (
	"bufio"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"context"

	"lydite/lydite/internal/executil"
)

// Config pins every git setting that decides what a diff says, because each is
// settable in a user or global gitconfig lydite does not control and each one
// silently changes what a caller sees.
//
//   - core.quotePath: without it ".github/workflows/déploy.yml" arrives
//     wrapped in quotes with escaped bytes, so a prefix test against a
//     component directory or ".github/workflows/" fails and the path stops
//     selecting what it should — while a "**" pattern still matches the
//     mangled string, so the failure is partial and silent.
//   - diff.relative: the command runs with cmd.Dir set to the scan root, so
//     this would scope the diff to that subtree and strip the prefix from what
//     survives. In a monorepo scanned with --dir source it drops
//     .github/workflows entirely — a change that must never go unnoticed by
//     either caller.
//   - diff.mnemonicPrefix: emits "w/" instead of "b/", which referral's patch
//     header parser would not recognise.
//
// A function returning a fresh slice rather than a package-level variable:
// every caller appends its own subcommand to these, and a shared backing array
// lets one caller's append land in another's arguments.
func Config() []string {
	return []string{
		"-c", "core.quotePath=false",
		"-c", "diff.relative=false",
		"-c", "diff.mnemonicPrefix=false",
	}
}

// Rename is a path a change moves, from its old location to its new one.
type Rename struct{ From, To string }

// Paths is what a change touches, repository-root-relative whatever directory
// the command ran in.
type Paths struct {
	// All is every path the change touches, both sides of a rename
	// included, sorted. Sorted rather than left in git's order so a caller's
	// report reads the same however the diff happened to be listed.
	All []string
	// Deleted is the subset of All the change removes outright.
	Deleted []string
	// Renamed carries both sides of each rename. A rename is how a file
	// leaves a tree without being deleted, so a caller reading only Deleted
	// misses it entirely.
	Renamed []Rename
}

// Changed reads the paths between base and HEAD.
//
// Working-tree state is deliberately excluded. Both callers have to reach the
// answer CI will reach, and CI sees commits; scoring uncommitted edits would
// answer a different question from the one that decides the merge.
//
// base must already be a verified commit. Passing an unvalidated value is how
// a caller reads a diff of nothing — which for referral passes everything and
// for selection runs nothing.
func Changed(ctx context.Context, dir, base string) (Paths, error) {
	args := append(Config(), "diff", "--name-status", "-M", base+"..HEAD")
	res := executil.RunQuiet(ctx, dir, "git", args...)
	if !res.Ok() {
		return Paths{}, fmt.Errorf("git diff --name-status %s..HEAD: %w", base, res.Err)
	}
	return parseNameStatus(res.Output)
}

// Prefix is where dir sits inside its repository, as a forward-slash path with
// a trailing slash, or "" at the repository root.
//
// It is git's own answer rather than a path computation, because the caller's
// --dir may reach the same directory through a symlink or a "..", and only git
// knows which work tree it landed in.
func Prefix(ctx context.Context, dir string) (string, error) {
	res := executil.RunQuiet(ctx, dir, "git", "rev-parse", "--show-prefix")
	if !res.Ok() {
		return "", fmt.Errorf("git rev-parse --show-prefix: %w", res.Err)
	}
	return strings.TrimSpace(res.Output), nil
}

// Rel maps a repository-root-relative path onto prefix, reporting whether it
// falls inside at all.
//
// A path outside the scan root is not rewritten and not dropped: the caller
// decides what it means. For selection it means the path matches no component,
// which widens rather than narrows — a workflow edit outside a monorepo's scan
// root is exactly the change that must not select nothing.
func Rel(prefix, p string) (string, bool) {
	if prefix == "" {
		return p, true
	}
	if !strings.HasPrefix(p, prefix) {
		return p, false
	}
	return path.Clean(strings.TrimPrefix(p, prefix)), true
}

// parseNameStatus turns `git diff --name-status -M` into the paths a change
// touches, plus the subsets it deletes and renames.
//
// A rename contributes *both* of its paths. Counting only the destination
// would let a file be moved out of one tree — or into another — while the
// tree it left went unexamined, and moving a file between trees is precisely
// the change whose consequences depend on where it came from.
func parseNameStatus(out string) (Paths, error) {
	var p Paths
	seen := map[string]bool{}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			p.All = append(p.All, s)
		}
	}
	scanner := bufio.NewScanner(strings.NewReader(out))
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), "\t")
		if len(fields) < 2 || fields[0] == "" {
			continue
		}
		for _, f := range fields[1:] {
			add(f)
		}
		switch {
		case fields[0] == "D":
			p.Deleted = append(p.Deleted, fields[1])
		case strings.HasPrefix(fields[0], "R") && len(fields) >= 3:
			p.Renamed = append(p.Renamed, Rename{From: fields[1], To: fields[2]})
		}
	}
	if err := scanner.Err(); err != nil {
		return Paths{}, fmt.Errorf("reading git diff --name-status: %w", err)
	}
	sort.Strings(p.All)
	sort.Strings(p.Deleted)
	return p, nil
}

// ErrNoRepository reports that a directory is not inside a git repository, so
// the files it contains cannot be listed.
//
// Callers report it rather than failing: a gate that could not run must be
// visibly distinct from one that passed, never silently equal to it.
var ErrNoRepository = errors.New("not a git repository, so the files it contains cannot be listed")

// Tracked asks git for the paths it knows about, relative to root.
//
// -z rather than newline-separated output, so a path containing a newline or
// a byte git would otherwise render as a quoted escape arrives intact. That
// removes the need to pin core.quotePath the way Changed above has to.
//
// Duplicates are dropped here rather than with git's own --deduplicate,
// which needs git 2.31 and would turn a Debian 11 runner's whole `lydite
// test` into a failure over a flag, for a repository whose declaration is
// perfectly correct. An unmerged path is the only source of them, and one
// map is a smaller thing to carry than a version floor.
func Tracked(ctx context.Context, root string) ([]string, error) {
	res := executil.RunQuiet(ctx, root, "git", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if !res.Ok() {
		// The probe runs under LC_ALL=C so its stderr is English and the
		// match below is reliable. Only git's own "not a git repository"
		// means there is no repository: a checkout git refuses over ownership
		// ("detected dubious ownership") fails the same probe with a
		// different message, and must reach the reader as git's own words.
		probe := executil.RunQuietEnv(ctx, root, []string{"LC_ALL=C"}, "git", "rev-parse", "--is-inside-work-tree")
		if !probe.Ok() {
			if strings.Contains(probe.Stderr, "not a git repository") {
				return nil, ErrNoRepository
			}
			if msg := firstLine(probe.Stderr); msg != "" {
				return nil, errors.New(msg)
			}
			return nil, probe.Err
		}
		// git writes its diagnostics to stderr, which RunQuiet keeps apart
		// from stdout — reading Output here would report an empty string and
		// leave the row saying only "exit status 129". The first line is the
		// error; what follows it is a usage dump nobody acts on.
		if msg := firstLine(res.Stderr); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, res.Err
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range strings.Split(res.Output, "\x00") {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out, nil
}

// firstLine is the first non-empty line of s, trimmed.
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
