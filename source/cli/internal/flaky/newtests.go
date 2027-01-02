// Package flaky is the gate that asks whether a test the change introduces
// agrees with itself.
//
// What it decides first is which tests those are. A test is new when its name
// is declared at HEAD in a scope the merge-base either did not have or had
// without that name — a set difference over names both trees declare, read
// with a parser and never from the diff's added lines. A test moved between
// two files, reindented, or swept along by a formatter is added text that
// declares nothing new, and a gate reading the diff would spend its whole
// budget rerunning tests nobody wrote.
//
// See docs/adr/0039-a-new-test-is-rerun-once-in-its-own-process.md and
// docs/adr/0041-a-new-test-is-rerun-in-rust-and-typescript-too.md.
package flaky

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/odvcencio/gotreesitter"

	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/treesitter"
)

// ErrNoMergeBase reports that the revision a change is measured against does
// not resolve to a commit, so nothing can be called new.
//
// Named rather than folded into a generic failure, and never an empty result:
// no tests found and no base to compare against are opposite answers, and a
// caller that could not tell them apart would render the gate green over a
// shallow checkout. It is the row's `unmeasured` cause.
var ErrNoMergeBase = errors.New("the merge-base does not resolve to a commit, so no test can be called new")

// maxFileBytes bounds one test file's contribution, matching what
// finding.Source reads. A generated or minified file in a repository lydite
// does not own is not a source of test declarations, and a parse of it is
// memory this gate spends for nothing.
const maxFileBytes = 4 << 20

// Test is one test the change introduces.
//
// Scope is the natural rerun unit of the language it is written in, relative
// to the scan root: the package directory for Go, which is what one `go test`
// process is filtered over, and the component's own directory for Rust,
// TypeScript and Kotlin, which is what one `cargo nextest`, `vitest` or Gradle
// run covers. It is
// not the file, since no runner here tells two files in one scope apart and a
// test moved between them is the same test.
//
// Path and Line are where the declaration sits at HEAD, which is what a
// finding anchors to.
type Test struct {
	Scope string
	// Classname is the report's own idea of the suite a test belongs to — a
	// nextest binary, a vitest file — and is empty in a language where a name
	// alone is an identity. It is never derived from the source layout: it is
	// read back out of run 1's report, because computing it would mean
	// reimplementing cargo's and vitest's naming rules against workspace
	// crates, `[[test]] name =` overrides and vitest config nobody here sees.
	//
	// Kotlin is the exception: it is the class's JVM name, Outer$Inner for a
	// nested one, which the source states and both Gradle's report and its
	// `--tests` filter spell. It is empty for a top-level function.
	Classname string
	Name      string
	// Internal says a Kotlin method is declared `internal`. Its JVM name, which
	// Gradle filters and reports it by, is then Name and a "$" and the name of
	// the module it is compiled in, which the source does not state.
	Internal bool
	Path     string
	Line     int
	// Overloaded says this entry stands for several declarations of one method,
	// which one filter selects and one identity names.
	Overloaded bool
	// Unreadable says nothing a parser reads can name this test. It is never
	// "new" or "not new" — there is no name to compare against a base tree —
	// so it is unconditionally counted as unmeasurable rather than skipped. A
	// Kotlin file lydite cannot read, or finds no test in, is one such entry
	// at line 1.
	Unreadable bool
	// Why says what stopped lydite reading a whole file, and is set on the
	// entry that stands for one and on no other.
	Why string
	// Ambiguous says why no report can show whether this test ran, and is empty
	// where one can: a Kotlin report names a class and not the file or module
	// that declares it.
	Ambiguous string
}

// NewTests is every test declared at HEAD that base did not declare, over the
// changed files, sorted by scope and then by name.
//
// dir is the scan root, base a revision already resolved by the caller, lang
// the language whose parser reads the declarations, scope the component's own
// directory relative to the scan root, and changed the paths a change touches
// relative to that root — the whole diff is accepted and filtered here. Only
// the files that can declare a test in lang are parsed: no other file can
// declare a name that was not there before, so the two-tree parse is bounded by
// the change rather than by the repository.
//
// scope is used as given for a language whose rerun unit is the component, and
// ignored for Go, whose unit is the package directory each file sits in.
//
// The HEAD side is read from the working tree, because that is the code the
// rerun will execute and the file a reviewer sees the finding's line in. The
// base side is read out of git, blob by blob, rather than by checking the
// commit out — this needs file contents and nothing else, and a throwaway
// worktree is a checkout of the whole repository to parse a handful of files.
func NewTests(ctx context.Context, dir, base string, lang runner.Lang, scope string, changed []string) ([]Test, error) {
	l, ok := languages[lang]
	if !ok {
		return nil, fmt.Errorf("no parser enumerates the tests of a %s component", lang)
	}
	files := testFiles(l, changed)
	if len(files) == 0 {
		return nil, nil
	}
	if r := executil.RunQuiet(ctx, dir, "git", "rev-parse", "--verify", "--quiet", base+"^{commit}"); !r.Ok() {
		return nil, fmt.Errorf("%w: %q", ErrNoMergeBase, base)
	}
	// Where the scan root sits inside its repository, since a blob is named
	// from the repository root and the caller's paths are relative to the
	// root it scans. A monorepo run as `--dir source` is the shape, and
	// joining the two by hand would read every base file as absent — which
	// reports every test in the change as new.
	prefix, err := gitdiff.Prefix(ctx, dir)
	if err != nil {
		return nil, fmt.Errorf("locating the scan root inside the repository: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", dir, err)
	}
	defer func() { _ = root.Close() }()

	// Both sides are gathered per scope before the difference is taken, keyed
	// by l.identity rather than by name alone. For Go that key is the name:
	// one `go test` process is filtered over one package, so a name moved from
	// one changed file to another within it is in the scope's base set and its
	// head set, and nets to "not new" only because the union happens first —
	// differencing file by file would report every moved test as new and miss
	// nothing in exchange.
	//
	// Rust and TypeScript key on the file as well, because their scope is the
	// whole component and a name is not unique within it: `tests/a.rs`
	// declaring `shared_name` must not hide a newly added `tests/b.rs` that
	// also declares `shared_name` — ADR 0041's own capture shows nextest
	// treats those as two distinct tests. A test that moves between two files
	// which happen to share one nextest binary or one vitest suite then reads
	// as new when it strictly is not, which is the same direction ADR 0039
	// already accepts for a renamed Go package: one rerun of a test that
	// already passes, never a collision silently dropped.
	trees := revisions{language: l, lang: lang, dir: dir, base: base, prefix: prefix, root: root}
	var head []Test
	was := map[string]map[string]bool{}
	for _, p := range files {
		s := l.scopeOf(p, scope)
		now, before, err := trees.declared(ctx, s, p)
		if err != nil {
			return nil, err
		}
		head = append(head, now...)
		if was[s] == nil {
			was[s] = map[string]bool{}
		}
		for _, d := range before {
			was[s][l.identity(d)] = true
		}
	}

	// An unreadable declaration is in neither set difference: there is no name
	// to look up in the base tree, so it is carried through as a test the gate
	// will count as unmeasurable rather than as one it decided anything about.
	out := slices.DeleteFunc(head, func(t Test) bool {
		return !t.Unreadable && was[t.Scope][l.identity(t)]
	})
	slices.SortFunc(out, func(a, b Test) int {
		return cmp.Or(
			cmp.Compare(a.Scope, b.Scope),
			cmp.Compare(a.Name, b.Name),
			cmp.Compare(a.Path, b.Path),
			cmp.Compare(a.Line, b.Line),
		)
	})
	if l.reportedByClass {
		if err := markAmbiguous(ctx, root, dir, lang, scope, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// revisions is the two trees a change's test files are read from: the working
// tree under root, and base's blobs, which git names with prefix before a path.
type revisions struct {
	language
	lang              runner.Lang
	dir, base, prefix string
	root              *os.Root
}

// declared is the tests p declares at HEAD and the ones it declared at base.
//
// A file one revision of which could not be read is one unreadable Test at
// HEAD, and declares nothing at base.
func (r revisions) declared(ctx context.Context, scope, p string) (now, before []Test, err error) {
	now, decided, err := r.atHead(scope, p)
	if err != nil || decided {
		return now, nil, err
	}
	src, err := readBlob(ctx, r.dir, r.base, path.Join(r.prefix, p))
	if err != nil || src == nil {
		// A file the base tree did not have declares nothing there, and every
		// test in it at HEAD is new.
		return now, nil, err
	}
	before, err = r.read(r.lang, scope, p, src)
	if r.unmeasuredFile(err) {
		// Nothing in the file can be called new or not new, and a file holding
		// no test at HEAD has none to call either.
		if len(now) > 0 {
			now = wholeFile(scope, p, "lydite could not parse this file at the merge-base, so none of its tests can be called new")
		}
		return now, nil, nil
	}
	return now, before, err
}

// atHead is the tests p declares in the working tree. decided says base has
// nothing to add: p holds no test, or is listed as a whole.
func (r revisions) atHead(scope, p string) (now []Test, decided bool, err error) {
	// A file outside the language's test convention is parsed only where its
	// bytes could hold a test.
	conventional := r.conventional == nil || r.conventional(p)
	src, err := readWorkTree(r.root, p)
	switch {
	case err != nil && conventional:
		return nil, false, err
	case err != nil:
		return wholeFile(scope, p, "lydite could not read this file"), true, nil
	case !conventional && !bytes.Contains(src, []byte("Test")):
		return nil, true, nil
	case src == nil:
		return nil, false, nil
	}
	now, err = r.read(r.lang, scope, p, src)
	if r.unmeasuredFile(err) {
		return wholeFile(scope, p, "lydite could not parse this file"), true, nil
	}
	if r.listsEmptyFiles && conventional && err == nil && len(now) == 0 {
		now = wholeFile(scope, p, "lydite found no @Test function in this file")
	}
	// Nothing declared at HEAD leaves nothing to call new.
	return now, !conventional && len(now) == 0, err
}

// wholeFile is the one unreadable Test that stands for all of p.
func wholeFile(scope, p, why string) []Test {
	return []Test{{Scope: scope, Path: p, Line: 1, Unreadable: true, Why: why}}
}

// markAmbiguous sets Ambiguous on each test whose class another file under
// scope declares too, changed or not, and on each where such a file cannot be
// parsed to tell.
//
// The sources answer it and the reports cannot: where only one of the two
// declarations ran, its cases read as the other's.
func markAmbiguous(ctx context.Context, root *os.Root, dir string, lang runner.Lang, scope string, tests []Test) error {
	undecided := func(t Test) bool { return t.Classname != "" && t.Ambiguous == "" }
	if !slices.ContainsFunc(tests, undecided) {
		return nil
	}
	files, err := gitdiff.Tracked(ctx, dir)
	if err != nil {
		return fmt.Errorf("listing the files that can declare a new test's class: %w", err)
	}
	for _, p := range files {
		if !isSource(lang, p) || scope != "." && !strings.HasPrefix(p, scope+"/") {
			continue
		}
		src, err := readWorkTree(root, p)
		if err != nil {
			return err
		}
		// A file declaring a class spells its simple name, which spares
		// parsing every other file of the component.
		var named []*Test
		for i := range tests {
			t := &tests[i]
			simple := t.Classname[strings.LastIndexAny(t.Classname, ".$")+1:]
			if undecided(*t) && t.Path != p && strings.Contains(string(src), simple) {
				named = append(named, t)
			}
		}
		if len(named) == 0 {
			continue
		}
		declared, err := readKotlin(p, src)
		var unparsed treesitter.ErrUnparsed
		if err != nil && !errors.As(err, &unparsed) {
			return fmt.Errorf("parsing %s: %w", p, err)
		}
		for _, t := range named {
			switch {
			case err != nil:
				t.Ambiguous = "lydite could not parse " + gitdiff.Reportable(p) + ", which may declare its class too"
			case declared.classes[t.Classname]:
				t.Ambiguous = gitdiff.Reportable(p) + " declares its class too, and a report does not say which of them ran"
			}
		}
	}
	return nil
}

// language is how one language's test declarations are found and named.
//
// A table rather than a switch, mirroring the language-keyed tables
// internal/treesitter already carries: a language lydite gates and cannot
// enumerate is a missing entry a caller is told about, not a silent empty
// answer.
type language struct {
	// declares reports whether a changed path can declare a test at all. It is
	// what bounds the two-tree parse, and it is narrower than
	// referral.IsTestPath because a file handed to the wrong parser is a parse
	// error reported as a gate that could not run.
	declares func(p string) bool
	// conventional reports whether a path declares can also be expected to hold
	// tests. A file outside it is parsed only when its HEAD bytes hold "Test",
	// and one that cannot be read is listed rather than failing the component.
	// Nil takes every path declares accepts as conventional.
	conventional func(p string) bool
	// scopeOf is the rerun unit one file's tests belong to, given the
	// component's own directory.
	scopeOf func(p, scope string) string
	// read enumerates the tests one file's bytes declare.
	read func(lang runner.Lang, scope, p string, src []byte) ([]Test, error)
	// identity is the key that decides whether a base-tree declaration and a
	// HEAD one are the same test, within one scope. Go's is the name alone,
	// since one `go test` process already makes a scope's names unique and a
	// test moving between its files is not new. A language whose scope is a
	// whole component includes the file too, because nothing this early in
	// NewTests knows whether two same-named declarations are one test or two.
	identity func(t Test) string
	// unparsedIsListed carries a file the parser refuses, at either revision,
	// as one unreadable Test rather than failing the whole component.
	unparsedIsListed bool
	// listsEmptyFiles carries a changed conventional file declaring no test at
	// HEAD as one unreadable Test: a Kotest spec declares its tests in calls no annotation
	// marks.
	listsEmptyFiles bool
	// reportedByClass says a report names a test's class and not its file, while
	// two files of one component can declare one class.
	reportedByClass bool
}

// unmeasuredFile reports whether err is a refusal of one file that l lists
// among its tests.
func (l language) unmeasuredFile(err error) bool {
	var unparsed treesitter.ErrUnparsed
	return l.unparsedIsListed && errors.As(err, &unparsed)
}

var languages = map[runner.Lang]language{
	runner.Go: {
		declares: func(p string) bool { return strings.HasSuffix(path.Base(p), "_test.go") },
		// One `go test` process is filtered over one package, and a package is
		// the directory its files sit in.
		scopeOf: func(p, _ string) string { return path.Dir(p) },
		read: func(_ runner.Lang, scope, p string, src []byte) ([]Test, error) {
			return declaredTests(scope, p, src)
		},
		identity: func(t Test) string { return t.Name },
	},
	runner.Rust: {
		// Every changed .rs file and no narrowing by path. Rust's unit tests
		// live inside ordinary source files behind `#[cfg(test)] mod tests`,
		// so a `tests/` convention would miss a test module added to
		// `src/foo.rs` in the same change. A file holding no test code
		// enumerates nothing, which costs one parse.
		declares: func(p string) bool { return isSource(runner.Rust, p) },
		scopeOf:  componentScope,
		read:     declaredByGrammar,
		identity: fileAndName,
	},
	runner.TypeScript: {
		// The convention every JavaScript runner reads: `.test.`, `.spec.` or
		// a `__tests__/` directory. A source file outside it declares no vitest
		// test, and the extension is asked first so a `README.test.md` never
		// reaches a TypeScript grammar.
		declares: func(p string) bool {
			return isSource(runner.TypeScript, p) && treesitter.TypeScript.TestFile(p)
		},
		scopeOf:  componentScope,
		read:     declaredByGrammar,
		identity: fileAndName,
	},
	runner.Kotlin: {
		// Every .kt file, because a build script can name any directory as a
		// test source set.
		declares:     func(p string) bool { return isSource(runner.Kotlin, p) },
		conventional: treesitter.Kotlin.TestFile,
		scopeOf:      componentScope,
		read:         declaredKotlin,
		// One file can declare a method name in several classes.
		identity:         func(t Test) string { return t.Classname + "\x00" + fileAndName(t) },
		unparsedIsListed: true,
		listsEmptyFiles:  true,
		reportedByClass:  true,
	},
}

// fileAndName is the identity of a language whose rerun scope is the whole
// component, where a name alone is not unique across the files in it.
func fileAndName(t Test) string { return t.Path + "\x00" + t.Name }

// componentScope is the rerun unit of a language whose runner is invoked once
// per component: every test in it, whatever file it sits in, shares one scope.
func componentScope(_, scope string) string { return scope }

// isSource reports whether p is written in lang, by the extension table
// internal/runner keeps for every language lydite runs.
func isSource(lang runner.Lang, p string) bool {
	l, ok := runner.LangForExt(strings.ToLower(path.Ext(p)))
	return ok && l == lang
}

// declaredByGrammar is the tests one file declares, read off the tree-sitter
// grammars for the languages go/ast does not answer for.
//
// A declaration whose name no parser can state — a `test.each`, a template
// literal, a Rust attribute macro that generates its own names — is carried
// through with Unreadable set rather than dropped. The two answers are
// opposite: a dropped one leaves the row green over a test the gate never
// looked at.
func declaredByGrammar(lang runner.Lang, scope, p string, src []byte) ([]Test, error) {
	declared, err := treesitter.DeclaredTests(lang, p, src)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", p, err)
	}
	out := make([]Test, 0, len(declared))
	for _, d := range declared {
		out = append(out, Test{
			Scope:      scope,
			Name:       d.Name,
			Path:       p,
			Line:       d.Line,
			Unreadable: d.Unreadable,
		})
	}
	return out, nil
}

// declaredKotlin is declaredByGrammar with each test addressed as Gradle's
// `--tests` filter takes it: Classname fully qualified, Name the method alone.
//
// A parameterised, repeated or factory test is reported under names its
// arguments decide, and the filter selects all of them by the method's own, so
// it is read here as a named test. Which functions are tests is
// treesitter.DeclaredTests' answer alone.
func declaredKotlin(lang runner.Lang, scope, p string, src []byte) ([]Test, error) {
	tests, err := declaredByGrammar(lang, scope, p, src)
	if err != nil {
		return nil, err
	}
	file, err := readKotlin(p, src)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", p, err)
	}
	for i := range tests {
		t := &tests[i]
		// Two functions on one line leave no way to tell which is the test.
		if t.Unreadable {
			if on := file.functions[t.Line]; len(on) == 1 {
				t.Name, t.Unreadable = on[0].name, false
			}
		}
		t.Internal = slices.Contains(file.functions[t.Line], kotlinFunction{t.Name, true})
		// A JVM identifier holds no ".", backticked or not, so the last one
		// separates the classes from the method.
		if dot := strings.LastIndexByte(t.Name, '.'); dot >= 0 {
			t.Classname, t.Name = kotlinJVMName(file.pkg, t.Name[:dot]), t.Name[dot+1:]
		}
	}
	return tests, nil
}

// kotlinFunction is a function's name, qualified by its enclosing classes and
// objects as DeclaredTests qualifies one, and whether it is declared `internal`.
type kotlinFunction struct {
	name     string
	internal bool
}

// kotlinFile is what one file declares: its package, the functions that start
// on each line, and the JVM names of its classes and objects.
type kotlinFile struct {
	pkg       string
	functions map[int][]kotlinFunction
	classes   map[string]bool
}

// kotlinJVMName is the JVM name of a class written as its enclosing classes'
// names and its own, joined with dots.
func kotlinJVMName(pkg, class string) string {
	class = strings.ReplaceAll(class, ".", "$")
	if pkg == "" {
		return class
	}
	return pkg + "." + class
}

// readKotlin reads what one file declares. A class inside a function is left
// out: no test is addressed by one.
func readKotlin(p string, src []byte) (kotlinFile, error) {
	root, language, err := treesitter.Kotlin.Parse(p, src)
	if err != nil {
		return kotlinFile{}, err
	}
	// The text of n's children of one type, joined with dots.
	text := func(n *gotreesitter.Node, kind string) string {
		var parts []string
		for i := range n.ChildCount() {
			if c := n.Child(i); c.Type(language) == kind {
				parts = append(parts, strings.Trim(c.Text(src), "`"))
			}
		}
		return strings.Join(parts, ".")
	}
	// name with the names of the classes and objects around n before it.
	qualified := func(n *gotreesitter.Node, name string) string {
		for up := n.Parent(); up != nil; up = up.Parent() {
			if kind := up.Type(language); kind == "class_declaration" || kind == "object_declaration" {
				name = text(up, "type_identifier") + "." + name
			}
		}
		return name
	}
	file := kotlinFile{functions: map[int][]kotlinFunction{}, classes: map[string]bool{}}
	gotreesitter.Walk(root, func(n *gotreesitter.Node, _ int) gotreesitter.WalkAction {
		switch n.Type(language) {
		case "package_header":
			for i := range n.ChildCount() {
				if c := n.Child(i); c.Type(language) == "identifier" {
					file.pkg = text(c, "simple_identifier")
				}
			}
		case "class_declaration", "object_declaration":
			file.classes[kotlinJVMName(file.pkg, qualified(n, text(n, "type_identifier")))] = true
		case "function_declaration":
			name := qualified(n, text(n, "simple_identifier"))
			internal := false
			for i := range n.ChildCount() {
				if c := n.Child(i); c.Type(language) == "modifiers" {
					internal = text(c, "visibility_modifier") == "internal"
				}
			}
			line := int(n.StartPoint().Row) + 1
			file.functions[line] = append(file.functions[line], kotlinFunction{name, internal})
			return gotreesitter.WalkSkipChildren
		}
		return gotreesitter.WalkContinue
	})
	return file, nil
}

// testFiles is the subset of changed paths that can declare a test in this
// language, deduplicated and in a stable order.
func testFiles(l language, changed []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range changed {
		if !l.declares(p) || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// readWorkTree reads p under root, answering nil for a file that is not there.
//
// A deleted or renamed-away path is in the diff and not in the tree, and it
// declares nothing at HEAD — which is the whole of what its absence means.
// Reads go through os.Root so a path git reported cannot resolve outside the
// scan root.
func readWorkTree(root *os.Root, p string) ([]byte, error) {
	f, err := root.Open(filepath.FromSlash(p))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading %s: %w", p, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", p, err)
	}
	if len(data) > maxFileBytes {
		return nil, fmt.Errorf("reading %s: larger than %d bytes", p, maxFileBytes)
	}
	return data, nil
}

// readBlob reads repoPath out of rev, answering nil for a path the commit does
// not hold.
//
// Absence and an unreadable blob are asked separately, the way the exemptions
// file is read at the base commit: collapsing them would make a failed read
// indistinguishable from a file the base tree never had, and a file the base
// tree never had makes every test in it new.
func readBlob(ctx context.Context, dir, rev, repoPath string) ([]byte, error) {
	spec := rev + ":" + repoPath
	if r := executil.RunQuiet(ctx, dir, "git", "cat-file", "-e", spec); !r.Ok() {
		return nil, nil
	}
	r := executil.RunQuiet(ctx, dir, "git", "show", spec)
	if !r.Ok() {
		return nil, fmt.Errorf("reading %s: %w: %s", spec, r.Err, strings.TrimSpace(r.Stderr))
	}
	return []byte(r.Output), nil
}

// declaredTests are the top-level test functions src declares, in source
// order.
//
// A file that does not parse is an error rather than a file declaring nothing.
// It cannot compile either, so the suite is failing anyway — but a parse
// failure read as an empty declaration set silently changes the answer: at
// HEAD it hides every new test in the file, and at the base it reports every
// test in the file as new.
func declaredTests(scope, p string, src []byte) ([]Test, error) {
	fset := token.NewFileSet()
	// Comments are not read, so a //go:build line is what it is to go/parser:
	// an ordinary comment. Which files a build tag excludes is answered by the
	// report of what actually ran, never by a parser guessing here.
	file, err := parser.ParseFile(fset, p, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", p, err)
	}
	testing := testingName(file)
	if testing == "" {
		return nil, nil
	}
	var out []Test
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || !isTestName(fn.Name.Name) || !takesTestingT(fn.Type, testing) {
			continue
		}
		out = append(out, Test{
			Scope: scope,
			Name:  fn.Name.Name,
			Path:  p,
			// fn.Pos() is the `func` keyword, which is the line a reviewer
			// reads the declaration on and the line a finding anchors to.
			Line: fset.Position(fn.Pos()).Line,
		})
	}
	return out, nil
}

// testingName is what the file calls the testing package: its alias where it
// has one, "." for a dot import, and "" for a file that does not import it at
// all and so can declare no test.
func testingName(file *ast.File) string {
	for _, spec := range file.Imports {
		if spec.Path == nil || spec.Path.Value != `"testing"` {
			continue
		}
		if spec.Name != nil {
			if spec.Name.Name == "_" {
				continue
			}
			return spec.Name.Name
		}
		return "testing"
	}
	return ""
}

// isTestName mirrors the rule cmd/go applies: a name prefixed "Test" whose
// next rune is not lower-case, plus "Test" itself.
//
// The same rule and not an approximation of it, because the set this gate
// reruns has to be a subset of the set `go test -run` will actually run. A
// helper named `Testify` matches a looser check and would be filtered for by a
// rerun that then reports "no tests to run".
func isTestName(name string) bool {
	const prefix = "Test"
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	if len(name) == len(prefix) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(name[len(prefix):])
	return !unicode.IsLower(r)
}

// takesTestingT reports whether the signature is a test's: one parameter of
// type *testing.T, no results, no type parameters.
//
// The signature and not the name alone. A helper `func TestHelper(t *testing.T,
// want int)` is not a test, and `FuzzXxx`, `ExampleXxx` and `BenchmarkXxx` are
// outside this slice's definition of new by their names.
func takesTestingT(ft *ast.FuncType, testing string) bool {
	if ft.TypeParams != nil || (ft.Results != nil && len(ft.Results.List) > 0) {
		return false
	}
	if ft.Params == nil || ft.Params.NumFields() != 1 {
		return false
	}
	star, ok := ft.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	if testing == "." {
		id, ok := star.X.(*ast.Ident)
		return ok && id.Name == "T"
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "T" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == testing
}
