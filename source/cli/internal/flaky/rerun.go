package flaky

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/junit"
	"lydite/lydite/internal/runner"
)

// Verdict is what the two runs established about one new test.
type Verdict string

const (
	// Agreed is two runs that reported the same outcome.
	Agreed Verdict = "agreed"
	// Disagreed is two runs that did not, which is the whole of what this
	// gate claims: not that a test is random, but that it answered twice and
	// differently.
	Disagreed Verdict = "disagreed"
	// Skipped is two runs that both skipped it. The outcomes agree and the
	// test's determinism was not examined, which are both true and neither of
	// which is a pass — so it is its own verdict rather than folded into
	// Agreed, where a row would count it among the tests it checked.
	Skipped Verdict = "skipped"
	// Unmeasured is a test one of the two reports does not record. It is
	// decided by absence from the report rather than by a parser guessing at
	// build tags, TestMain, or a package the component's argv excludes — the
	// report is what actually ran, and it answers all of those at once.
	Unmeasured Verdict = "unmeasured"
)

// Result is what the gate established about one new test.
//
// Run1 and Run2 are every outcome a run recorded under the key the verdict was
// reached on, and empty for a run whose report does not record it: an unexamined
// test must not render as a passing one. Command is the rerun's argv, which a
// finding carries so the author can reproduce a disagreement with one command
// rather than being told their test is haunted.
type Result struct {
	Test    Test
	Verdict Verdict
	Run1    []junit.Outcome
	Run2    []junit.Outcome
	// Why names the cause of an Unmeasured verdict, and is empty for every
	// other one. A gate that could not run never renders as one that passed,
	// so the reason travels with the count.
	Why     string
	Command string
}

// Identity is the key space one language's test outcomes are compared in.
//
// It is one value and not a reader per run, so run 1's report and the rerun's
// are always read the same way. Two runs compared across two key spaces agree
// about nothing: every test is absent from one of the maps.
type Identity int

const (
	// ByName is a language where a name alone identifies a test within the
	// scope one process is filtered over. Go is the only one: one `go test`
	// runs one package, and the compiler forbids two functions there with one
	// name.
	ByName Identity = iota
	// ByClassAndName is a language where it does not. cargo nextest runs every
	// binary in a crate in one invocation and vitest every file in a
	// component, and `shared_name` under two nextest binaries is two tests —
	// merged under one key, a flake in one is masked by a pass in the other.
	ByClassAndName
	// ByCase is a language whose report names the cases a test produced and not
	// always the test. Gradle reports a display name, and each run of a
	// parameterised test, under text the method's name is not in, so a test is
	// compared through every case the rerun attributes to it. The report a case
	// came from is part of its key: two modules can hold one class name.
	ByCase
)

// ReadOutcomes reads one report's per-test outcomes in this key space.
func (i Identity) ReadOutcomes(path string) (map[string]junit.Outcome, error) {
	if i == ByClassAndName {
		return junit.ReadOutcomesByClassFile(path)
	}
	return junit.ReadOutcomesFile(path)
}

// ReadRun reads what one run reported, from the single report its invocation
// names or from every report its patterns match. A pattern matching nothing
// leaves its tests out of the answer, where each is unmeasured.
//
// Under ByCase a key holds the outcome of every case reported under it, since
// several tests can share one. Under every other identity a key is one test and
// holds one outcome.
func (i Identity) ReadRun(dir string, inv runner.Invocation) (map[string][]junit.Outcome, error) {
	out := map[string][]junit.Outcome{}
	if i != ByCase {
		outcomes, err := i.ReadOutcomes(filepath.Join(dir, filepath.FromSlash(inv.JUnitReport)))
		if err != nil {
			return nil, err
		}
		for k, o := range outcomes {
			out[k] = []junit.Outcome{o}
		}
		return out, nil
	}
	reports, err := runner.MatchReports(dir, inv.JUnitReports)
	if err != nil {
		return nil, err
	}
	for _, report := range reports {
		cases, err := junit.ReadCasesByClassFile(filepath.Join(dir, filepath.FromSlash(report)))
		if err != nil {
			return nil, err
		}
		for k, outcomes := range cases {
			out[report+"\x00"+k] = outcomes
		}
	}
	return out, nil
}

// caseOf is the classname and the name in a key ReadRun gave a ByCase report.
func caseOf(key string) (classname, name string) {
	_, k, _ := strings.Cut(key, "\x00")
	classname, name, _ = strings.Cut(k, "\x00")
	return classname, name
}

// key is how a test is looked up in a map this identity produced.
func (i Identity) key(t Test) string {
	if i == ByClassAndName {
		return junit.ClassKey(t.Classname, t.Name)
	}
	return t.Name
}

// Options is what the rerun needs to know about the component whose new tests
// it is examining.
type Options struct {
	// Root is the scan root, which a Test's Scope is relative to.
	Root string
	// Dir is the component's directory relative to Root, which is where the
	// rerun runs — the same directory run 1 ran in, so a relative package
	// pattern and a relative report path mean the same thing to both.
	Dir string
	// Args are the component's declared runner arguments. The rerun copies
	// them minus the coverage flags, so the two runs differ in as little as
	// possible.
	Args []string
	// Env is the environment the rerun's child gets, PATH included. It is the
	// caller's to compose, because the directories a pinned tool needs and
	// the toolchain a component resolved are both things only the caller
	// holds.
	Env []string
	// Run1 is what ReadRun read of run 1, in Identity's key space. It is read
	// from the report the suite already wrote rather than by running anything
	// again: a run 1 performed here would be a third process, and the outcome
	// being compared against has to be the one the suite row reported.
	Run1 map[string][]junit.Outcome
	// Identity is how a test in this language is addressed in both reports.
	Identity Identity
	// Build turns one scope's new tests into the invocation that reruns them.
	// The caller closes over whatever the language needs — Go's relative
	// package pattern, Rust's plain OR-ed filter, TypeScript's file list — so
	// this package stays ignorant of any one runner's argv.
	Build func(scope string, tests []Test) (runner.Invocation, bool)
	// Log is where the rerun's own output goes. A nil one discards it.
	Log io.Writer
}

// maxCaseBatches bounds the reruns one scope takes under ByCase. Each is a cold
// build of its own, so without a bound a class of display-named tests costs one
// build per test and can outlast the job running it.
const maxCaseBatches = 3

// Rerun runs each scope's new tests a second time and compares the two
// outcomes, one result per test the gate examines.
//
// One invocation per scope holding a new test — not one per test, which would
// pay for a process per test, and not one for the component where the language
// groups more finely than that, which would rerun the whole suite. ByCase takes
// several where one report could not say which test a case belongs to, at most
// maxCaseBatches, and a test beyond them is Unmeasured. A scope with no test the
// rerun can address is never reached, since a filter matching nothing reports a
// pass for a run that ran nothing.
//
// The results are not one per test given. Under ByClassAndName a new name that
// run 1 recorded under two classnames is two tests, examined independently,
// and a declaration whose name no parser could read is carried through as a
// test nothing was established about.
//
// A rerun that exits non-zero is not a failure here. A runner writes a valid
// report for a suite whose tests failed, and a failing new test is the outcome
// this gate most wants to read. What cannot be measured is a report that was
// not written or will not parse, and that is said per test rather than
// returned. The error is for the run being cut short, where nothing was
// established about anything.
func Rerun(ctx context.Context, tests []Test, opts Options) ([]Result, error) {
	if len(tests) == 0 {
		return nil, nil
	}
	dir := filepath.Join(opts.Root, filepath.FromSlash(opts.Dir))
	units := expand(tests, opts)
	out := make([]Result, len(units))
	for i, u := range units {
		if r, decided := undecidable(u, opts); decided {
			out[i] = r
		}
	}
	for _, scope := range scopes(units) {
		runnable := runnableIn(units, scope, opts)
		if len(runnable) == 0 {
			continue
		}
		for n, batch := range batches(runnable, opts) {
			if n >= maxCaseBatches {
				for i, u := range units {
					if slices.Contains(batch, u) {
						out[i] = Result{Test: u, Verdict: Unmeasured,
							Why: "its class has more tests reported under other names than lydite reruns separately"}
					}
				}
				continue
			}
			inv, ok := opts.Build(scope, batch)
			if !ok {
				return nil, fmt.Errorf("no rerun invocation for %d tests in %s", len(batch), scope)
			}
			command := commandText(inv)
			outcomes, why := rerunScope(ctx, dir, inv, opts)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			for i, u := range units {
				if !slices.Contains(batch, u) {
					continue
				}
				if opts.Identity == ByCase {
					out[i] = compareCases(u, batch, opts, outcomes, why, command)
				} else {
					out[i] = compare(u, opts.Identity.key(u), opts, outcomes, why, command)
				}
			}
		}
	}
	return out, nil
}

// commandText is the rerun as a report shows it: one line, which bash reads
// back as the argv it ran, less what the invocation leaves out of ShownArgs.
func commandText(inv runner.Invocation) string {
	args := inv.Args
	if inv.ShownArgs != nil {
		args = inv.ShownArgs
	}
	words := []string{shellWord(inv.Name)}
	for _, a := range args {
		words = append(words, shellWord(a))
	}
	return strings.Join(words, " ")
}

// bareWord is an argument bash takes as it is written.
var bareWord = regexp.MustCompile(`^[A-Za-z0-9_./:=,@%+-]+$`)

// shellWord is one argument as one bash word: every character of it prints, none
// is a backtick, and bash reads it back as exactly the argument. An argument can
// hold text the change's author wrote (a test's name, a file's path, a declared
// argument), so a line break shown as one would draw rows of its own beside the
// verdict, and an escape only Go reads would rerun some other test. A comment
// quotes the word in a fence and rewrites three backticks to three single
// quotes, which would close the quoting and leave the rest to the shell as
// syntax. It is never cut, since a command missing its end cannot be pasted.
func shellWord(arg string) string {
	if bareWord.MatchString(arg) {
		return arg
	}
	// U+FFFD prints, and is also what a byte that is not UTF-8 reads as.
	coded := func(r rune) bool { return !strconv.IsPrint(r) || r == utf8.RuneError || r == '`' }
	if !strings.ContainsFunc(arg, coded) {
		return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	}
	var b strings.Builder
	b.WriteString("$'")
	for i, r := range arg {
		switch {
		case coded(r):
			_, size := utf8.DecodeRuneInString(arg[i:])
			for _, c := range []byte(arg[i : i+size]) {
				fmt.Fprintf(&b, `\x%02x`, c)
			}
		case r == '\\' || r == '\'':
			b.WriteRune('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// batches splits one scope's tests into the sets that are rerun together.
//
// Under ByCase a set holds at most one method per class whose cases do not carry
// its name, so a case no other method's name accounts for is that one's. Two of
// them in one run would leave a test that ran nothing looking like one that
// ran, on the other's cases. Every declaration of one method is in one set,
// since one filter selects them all.
func batches(tests []Test, opts Options) [][]Test {
	if opts.Identity != ByCase {
		return [][]Test{tests}
	}
	var out [][]Test
	unnamed := map[string]int{}
	set := map[string]int{}
	for _, t := range tests {
		i, placed := set[method(t)]
		if !placed {
			if slices.ContainsFunc(tests, func(d Test) bool {
				if method(d) != method(t) {
					return false
				}
				run1 := casesNear(d, tests, opts.Run1)
				return classRan(run1, d.Classname) && !named(d, run1)
			}) {
				i = unnamed[t.Classname]
				unnamed[t.Classname]++
			}
			set[method(t)] = i
		}
		if i == len(out) {
			out = append(out, nil)
		}
		out[i] = append(out[i], t)
	}
	return out
}

// named reports whether run 1 recorded a case of t's class that carries t's
// name.
func named(t Test, run1 map[string][]junit.Outcome) bool {
	for k := range run1 {
		if carries(k, t) {
			return true
		}
	}
	return false
}

// carries reports whether a case is spelled with the test's own name: the
// method bare as JUnit 4 reports it, with its parameter list as JUnit 5 does,
// or with the index a parameterised runner appends. Where t is internal,
// only its JVM name is its own: the name, a "$" and the module's name.
func carries(key string, t Test) bool {
	classname, name := caseOf(key)
	rest, ok := strings.CutPrefix(name, t.Name)
	if !ok || classname != t.Classname {
		return false
	}
	if t.Internal {
		return strings.HasPrefix(rest, "$")
	}
	return rest == "" || rest[0] == '(' || rest[0] == '['
}

// casesOf is every case that is t's, in order: those carrying its name in
// either run, and those of the rerun carrying no name in the batch when t is
// the class's unnamed test.
//
// A class whose tests are all named shares such a case between them, since it
// is something the filter selected and none of them accounts for.
func casesOf(t Test, batch []Test, run1, run2 map[string][]junit.Outcome) []string {
	var out []string
	for k := range run1 {
		if carries(k, t) {
			out = append(out, k)
		}
	}
	shared := !slices.ContainsFunc(batch, func(b Test) bool {
		return b.Classname == t.Classname && !named(b, run1)
	})
	takesRest := shared || !named(t, run1)
	for k := range run2 {
		if classname, _ := caseOf(k); classname != t.Classname {
			continue
		}
		claimed := slices.ContainsFunc(batch, func(b Test) bool { return carries(k, b) })
		if carries(k, t) || takesRest && !claimed {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// compareCases is what a test's cases establish together: a disagreement in
// any is the test's, and one that could not be compared leaves the test
// unmeasured. Skipped is a test none of whose cases ran. A test no report shows
// ran can only disagree, since an agreement may be the other declaration's.
func compareCases(t Test, batch []Test, opts Options, run2 map[string][]junit.Outcome, why, command string) Result {
	opts.Run1, run2 = casesNear(t, batch, opts.Run1), casesNear(t, batch, run2)
	worst := Result{Test: t, Command: command, Verdict: Unmeasured,
		Why: cmp.Or(why, "the rerun's report records no case of it")}
	order := []Verdict{Skipped, Agreed, Unmeasured, Disagreed}
	for i, k := range casesOf(t, batch, opts.Run1, run2) {
		r := compare(t, k, opts, run2, why, command)
		if i == 0 || slices.Index(order, r.Verdict) > slices.Index(order, worst.Verdict) {
			worst = r
		}
	}
	if worst.Verdict != Disagreed && !shownToRun(t, batch, opts.Run1) {
		worst.Verdict = Unmeasured
		worst.Why = cmp.Or(why, "another file declares the same class and method, and no report shows that this one ran")
	}
	return worst
}

// method is the class and method Gradle filters by. Two files declare one when
// two modules or source sets hold the same class.
func method(t Test) string { return fmt.Sprint(key(t), t.Internal) }

// testModule is the directory of the Gradle module t is declared in, and
// reportModule that of the module whose test task wrote the report a ByCase key
// names. Each starts with a "/", the component's own directory aside, and is the
// whole path where the layout is not Gradle's, which equals no module.
func testModule(t Test) string {
	module, _, _ := strings.Cut("/"+scopeRelative(t.Scope, t.Path), "/src/")
	return module
}

func reportModule(key string) string {
	report, _, _ := strings.Cut(key, "\x00")
	module, _, _ := strings.Cut("/"+report, "/build/")
	return module
}

// casesNear is the part of a run that can hold t's cases: all of it, unless
// another of tests declares the same method. A report of that one's module is
// then left out, and one of a module declaring neither is kept for both.
func casesNear(t Test, tests []Test, run map[string][]junit.Outcome) map[string][]junit.Outcome {
	others := map[string]bool{}
	for _, d := range tests {
		if method(d) == method(t) && testModule(d) != testModule(t) {
			others[testModule(d)] = true
		}
	}
	out := map[string][]junit.Outcome{}
	for k, outcomes := range run {
		if !others[reportModule(k)] {
			out[k] = outcomes
		}
	}
	return out
}

// shownToRun reports whether a case of t's class and name can be told to be t's
// and not that of another of tests declaring the same method: t is the only
// declaration in its module, and its module's report holds the class.
func shownToRun(t Test, tests []Test, run1 map[string][]junit.Outcome) bool {
	alone := true
	for _, d := range tests {
		if d == t || method(d) != method(t) {
			continue
		}
		if testModule(d) == testModule(t) {
			return false
		}
		alone = false
	}
	if alone {
		return true
	}
	for k := range run1 {
		if classname, _ := caseOf(k); classname == t.Classname && reportModule(k) == testModule(t) {
			return true
		}
	}
	return false
}

// expand is the tests the gate will examine, one per test the rerun can
// address plus one per test it cannot.
//
// Under ByName a test is already its own identity and the list is unchanged.
// Under ByClassAndName a bare name is not: the classnames it ran under are
// read back out of run 1's own report, which is what actually ran, rather than
// computed from the source layout. A name recorded under two classnames is two
// tests — ADR 0041's `shared_name` in `nextestprobe::a` and `nextestprobe::b` —
// and each is examined on its own, so a flake in one binary is not masked by a
// pass in another.
//
// A name run 1 recorded under no classname at all is kept once, with none, and
// is what undecidable answers for.
func expand(tests []Test, opts Options) []Test {
	switch opts.Identity {
	case ByName:
		return tests
	case ByCase:
		return distinct(tests)
	}
	var out []Test
	seen := map[string]bool{}
	for _, t := range tests {
		if t.Unreadable {
			out = append(out, t)
			continue
		}
		classnames := classnamesOf(opts.Run1, t.Name)
		if len(classnames) == 0 {
			out = append(out, t)
			continue
		}
		for _, cn := range classnames {
			u := anchor(tests, t, cn)
			u.Classname = cn
			if seen[key(u)] {
				// One name declared in two files within one scope is one test
				// per classname the report holds, not one per declaration: two
				// units with one identity would be examined twice and make one
				// disagreement two identical findings.
				continue
			}
			seen[key(u)] = true
			out = append(out, u)
		}
	}
	return out
}

// distinct is tests with the overloads of one method in one file kept once: one
// filter selects them all and one identity names them. An internal overload has
// a JVM name of its own, so it is another method, and the same class and method
// in another file is another module's or source set's test.
func distinct(tests []Test) []Test {
	var out []Test
	seen := map[string]bool{}
	for _, t := range tests {
		k := t.Path + "\x00" + method(t)
		if !t.Unreadable && seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, t)
	}
	return out
}

// anchor is the declaration a classname's test is reported at.
//
// A vitest classname is the file's own path relative to the component, so the
// declaration in that file is the one an author reads the finding on. Nothing
// ties a nextest binary to a file that way, so a name declared in several
// files there anchors to the first of them — over-reporting the location in
// the direction ADR 0039 already chose, rather than guessing at cargo's target
// naming.
func anchor(tests []Test, t Test, classname string) Test {
	for _, c := range tests {
		if c.Scope == t.Scope && c.Name == t.Name && scopeRelative(c.Scope, c.Path) == classname {
			return c
		}
	}
	return t
}

// scopeRelative names a path the way the directory the rerun runs in does,
// which is the scope's own.
func scopeRelative(scope, p string) string {
	if scope == "" || scope == "." {
		return p
	}
	return strings.TrimPrefix(p, scope+"/")
}

// classnamesOf is every classname run 1 recorded name under, sorted.
//
// Found by the key's own encoding rather than by a second one: junit.ClassKey
// puts a NUL between the halves and no producer can write one into either, so
// a key ending in ClassKey("", name) is that name under some classname and
// nothing else can be.
func classnamesOf(run1 map[string][]junit.Outcome, name string) []string {
	if name == "" {
		return nil
	}
	suffix := junit.ClassKey("", name)
	var out []string
	for k := range run1 {
		if strings.HasSuffix(k, suffix) {
			out = append(out, strings.TrimSuffix(k, suffix))
		}
	}
	slices.Sort(out)
	return out
}

// undecidable is the result of a test the rerun cannot address at all, and
// whether it is one.
//
// Neither case reaches an invocation. A test with no name has nothing to
// filter for, and a name run 1 recorded under no classname has no key the
// rerun's report could be read back under — running either would cost a
// process to establish the same nothing.
func undecidable(t Test, opts Options) (Result, bool) {
	switch {
	case t.Unreadable:
		return Result{Test: t, Verdict: Unmeasured,
			Why: cmp.Or(t.Why, "a test is declared here whose name a parser could not read")}, true
	case opts.Identity == ByClassAndName && t.Classname == "",
		opts.Identity == ByCase && !classRan(opts.Run1, t.Classname):
		return Result{Test: t, Verdict: Unmeasured, Why: "run 1's report does not record it"}, true
	}
	return Result{}, false
}

// classRan reports whether run 1 recorded any case of a class. No case has an
// empty classname, so a top-level function's never did.
func classRan(run1 map[string][]junit.Outcome, classname string) bool {
	for k := range run1 {
		if c, _ := caseOf(k); c == classname {
			return true
		}
	}
	return false
}

// runnableIn is the tests of one scope the rerun can address, in order.
func runnableIn(units []Test, scope string, opts Options) []Test {
	var out []Test
	for _, u := range units {
		if u.Scope != scope {
			continue
		}
		if _, decided := undecidable(u, opts); decided {
			continue
		}
		out = append(out, u)
	}
	return out
}

// rerunScope executes one scope's rerun and reads the report it wrote,
// answering the reason there is none instead.
//
// Each report path is cleared before the run rather than trusted to be
// overwritten. It is one path for every scope a component reruns, so a scope
// whose rerun wrote nothing would otherwise be measured from the last one that
// did — which is the gate reading one scope's outcomes as another's.
func rerunScope(ctx context.Context, dir string, inv runner.Invocation, opts Options) (map[string][]junit.Outcome, string) {
	if inv.JUnitReport != "" {
		report := filepath.Join(dir, filepath.FromSlash(inv.JUnitReport))
		if err := os.MkdirAll(filepath.Dir(report), 0o750); err != nil {
			return nil, "the rerun's report directory could not be made: " + err.Error()
		}
		if err := os.Remove(report); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, "a report left by an earlier rerun could not be removed: " + err.Error()
		}
	}
	if err := runner.ClearReports(dir, inv.JUnitReports); err != nil {
		return nil, "the reports of an earlier run could not be removed: " + gitdiff.Reportable(err.Error())
	}
	out := opts.Log
	if out == nil {
		out = io.Discard
	}
	inv.Run(ctx, dir, opts.Env, out)
	outcomes, err := opts.Identity.ReadRun(dir, inv)
	if err != nil {
		return nil, "the rerun wrote no report lydite could read: " + gitdiff.Reportable(err.Error())
	}
	return outcomes, ""
}

// compare is what the outcomes two runs recorded under one key of a test
// establish.
//
// The key is the test's own unless it is a case not carrying the test's name.
// Another test of the class may have recorded some of run 1's outcomes under
// such a key, and where those differ nothing says which were this test's: a
// rerun they can account for establishes nothing.
func compare(t Test, k string, opts Options, run2 map[string][]junit.Outcome, why, command string) Result {
	one, two := opts.Run1[k], run2[k]
	own := opts.Identity != ByCase || carries(k, t)
	r := Result{Test: t, Command: command, Run1: one, Run2: two}
	switch {
	case len(two) == 0 && why != "":
		r.Verdict, r.Why = Unmeasured, why
	case len(one) == 0 && len(two) == 0:
		r.Verdict, r.Why = Unmeasured, "neither run's report records it"
	case len(one) == 0:
		r.Verdict, r.Why = Unmeasured, "run 1's report does not record it"
	case len(two) == 0:
		r.Verdict, r.Why = Unmeasured, "the rerun's report does not record it"
	case disagree(one, two, own):
		r.Verdict = Disagreed
	case !own && len(slices.Compact(slices.Sorted(slices.Values(one)))) > 1:
		r.Verdict, r.Why = Unmeasured, "several cases of its class share one name in run 1, with different outcomes"
	case slices.Contains(two, junit.Skip) && !slices.Contains(two, junit.Fail):
		// A pass beside the skip may be of either case, so it does not show
		// that the skipped one ran.
		r.Verdict = Skipped
	default:
		r.Verdict = Agreed
	}
	return r
}

// disagree reports whether run 1's outcomes under a key cannot account for the
// rerun's, whichever of them are the test's.
//
// They cannot when the rerun recorded an outcome run 1 did not, or recorded one
// more often than run 1 in no more cases: some case then changed its outcome.
// In more cases, the extra one may be a case run 1 did not have. Every one of
// run 1's outcomes is the test's under its own key, so there one the rerun did
// not record is a disagreement too.
func disagree(one, two []junit.Outcome, own bool) bool {
	for _, o := range []junit.Outcome{junit.Pass, junit.Fail, junit.Skip} {
		n1, n2 := count(one, o), count(two, o)
		if n1 == 0 && n2 > 0 || own && n1 > 0 && n2 == 0 || n2 > n1 && len(two) <= len(one) {
			return true
		}
	}
	return false
}

// count is how many of the outcomes are o.
func count(outcomes []junit.Outcome, o junit.Outcome) int {
	n := 0
	for _, have := range outcomes {
		if have == o {
			n++
		}
	}
	return n
}

// scopes is the rerun units the tests sit in, first-seen order, each once. The
// tests arrive sorted by scope, so this is one invocation per scope and never
// two over the same one.
func scopes(tests []Test) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range tests {
		if seen[t.Scope] {
			continue
		}
		seen[t.Scope] = true
		out = append(out, t.Scope)
	}
	return out
}

// key identifies a test by its scope, the classname it is reported under where
// its language has one, and its name.
func key(t Test) string { return t.Scope + "\x00" + t.Classname + "\x00" + t.Name }
