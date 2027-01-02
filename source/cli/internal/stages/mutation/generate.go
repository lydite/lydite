package mutationstages

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/mutation"
	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/treesitter"
)

// generate produces every mutant for one component: from the lines this change
// touched, intersected with the lines its own coverage reports as executed.
//
// Both bounds are load-bearing and neither is the other. The diff makes the
// cost proportional to the change rather than to the repository, which is what
// makes mutation affordable at all; the coverage intersection removes mutants
// that cannot be killed by construction, and reporting one would only restate
// what patch coverage already said about the same line.
//
// A file is owed an answer if a changed line of it ran, or if a gap in the
// coverage reports is why they list no line of it. Any other file, and a Kotlin
// test file, is passed over in silence. An owed file that cannot be examined is
// always returned, and stops nothing else: in unread, with why, if it cannot be
// read or parsed; in ungenerated, and named on diagnostics, if the language's
// generator does not read it; in unreported if only its lines are unknown. One
// that is no longer in the tree has nothing to examine.
//
// elsewhere says whether a file is a nested component's or excluded, and is asked
// only to tell whether a coverage gap holds the file.
//
// A declaration that matched no mutant is named on diagnostics, one line each,
// and counted across every file in the component: the count is what reaches the
// component's row, where a reader who never sees the stream still learns of it.
func generate(root string, c component.Component, lang runner.Lang, baseline mutation.Baseline, scoped map[string][]int, elsewhere func(string) bool, diagnostics io.Writer) (mutants []mutation.Mutant, unread, unreported, ungenerated []string, unmatchedCount int, err error) {
	for _, file := range sortedFiles(scoped) {
		ran, listed := baseline.Executed[file]
		lines := map[int]bool{}
		for _, l := range scoped[file] {
			// Reported *and* executed. A line the report lists with a hit
			// count of zero is covered by no test, so a mutant on it survives
			// by construction and says nothing about the suite.
			if ran[l] > 0 {
				lines[l] = true
			}
		}
		executed := len(lines) > 0
		hidden := !listed && baseline.Gaps.Hold(file, elsewhere)
		if !executed && !hidden {
			continue
		}
		// The generator works in component-relative paths, because that is
		// what the executor writes and what a compiler is pointed at; the
		// diff and the coverage report are both scan-root relative.
		rel, err := componentRelative(c.Dir, file)
		if err != nil {
			return nil, nil, nil, nil, 0, err // [lydite:exclude_from_mutation][the caller returns on this error before reading the count]
		}
		// Asked before the grammar is, because a .java test file is no more
		// owed a mutant than a .kt one.
		if lang == runner.Kotlin && treesitter.Kotlin.TestFile(rel) {
			continue
		}
		// Joined onto the scan root, which is what a component's dir is
		// relative to. Resolving it against this process's working directory
		// instead reads the right file only when lydite happens to be run
		// from the scan root, and silently generates nothing everywhere else.
		source := filepath.Join(root, filepath.FromSlash(c.Dir), filepath.FromSlash(rel))
		var src []byte
		info, err := os.Lstat(source)
		if err == nil && !info.Mode().IsRegular() {
			err = errors.New("not a regular file")
		}
		if err == nil {
			src, err = os.ReadFile(source) // #nosec G304 -- a source file of the component being mutated, named by git's own diff
		}
		// A file in the diff that is no longer in the tree — deleted, or
		// renamed — has no source to mutate and is not an error about the
		// declaration.
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			// The path in a PathError is this machine's absolute one.
			var at *os.PathError
			if errors.As(err, &at) {
				err = at.Err
			}
			unread = append(unread, file+": "+err.Error())
			continue
		}
		found, unmatched, err := mutation.Generate(lang, rel, src, lines)
		var unparsed mutation.ErrUnparsed
		var none mutation.ErrNoGenerator
		switch {
		case errors.As(err, &unparsed):
			unread = append(unread, file+": "+unparsed.Reason)
			continue
		case errors.As(err, &none) && none.Path != "":
			_, _ = fmt.Fprintf(diagnostics, "lydite: %s: %s\n", c.Name, gitdiff.Reportable(err.Error()))
			ungenerated = append(ungenerated, file)
			continue
		case !executed:
			unreported = append(unreported, file)
			continue
		case err != nil:
			return nil, nil, nil, nil, 0, err // [lydite:exclude_from_mutation][the caller returns on this error before reading the count]
		}
		// Named, because their author believes they have answered a survivor
		// and nothing they can see says otherwise: the comment is well
		// formed, it carries a reason, and the mutant it was meant for is
		// generated and run anyway.
		for _, u := range unmatched {
			_, _ = fmt.Fprintf(diagnostics, "lydite: %s: %s\n", c.Name, u)
		}
		unmatchedCount += len(unmatched)
		mutants = append(mutants, found...)
	}
	return mutants, unread, unreported, ungenerated, unmatchedCount, nil
}

// componentRelative maps a scan-root-relative path onto the component it is
// inside. The component's Scope has already established that it is.
func componentRelative(dir, file string) (string, error) {
	clean := path.Clean(dir)
	if clean == "." {
		return file, nil
	}
	rel, ok := strings.CutPrefix(file, clean+"/")
	if !ok {
		return "", fmt.Errorf("%s is not inside %s", file, dir) // [lydite:exclude_from_mutation][the one caller abandons the file when the error is non-nil, so no path reads the string beside it and no test can be shown a different one]
	}
	return rel, nil
}

func sortedFiles(m map[string][]int) []string {
	out := make([]string, 0, len(m))
	for f := range m {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}
