// Package runner turns a component's declared runner into the three
// invocations lydite needs of the same suite.
//
// lydite orchestrates; it does not know how to run anyone's tests and must
// not learn. A runner names a test command lydite invokes — `go test`,
// `cargo nextest`, `vitest` — and this package holds the small amount lydite
// has to know about each: which language it implies, and how to ask that
// tool for a variant of the same run.
//
// The three variants exist for reasons that do not overlap:
//
//   - Plain is the fast path. Mutation runs the suite once per mutant, so
//     anything the coverage gate needs and a mutant does not is pure cost
//     multiplied by the number of mutants.
//   - Instrumented is the coverage gate, and mutation's baseline.
//   - BuildOnly tells an unviable mutant from a killed one. Both exit
//     non-zero, so without a compile step first the mutation score silently
//     inflates: every mutant that does not compile counts as killed.
//
// Deriving all three from one declaration is what stops them disagreeing
// about which tests they run. Instrumentation is not a flag that can be
// spliced into an arbitrary command: Go appends -coverprofile, and Rust
// replaces the runner outright with cargo llvm-cov. A single command string
// carrying a placeholder covers the first case and has nowhere to put the
// second, which is why a component either names a runner or opts out of the
// derived variants entirely.
//
// Building a variant executes nothing: it returns argv, and the tests assert
// argv, matching internal/rust and internal/typescript — a unit test that
// shells out to a foreign toolchain tests the machine it runs on. Preparing a
// runner is the one thing here that does real work, because provisioning a
// pinned tool is not expressible as a command someone else runs.
package runner

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"lydite/lydite/internal/cargotool"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/gotool"
	"lydite/lydite/internal/nodedeps"
)

// Name identifies a runner in a component declaration.
type Name string

// The runners lydite ships. A component names one of these or supplies its
// own command.
const (
	// GoTest is `go test`.
	GoTest Name = "go-test"
	// CargoNextest is `cargo nextest run`.
	CargoNextest Name = "cargo-nextest"
	// CargoLLVMCovNextest is `cargo llvm-cov nextest`, for a component that
	// wants the instrumented form as its plain one too.
	CargoLLVMCovNextest Name = "cargo-llvm-cov-nextest"
	// Vitest is `vitest run`.
	Vitest Name = "vitest"
	// Jest is `jest`.
	Jest Name = "jest"
	// PythonPytest is `python3 -m pytest`.
	PythonPytest Name = "python-pytest"
	// GradleKotlin is a Kotlin project's tests through its Gradle wrapper.
	GradleKotlin Name = "gradle-kotlin"
)

// Lang is the language a source file is written in. A runner implies one and
// never declares it: a component naming cargo-nextest can only be Rust, and a
// second statement of that could only disagree with the first.
type Lang string

// The languages lydite runs.
const (
	// Go is the Go toolchain.
	Go Lang = "go"
	// Rust is the Cargo toolchain.
	Rust Lang = "rust"
	// TypeScript is the Node toolchain.
	TypeScript Lang = "typescript"
	// Python is the interpreter and the packages a repository installs for it.
	Python Lang = "python"
	// Kotlin is .kt source, built and tested by Gradle. A .kts script is not
	// Kotlin source.
	Kotlin Lang = "kotlin"
)

// The languages lydite recognises as source and has no runner for. No runner
// implies one, so nothing that resolves a suite, a coverage report or a
// toolchain through a runner ever meets one. What does meet one is a question
// asked of a path or of a component's declared lang: whether some component
// claims the file, how its grammar reads it, whether anything scans it.
const (
	// Shell is a shell script, which lydite reads as source and runs no tool
	// over.
	Shell Lang = "shell"
)

// sourceExts is the file extensions each language's source is written in.
//
// The orphan gate reads this to decide whether a file is code some component
// ought to be testing, and that question is worth asking of a language lydite
// runs nothing for: a component declaring a raw command claims the files under
// its directory whatever they are written in, so a script under no component
// and no exclude is code tested by nobody — exactly what the gate exists to
// name. An extension no language here claims stays out, because demanding an
// exclude for a README or a Makefile is paperwork for a question lydite cannot
// act on either way.
//
// It lives beside the Lang constants so the two cannot come apart. A language
// with a runner and no extensions is one whose files the gate is blind to, and
// TestEveryRunnersLangHasSourceExts refuses that.
var sourceExts = map[Lang][]string{
	Go:         {".go"},
	Rust:       {".rs"},
	TypeScript: {".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs"},
	Python:     {".py"},
	Shell:      {".sh", ".bash"},
	Kotlin:     {".kt"},
}

// Runs reports whether lydite has a runner for the language, which is what a
// caller asks before resolving anything a runner is the source of — a suite,
// an instrumented variant, a language's scanners. A Lang answering false is
// one a file's extension resolves to and nothing beyond a path question reads.
//
// Read off the registry, so a language that gains or loses a runner cannot
// leave a second list of which languages have one behind.
func Runs(l Lang) bool { return runLangs[l] }

// runLangs is the set of languages the registry's runners imply.
var runLangs = func() map[Lang]bool {
	out := map[Lang]bool{}
	for _, r := range registry {
		out[r.Lang] = true
	}
	return out
}()

// SourceExtsFor returns the extensions one language's source is written in,
// or nothing for a component whose runner implies no language. It reads the
// same table the orphan gate does so the two cannot come apart.
func SourceExtsFor(l Lang) []string {
	return sourceExts[l]
}

// ReportExtsFor returns the extensions of the files a coverage report of one
// language's runner speaks for, which is what scopes a diff to a component.
//
// It is SourceExtsFor but for Kotlin, whose reports cover the Java compiled
// beside it. Java stays out of sourceExts, because a source language there is
// one the orphan gate demands a component for.
func ReportExtsFor(l Lang) []string {
	if l == Kotlin {
		return append([]string{".java"}, sourceExts[l]...)
	}
	return sourceExts[l]
}

// LangForExt returns the language a source file's extension belongs to, and
// whether it belongs to one at all. It reads the same table SourceExtsFor
// does, so a language that gains an extension gains it in both directions at
// once. The answer may be a language lydite runs nothing for, which Runs is
// what separates.
//
// Built once into a reverse map rather than ranging over the table, so the
// answer cannot depend on map iteration order. No extension belongs to two
// languages today and TestNoExtensionBelongsToTwoLanguages refuses one that
// does — but a reverse lookup that ranges would answer differently run to run
// in the window before anyone noticed, and orphan.Unscanned groups its warning
// by language, so the same tree would name a different one each time.
func LangForExt(ext string) (Lang, bool) {
	lang, ok := langByExt[ext]
	return lang, ok
}

// langByExt is sourceExts inverted. A duplicate extension would be lost here
// rather than answered inconsistently, which is what the test protects.
var langByExt = func() map[string]Lang {
	out := map[string]Lang{}
	for lang, exts := range sourceExts {
		for _, e := range exts {
			out[e] = lang
		}
	}
	return out
}()

// SourceExts returns every extension the languages lydite recognises are
// written in, lowercase and dot-prefixed, sorted. It is the whole table,
// runners or not: it answers what counts as source, which is a question about
// the file rather than about what lydite would run over it.
func SourceExts() []string {
	var out []string
	for _, exts := range sourceExts {
		out = append(out, exts...)
	}
	sort.Strings(out)
	return out
}

// Variant is which of the three forms of a suite is wanted.
type Variant string

const (
	// Plain runs the suite with nothing added.
	Plain Variant = "plain"
	// Instrumented runs it under coverage instrumentation.
	Instrumented Variant = "instrumented"
	// BuildOnly compiles without running anything.
	BuildOnly Variant = "build-only"
)

// Invocation is one command to run, in a component's directory.
type Invocation struct {
	// Name is the program, resolved on PATH by the caller.
	Name string
	// Args is its argv, excluding Name.
	Args []string
	// ShownArgs is the argv a report shows for a reader to run, or nil where it
	// is Args: an argument naming a file only this machine holds is left out.
	ShownArgs []string
	// CoverageReport is where the instrumented variant writes its report,
	// relative to the component directory. Empty for every other variant,
	// and for a runner whose report path is a fixed convention the reader
	// already knows.
	CoverageReport string
	// CoverageReports and JUnitReports are patterns, relative to the component
	// directory, for a runner that writes one report per module or test class
	// and so has no single path to name.
	CoverageReports []string
	JUnitReports    []string
	// OwnProcessGroup asks the caller to run the command as the leader of a
	// process group of its own, so that stopping it stops what it started.
	OwnProcessGroup bool
	// JUnitReport is where the run writes a JUnit XML file, relative to the
	// component directory, or empty when this runner emits none. The
	// quality-history ledger records test counts, which is a number no
	// coverage report carries.
	JUnitReport string
	// Optional marks a preparation step whose failure is not the run
	// failing. A suite invocation is never optional.
	Optional bool
	// PathDirs is directories this command needs at the front of PATH: the
	// cache directory of a pinned tool, so the invocation stays the one a
	// reader could type — `cargo nextest run`, not an absolute path into a
	// version-keyed cache.
	//
	// Directories rather than a finished "PATH=..." entry, because a child's
	// environment is a flat list where the last occurrence of a key wins:
	// two callers each building their own PATH produce two entries and one
	// of them is discarded without a trace. toolchain.Compose is the single
	// place that turns every caller's directories into the one entry.
	PathDirs []string
}

// Runner is what lydite knows about one test command.
type Runner struct {
	// Name is the value a component declares.
	Name Name
	// Lang is the language this runner implies.
	Lang Lang
	// Build constructs one variant's invocation, with args from the
	// component declaration placed ahead of anything the variant adds.
	Build func(variant Variant, args []string) (Invocation, bool)
	// Prepare puts in place what the runner needs before the named variant
	// will work, or is nil when it needs nothing.
	//
	// It lives on the runner rather than in the command so the command layer
	// carries no per-language branch — the thing this registry exists to
	// remove. dir is the component's directory, root is the directory this
	// dir was declared under — the scan root for an ordinary run, or empty
	// when the caller has none to give and an upward walk should read the
	// bound off the tree instead — override is typescript.install, and out
	// is where a step's own output goes.
	//
	// It takes the invocation that is about to run, not the variant that
	// named it, because what a runner needs is a property of the command
	// rather than of the label: `cargo-llvm-cov-nextest`'s *plain* variant
	// runs through cargo-llvm-cov, and a rule keyed on the variant answers
	// "not instrumented" for the one invocation that needs the
	// instrumentation. Reading it off the command leaves one statement of
	// what each variant runs, in the function that builds it.
	//
	// Every runner needs one, for unrelated reasons. A JavaScript component
	// has no node_modules on a fresh checkout and every import fails before a
	// test is collected; a Rust component needs the pinned cargo-nextest,
	// which is not a degradation when absent but a component that cannot run
	// at all, and the tool config that turns its JUnit report on; a Go
	// component needs the pinned wrapper its instrumented variant runs
	// through. Its plain variant is `go test`, which needs nothing — the
	// toolchain fetches what a build needs on the way past — so this one is
	// read off the invocation like the rest. A Python component imports what
	// its manifest declares and pip fetches none of it on the way past a
	// collection, so every variant of that one needs the install.
	Prepare func(ctx context.Context, inv Invocation, dir, root, override string, env executil.Env, out io.Writer) error
}

// registry is the whole set, keyed by declared name.
var registry = map[Name]Runner{
	GoTest:              {Name: GoTest, Lang: Go, Build: buildGoTest, Prepare: installGoTestsum},
	CargoNextest:        {Name: CargoNextest, Lang: Rust, Build: buildCargoNextest, Prepare: installCargoTools},
	CargoLLVMCovNextest: {Name: CargoLLVMCovNextest, Lang: Rust, Build: buildCargoLLVMCovNextest, Prepare: installCargoTools},
	Vitest:              {Name: Vitest, Lang: TypeScript, Build: buildVitest, Prepare: installNodeDeps},
	Jest:                {Name: Jest, Lang: TypeScript, Build: buildJest, Prepare: installNodeDeps},
	PythonPytest:        {Name: PythonPytest, Lang: Python, Build: buildPytest, Prepare: installPythonDeps},
	GradleKotlin:        {Name: GradleKotlin, Lang: Kotlin, Build: buildGradleDefaults, Prepare: checkGradleWrapper},
}

// Lookup returns the runner a component declared.
func Lookup(name Name) (Runner, bool) {
	r, ok := registry[name]
	return r, ok
}

// Names returns every declarable runner name, sorted, for error messages
// that tell the reader what they could have written instead.
func Names() []string {
	out := make([]string, 0, len(registry))
	for n := range registry {
		out = append(out, string(n))
	}
	sort.Strings(out)
	return out
}

// ReportDir is where lydite puts the reports it asks a runner to write,
// relative to the component directory. One directory so a component's
// artefacts are collectable without knowing which runner produced them.
const ReportDir = ".lydite-reports"

func report(name string) string { return path.Join(ReportDir, name) }

// coverageDir is where a runner writes coverage, under ReportDir and never at
// it.
//
// A JavaScript runner is handed this directory and empties it before the run,
// and for a component rooted at the scan root ReportDir is where every
// component's log lives. Pointing a runner at the directory holding another
// component's output is a data-loss bug rather than an untidy layout.
var coverageDir = path.Join(ReportDir, "coverage")

// junitReport is where every runner that can be made to write one puts its
// JUnit XML, relative to the component directory.
//
// One path for every runner, because only one component can be running in a
// given directory tree at a time — the scheduler serialises components whose
// roots overlap, since two suites installing into and building in one tree is
// not a race either of them can report honestly — so there is nobody to
// collide with.
var junitReport = report("junit.xml")

// goTestArgs defaults to the module's whole package tree, because a `go
// test` with no package argument tests the current directory alone — a
// component that declared no args would report a pass having run almost
// nothing.
func goTestArgs(args []string) []string {
	if len(args) == 0 {
		return []string{"./..."}
	}
	return args
}

// buildGoTest derives Go's three variants.
//
// The instrumented form carries -coverpkg=./... as well as -coverprofile.
// Without it Go instruments only the package under test, so code exercised
// solely through another package's tests is recorded as uncovered: layered
// code is penalised exactly in proportion to how well it is layered, and a
// pull request whose new code is fully exercised from its caller fails the
// patch gate. The build-only variant is `go build`, not `go vet` or a
// compile-only test flag, because what it has to answer is whether the
// package compiles at all.
//
// That -coverpkg is a default and not a ceiling. The coverage flags are placed
// before the component's declared args and `go test` honours the last
// occurrence of a repeated flag, so a component that declares its own
// -coverpkg narrows what its coverage is measured against — the tree lydite
// would instrument is a guess at the one the component means, and the
// component is the side that knows. It is the opposite choice from GoRerun,
// which appends -run and -count=1 after the declared args so a declared
// duplicate cannot win; there the filter is the whole point of the invocation
// and a component may not overrule it.
// The coverage flags reach the instrumented variant alone. `go test
// -coverpkg=X` instruments with no -cover of its own, so a declared coverage
// flag — written for the gate, which is the instrumented variant — otherwise
// buys the plain and build-only variants an instrumentation nothing reads.
// Plain is what mutation runs once per mutant, where that is paid thousands of
// times. The strip is local to the argv: Producer reads the declared args
// itself, and a coverage scope removed before it sees them is a component
// whose measured tree goes unnamed.
func buildGoTest(variant Variant, args []string) (Invocation, bool) {
	pkgs := goTestArgs(args)
	switch variant {
	case Plain:
		return Invocation{Name: "go", Args: append([]string{"test"}, goTestUninstrumented(pkgs)...)}, true
	case Instrumented:
		profile := path.Join(coverageDir, "coverage.out")
		// Through the pinned wrapper, because `go test` writes no report and
		// the ledger records test counts. Everything after `--` is the `go
		// test` command that would otherwise have run, unchanged, so what is
		// measured does not depend on the wrapper.
		//
		// Only the instrumented variant. The plain one is what mutation runs
		// once per mutant (through GoMutationSuite), where a JUnit report is written and discarded
		// thousands of times and the wrapper is a process in the way of the
		// thing being timed.
		return Invocation{
			Name: gotestsumName,
			Args: append([]string{
				"--format", "pkgname",
				"--junitfile", junitReport,
				"--",
				"-coverprofile=" + profile, "-coverpkg=./...",
			}, pkgs...),
			CoverageReport: profile,
			JUnitReport:    junitReport,
			PathDirs:       []string{gotestsumBinDir()},
		}, true
	case BuildOnly:
		return Invocation{Name: "go", Args: append([]string{"build"}, goBuildArgs(pkgs)...)}, true
	default:
		return Invocation{}, false
	}
}

// rerunJUnitReport is where the flaky gate's second run writes its report,
// beside run 1's and never over it.
//
// Its own path because the ledger records run 1's counts: a rerun of five
// tests overwriting them would put "5 tests" in the quality history of a
// component that ran six hundred. One path for every package a component
// reruns, since the reruns are sequential and the caller reads each report
// before the next one starts — and the caller clears the path first, so a
// package whose rerun wrote nothing cannot be measured from the last one that
// did.
var rerunJUnitReport = report("flaky-rerun.xml")

// GoJUnitPlain is the plain Go suite run through the pinned wrapper, so it
// writes a JUnit report without being instrumented.
//
// The flaky gate reads a test's first outcome out of the report run 1 already
// wrote, and under --no-coverage the plain variant is `go test`, which writes
// none. Asking for the gate therefore has to make the run write one whichever
// variant it ran (ADR 0039).
//
// A function of its own and not a fourth Variant, because the wrapper must
// stay off the Plain variant itself: mutation runs Plain once per mutant, and
// a JUnit report written and discarded thousands of times is a process in the
// way of the thing being timed (ADR 0027). A variant is what every runner
// answers for; this is one language's plain invocation with one report added,
// asked for by the one caller that needs it.
func GoJUnitPlain(args []string) (Invocation, bool) {
	return Invocation{
		Name:        gotestsumName,
		Args:        append([]string{"--format", "pkgname", "--junitfile", junitReport, "--"}, goTestArgs(args)...),
		JUnitReport: junitReport,
		PathDirs:    []string{gotestsumBinDir()},
	}, true
}

// GoRerun is the flaky gate's second run: one package's named tests, filtered
// by an anchored -run pattern, in a process of their own.
//
// args is the component's declared `go test` arguments, which the rerun copies
// so the two runs differ in as little as possible — `-race` included, since a
// race detector present in one run and absent in the other makes two outcomes
// disagree for a reason that is not the test's. The coverage flags are dropped
// and the declared package patterns are replaced by pkg: a second profile
// written to the component's coverage.out would overwrite the measurement the
// coverage gate is about to read, and a rerun of the whole tree is not a rerun
// of the new tests.
//
// -run and -count=1 are appended after the declared flags so they win a
// duplicate, and -count=1 is the whole point of the invocation: run 2's argv
// is by construction a cacheable subset of a run that just happened, so
// without it Go serves run 1's own result and the gate reports determinism
// having executed nothing. That is the exact mirror of ADR 0027's rule that
// mutation must never pass -count=1, and neither is a mistake in the other's
// direction.
//
// It answers false for an empty name set. A rerun of no tests would be a
// `go test` with a pattern matching nothing, which prints `ok` and reports a
// pass for a filter that ran nothing at all.
func GoRerun(args []string, pkg string, names []string) (Invocation, bool) {
	if len(names) == 0 || pkg == "" {
		return Invocation{}, false
	}
	test := append(goTestFlags(args), "-run", RunPattern(names), "-count=1", pkg)
	return Invocation{
		Name:        gotestsumName,
		Args:        append([]string{"--format", "pkgname", "--junitfile", rerunJUnitReport, "--"}, test...),
		JUnitReport: rerunJUnitReport,
		PathDirs:    []string{gotestsumBinDir()},
	}, true
}

// RunPattern is the anchored alternation `go test -run` takes for an exact set
// of top-level test names.
//
// Anchored at both ends, so `-run TestFoo` cannot also select `TestFooBar`:
// the set the gate reruns has to be the set it decided was new, and a rerun
// that quietly widens it reports outcomes for tests nobody wrote. The names
// are spliced in unescaped, which is safe because they are Go identifiers —
// the only characters a compiler accepts in one are letters, digits and
// underscore, none of which mean anything to a regexp.
func RunPattern(names []string) string {
	return "^(" + strings.Join(names, "|") + ")$"
}

// goTestFlags is the declared arguments with the coverage flags and the
// package patterns removed, leaving what run 2 copies from run 1.
//
// A package pattern is an argument that is not a flag — the split cmd/go makes
// itself, where every `go test` flag begins with a dash and every package
// argument does not. Patterns are dropped wherever they sit rather than at the
// first one, since `go test ./... -v` is as ordinary a spelling as
// `go test -v ./...`.
//
// A flag may spell its value in the next argument as readily as after an
// equals sign, so goTestValueFlags says which ones do: dropping `-coverprofile`
// and leaving its path behind hands `go test` a path where it expects a
// package, and dropping `5m` out of `-timeout 5m` leaves a flag with no value.
// A flag that table does not name is taken to carry its value inline, which is
// the spelling that is unambiguous for every flag there is.
func goTestFlags(args []string) []string { return dropFlags(args, false, coverageFlags) }

// goTestUninstrumented is the declared arguments with the coverage flags
// removed and everything else — the package patterns included — kept, which is
// what a variant that supplies its own packages cannot use goTestFlags for: a
// run narrowed to the component directory tests almost nothing and still
// reports a pass.
func goTestUninstrumented(args []string) []string { return dropFlags(args, true, coverageFlags) }

// goBuildArgs is goTestUninstrumented for `go build`, which rejects every flag
// that only means something to a test binary: a -timeout or -run carried across
// fails the build with a usage error, which reads as every mutant being
// unviable. -race, -tags and the other build flags stay.
func goBuildArgs(args []string) []string { return dropFlags(args, true, goBuildRejected) }

// GoMutationSuite is the plain suite a Go mutant's phases run: the declared
// arguments with the race detector explicitly off, and with -failfast.
//
// Mutation asks whether the tests notice a behaviour change, once per mutant,
// so whatever a run pays for that does not answer that question is paid
// hundreds of times. The race detector is most of it: it multiplies a suite's
// time several-fold to find data races, which no mutation operator sets out
// to introduce, and a mutant killed only by a race report reads as a survivor
// — the cautious direction. -failfast stops a package's run at its first
// failing test, which is all a kill needs, and it is enforced over any
// declared spelling so a later hanging test cannot turn a kill into a
// timeout.
//
// The race detector is switched off with an explicit -race=false rather than
// only by dropping the declared flag, because a component can also enable it
// through GOFLAGS, which a flag on the command line overrides.
//
// Only mutation's: Plain is also `lydite test --no-coverage`, which runs the
// suite as the component declared it. Everything from -args on belongs to the
// test binary and is left as it is, and an invocation that is not `go test`
// is returned unchanged.
func GoMutationSuite(inv Invocation) Invocation {
	if inv.Name != "go" || len(inv.Args) == 0 || inv.Args[0] != "test" {
		return inv
	}
	flags, binary := splitTestBinaryArgs(inv.Args[1:])
	kept := append([]string{"-failfast", "-race=false"}, dropFlags(flags, true, mutationFlags)...)
	out := inv
	out.Args = append(append([]string{"test"}, kept...), binary...)
	return out
}

// GoMutationBuild is the build check a Go mutant compiles under, with the race
// detector off as GoMutationSuite runs it: the check compiles exactly what the
// phases then run, so their build cache is the one it just filled. An
// invocation that is not `go build` is returned unchanged.
func GoMutationBuild(inv Invocation) Invocation {
	if inv.Name != "go" || len(inv.Args) == 0 || inv.Args[0] != "build" {
		return inv
	}
	out := inv
	out.Args = append([]string{"build", "-race=false"}, dropFlags(inv.Args[1:], true, mutationFlags)...)
	return out
}

// GoMutationBaseline is the instrumented suite mutation's baseline runs: the
// same `go test` behind gotestsum's `--`, with the race detector off as a
// mutant's runs have it.
//
// The baseline is what proves the suite passes unmutated, so it has to select
// the tests a mutant then runs: a test file built only without the race
// detector (`//go:build !race`) that already fails would otherwise never run
// in a baseline that passes, and would then kill every mutant in its package.
// It is also what the per-package budgets and the memory bound are measured
// off, which should describe the runs they bound. -failfast is not added: a
// baseline that fails is reported whole. An invocation that is not the
// gotestsum wrapper over `go test` flags is returned unchanged.
func GoMutationBaseline(inv Invocation) Invocation {
	if inv.Name != gotestsumName {
		return inv
	}
	sep := slices.Index(inv.Args, "--")
	if sep < 0 {
		return inv
	}
	flags, binary := splitTestBinaryArgs(inv.Args[sep+1:])
	out := inv
	out.Args = append(append(append(slices.Clone(inv.Args[:sep+1]), "-race=false"),
		dropFlags(flags, true, raceFlag)...), binary...)
	return out
}

// GoListFlags is the build-selection flags a `go list` has to carry to see the
// packages a `go test` invocation built: its tags and its module mode. A
// package whose files all sit behind a tag is otherwise one go list cannot
// place. It reads a gotestsum invocation's `go test` flags behind its `--`;
// the flags in front of it are the wrapper's own. A bare `go test`'s
// subcommand is a word, dropped with the package patterns.
func GoListFlags(inv Invocation) []string {
	args := inv.Args
	if inv.Name == gotestsumName {
		sep := slices.Index(args, "--")
		if sep < 0 {
			return nil
		}
		args = args[sep+1:]
	}
	flags, _ := splitTestBinaryArgs(args)
	return dropFlags(flags, false, notListFlags(flags))
}

// GoBuildTags is the build tags a `go test` invocation selects files with, as
// bare names, and nil where it states no -tags. A -tags naming none is empty and
// not nil. The last -tags is the one go reads.
func GoBuildTags(inv Invocation) []string {
	flags := GoListFlags(inv)
	var tags []string
	for i, flag := range flags {
		name, value, inline := strings.Cut(strings.TrimLeft(flag, "-"), "=")
		if name != "tags" || !strings.HasPrefix(flag, "-") {
			continue
		}
		if !inline && i+1 < len(flags) {
			value = flags[i+1]
		}
		tags = strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' })
	}
	return tags
}

// notListFlags names every flag in args that go list does not share with go
// test, which is all of them but the build-selection ones.
func notListFlags(args []string) map[string]bool {
	drop := map[string]bool{}
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !listFlags[name] {
			drop[name] = true
		}
	}
	return drop
}

// listFlags is the build flags that decide which files and module a package is
// read from, and so where go list finds it.
var listFlags = map[string]bool{"tags": true, "mod": true, "modfile": true}

// raceFlag is the flag every mutation rewrite drops before switching the race
// detector off explicitly, so no declared spelling can turn it back on.
var raceFlag = map[string]bool{"race": true}

// mutationFlags is raceFlag plus -failfast, which GoMutationSuite enforces in
// place of any declared spelling.
var mutationFlags = map[string]bool{"race": true, "failfast": true}

// splitTestBinaryArgs splits a `go test` argv at -args, after which every
// argument is the test binary's own and none is a flag of `go test`.
//
// The scan pairs each flag with a separately passed value as it goes, the way
// dropFlags does, because `-run -args` passes `-args` as -run's pattern: a
// scan that took that value for the separator would leave every flag after it
// on the test binary's side, out of reach of the rewrite.
func splitTestBinaryArgs(args []string) (flags, binary []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-args" || a == "--args" {
			return args[:i], args[i:]
		}
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name, _, inline := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !inline && goTestValueFlags[name] {
			i++
		}
	}
	return args, nil
}

// dropFlags is the scan every spelling shares: one pass, because deciding
// what a package pattern is has to happen in the same pass that pairs a flag
// with the value behind it. `-timeout 5m` spells its value as a bare word, and
// a second pass over the survivors could not tell that word from a package.
// drop names the flags to remove, with their separately passed values.
func dropFlags(args []string, keepPackages bool, drop map[string]bool) []string {
	out := []string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			if keepPackages {
				out = append(out, a)
			}
			continue
		}
		name, _, inline := strings.Cut(strings.TrimLeft(a, "-"), "=")
		value, separate := "", false
		if !inline && goTestValueFlags[name] && i+1 < len(args) {
			value, separate = args[i+1], true
			i++
		}
		if drop[name] {
			continue
		}
		out = append(out, a)
		if separate {
			out = append(out, value)
		}
	}
	return out
}

// coverageFlags is what an uninstrumented run must not carry. The profile is
// the measurement the coverage gate is about to read, and -cover, -coverpkg
// and -covermode without it are instrumentation the run pays for and nothing
// reads. One table for every such run, since a flag that is coverage in the
// rerun is coverage in the plain variant too.
var coverageFlags = map[string]bool{
	"cover":        true,
	"coverprofile": true,
	"coverpkg":     true,
	"covermode":    true,
}

// goBuildRejected is the coverage flags plus the `go test` flags `go build` does
// not define: the ones that select, repeat, time or shuffle a test run, the
// benchmark and fuzz flags, the profiling and trace outputs (-cpuprofile,
// -memprofile, -blockprofile, -mutexprofile and their rates, -trace,
// -outputdir), and the test binary's own controls (-c, -exec, -vet, -fullpath,
// -artifacts, -gocoverdir). Boolean ones (-failfast, -short, -benchmem, -c,
// -fullpath, -artifacts) are named too, and stay out of goTestValueFlags so
// they never take the argument behind them.
var goBuildRejected = func() map[string]bool {
	m := map[string]bool{}
	for name := range coverageFlags {
		m[name] = true
	}
	for _, name := range []string{
		"timeout", "run", "skip", "count", "failfast", "short", "parallel", "cpu",
		"bench", "benchtime", "benchmem", "fuzz", "fuzztime", "fuzzminimizetime",
		"fuzzcachedir", "shuffle", "list",
		"cpuprofile", "memprofile", "memprofilerate", "blockprofile", "blockprofilerate",
		"mutexprofile", "mutexprofilefraction", "outputdir", "trace",
		"c", "exec", "vet", "fullpath", "artifacts", "gocoverdir",
	} {
		m[name] = true
	}
	return m
}()

// goTestValueFlags is the `go test` and build flags whose value may be the
// argument after them. It is what keeps a flag and its value together when the
// rerun copies run 1's argv, and a boolean flag left out of it is right: only
// a flag that takes a value can swallow the argument behind it. -buildvcs is
// one of those booleans: bare, it means true, and its other values are only
// ever spelled inline (`-buildvcs=auto`).
var goTestValueFlags = map[string]bool{
	"asmflags": true, "bench": true, "benchtime": true, "blockprofile": true,
	"blockprofilerate": true, "buildmode": true, "count": true,
	"covermode": true, "coverpkg": true, "coverprofile": true, "cpu": true,
	"cpuprofile": true, "exec": true, "fuzz": true, "fuzzcachedir": true, "fuzzminimizetime": true,
	"fuzztime": true, "gcflags": true, "gocoverdir": true, "ldflags": true,
	"list": true, "memprofile": true, "memprofilerate": true, "mod": true, "modfile": true,
	"mutexprofile": true, "mutexprofilefraction": true, "outputdir": true,
	"overlay": true, "p": true, "parallel": true, "run": true, "shuffle": true,
	"skip": true, "tags": true, "timeout": true, "toolexec": true, "trace": true,
	"vet": true,
}

// nextestJUnit is where cargo-nextest writes JUnit under the default profile.
//
// The path is nextest's own composition — the profile's directory plus the
// name the config gives — and lydite gives that name in the tool config it
// stages, so this is the file it asked for rather than one it hopes is there.
// A repository whose own configuration sets a different junit path wins, since
// a tool config sits below it in priority, and that component then contributes
// no test counts.
const nextestJUnit = "target/nextest/default/junit.xml"

// nextestRerunJUnit is where cargo-nextest writes JUnit under the rerun
// profile, which is the flaky gate's second run.
//
// Nextest composes a report's path from the profile's own directory and the
// name the config gives, so a run under `--profile rerun` lands beside run 1's
// report rather than over it. The name differs too, so the two stay
// distinguishable in a repository that points both profiles at one directory.
const nextestRerunJUnit = "target/nextest/rerun/junit-rerun.xml"

func buildCargoNextest(variant Variant, args []string) (Invocation, bool) {
	switch variant {
	case Plain:
		return Invocation{
			Name:     "cargo",
			Args:     append([]string{"nextest", "run"}, args...),
			PathDirs: cargoBinDirs(),
		}, true
	case Instrumented:
		return llvmCovNextest(args), true
	case BuildOnly:
		// --all-targets, because a test-only compilation error is exactly
		// what distinguishes an unviable mutant from a killed one, and
		// `cargo build` alone never compiles the test targets.
		return Invocation{Name: "cargo", Args: []string{"build", "--all-targets"}}, true
	default:
		return Invocation{}, false
	}
}

// buildCargoLLVMCovNextest is for a component whose plain run is already
// instrumented. Its three variants are the same shape as cargo-nextest's,
// with the plain one replaced: a repository that has decided to pay for
// instrumentation once should not be asked which of two runners means that.
func buildCargoLLVMCovNextest(variant Variant, args []string) (Invocation, bool) {
	if variant == Plain {
		return llvmCovNextest(args), true
	}
	return buildCargoNextest(variant, args)
}

// llvmCovNextest replaces the runner rather than adding a flag to it, which
// is why instrumentation cannot be expressed as a placeholder spliced into
// an arbitrary command.
//
// One export, and it is the lcov. An lcov's summed line records give the same
// covered and total counts the JSON export's totals carry, so the aggregate is
// derivable from the lcov; the per-line hits the patch gate reads are not
// derivable from the JSON, which has no line data at all. Only one of the two
// is load-bearing, and asking for both is what produced an invocation carrying
// --output-path twice — which cargo-llvm-cov refuses to parse, before anything
// executes.
func llvmCovNextest(args []string) Invocation {
	lcov := path.Join(coverageDir, "lcov.info")
	inv := Invocation{
		Name:           "cargo",
		Args:           []string{"llvm-cov", "nextest", "--lcov", "--output-path", lcov},
		CoverageReport: lcov,
		PathDirs:       cargoBinDirs(),
	}
	askNextestJUnit(&inv, nextestJUnit)
	inv.Args = append(inv.Args, args...)
	return inv
}

// askNextestJUnit points the invocation at the staged tool config and names the
// report the named profile then writes, or reports false when there is nowhere
// to stage a config.
//
// The report is asked for rather than assumed: nextest writes one only where a
// profile says to, so an invocation that merely named the path would have
// lydite report a component unmeasured for a file nobody was ever told to
// write. A machine with no usable cache directory has nowhere to stage the
// config, and then there is no report and no claim of one either.
func askNextestJUnit(inv *Invocation, report string) bool {
	cfg, ok := nextestToolConfig()
	if !ok {
		return false
	}
	inv.Args = append(inv.Args, "--tool-config-file", "lydite:"+cfg)
	inv.JUnitReport = report
	return true
}

// CargoNextestJUnitPlain is the plain cargo-nextest suite with the JUnit report
// turned on, so it writes one without running through cargo-llvm-cov.
//
// It is GoJUnitPlain's counterpart and exists for the same reason: the flaky
// gate reads a test's first outcome out of the report run 1 already wrote, and
// under --no-coverage the plain variant asks for no report at all (ADR 0041).
// A function of its own and not a fourth Variant, because mutation runs Plain
// once per mutant and a report written and discarded thousands of times is work
// in the way of the thing being timed.
func CargoNextestJUnitPlain(args []string) (Invocation, bool) {
	inv := Invocation{
		Name:     "cargo",
		Args:     []string{"nextest", "run"},
		PathDirs: cargoBinDirs(),
	}
	askNextestJUnit(&inv, nextestJUnit)
	inv.Args = append(inv.Args, args...)
	return inv, true
}

// RustRerun is the flaky gate's second run for a Rust component: the named
// tests alone, under a profile whose report lands beside run 1's.
//
// One invocation per component and not per test binary. A rerun per binary
// would pay the crate's link step's worth of startup for each, for a gate whose
// whole budget is meant to be the new tests' own duration — so the filter is
// one OR-ed expression of exact predicates, and the caller hands this function
// one flat set of names.
//
// `test(=name)` matches a name and not a binary, so a name declared in two
// binaries reruns in both. That is the right answer for a gate — a name that is
// new in two binaries is two new tests — and it is legible only because the
// outcomes are read back by classname and name together.
//
// --no-fail-fast, because nextest stops at the first failure otherwise and a
// component with two failing new tests would have the second reported as though
// it never ran.
//
// The declared arguments are copied so the two runs differ in as little as
// possible, and the gate's own flags are appended after them so a declared
// duplicate cannot win. Nothing is stripped from them: Rust's instrumentation
// is a different runner rather than a flag, so a rerun built on plain
// `cargo nextest run` carries none of it.
//
// It answers false for an empty name set, for GoRerun's reason, and for an
// invocation that has nowhere to stage its tool config: without the config
// there is no rerun profile to select and no report to read, so the component's
// rerun is unmeasured rather than run blind.
func RustRerun(args []string, names []string) (Invocation, bool) {
	if len(names) == 0 {
		return Invocation{}, false
	}
	inv := Invocation{
		Name:     "cargo",
		Args:     []string{"nextest", "run"},
		PathDirs: cargoBinDirs(),
	}
	if !askNextestJUnit(&inv, nextestRerunJUnit) {
		return Invocation{}, false
	}
	inv.Args = append(inv.Args, args...)
	inv.Args = append(inv.Args, "--profile", "rerun", "--no-fail-fast", "-E", NextestFilter(names))
	return inv, true
}

// NextestFilter is the OR-ed expression of exact predicates cargo-nextest's -E
// takes for an exact set of test names.
//
// `=` is nextest's exact matcher, so a rerun of `doubles` cannot also select
// `doubles_deeper` — the set the gate reruns has to be the set it decided was
// new. The names are spliced in unescaped, which is safe because a Rust test's
// name is a path of identifiers joined with `::`, and nothing in one closes the
// predicate.
func NextestFilter(names []string) string {
	terms := make([]string, 0, len(names))
	for _, n := range names {
		terms = append(terms, "test(="+n+")")
	}
	return strings.Join(terms, " or ")
}

// installCargoTools installs the pinned cargo subcommands this invocation
// runs through, unless the cache already has those exact versions.
//
// cargo-llvm-cov is installed only for an invocation that actually runs it,
// because it is a multi-minute source build and a run that asked not to be
// instrumented must not pay for it. The question is asked of the command
// rather than of the variant that named it: `cargo-llvm-cov-nextest`'s plain
// variant runs through cargo-llvm-cov, so a rule keyed on the variant would
// leave that component failing with `no such command: llvm-cov`.
//
// The override is ignored: typescript.install describes a JavaScript
// workspace's own install flow, and there is no equivalent for a tool lydite
// pins — a repository able to substitute its own cargo-nextest would be back
// to a runner whose version varies by machine.
// installCargoTools installs *lydite's* pinned runners, so it gets the
// toolchain environment alone and nothing the scanned repository supplied.
// `cargo install` reads CARGO_HOME, CARGO_REGISTRIES_*, CARGO_NET_* and
// RUSTC_WRAPPER, so a declared environment reaching it would choose where
// lydite's own cargo-nextest and cargo-llvm-cov come from — and they are
// cached under a key naming the tool and its version, so one poisoned build
// outlives the run and, on a runner sharing ~/.cache/lydite, reaches other
// repositories. A repository may say how its own code builds; it may not say
// where lydite's tools come from.
func installCargoTools(ctx context.Context, inv Invocation, _, _, _ string, env executil.Env, out io.Writer) error {
	if err := cargoNextest.Install(ctx, env.Install, out); err != nil {
		return err
	}
	if err := stageNextestToolConfig(inv); err != nil {
		return err
	}
	if !runsLLVMCov(inv) {
		return nil
	}
	return cargoLLVMCov.Install(ctx, env.Install, out)
}

// stageNextestToolConfig writes the config the invocation was built to point
// at, and does nothing for one that points at none.
//
// Written every time rather than only when absent: it is a two-line file, and
// a stale one left by an older lydite would send the report somewhere this
// version does not read — which reads as a component whose suite ran no tests.
func stageNextestToolConfig(inv Invocation) error {
	if inv.JUnitReport == "" {
		return nil
	}
	cfg, ok := nextestToolConfig()
	if !ok {
		return nil
	}
	return stageFile(cfg, nextestToolConfigBody)
}

// stageFile writes a file lydite hands a runner, in the cache it shares between
// components.
//
// Staged and renamed into place, never written over. The path is one file for
// the whole process and components run concurrently, so a plain write truncates
// a file another component's runner may be reading as it starts: a zero-length
// read of nextest's config leaves the JUnit profile off and the report silently
// unwritten, and a partial one fails that component's suite on a parse error
// that has nothing to do with its code. Rename is atomic within a directory, so
// a reader sees the whole of one version or the whole of the other — the same
// stage-then-rename internal/download and the toolchain installs already use.
func stageFile(name, body string) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		return err
	}
	staged, err := os.CreateTemp(filepath.Dir(name), ".lydite-staged-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(staged.Name()) }()
	if _, err := staged.WriteString(body); err != nil {
		_ = staged.Close()
		return err
	}
	if err := staged.Close(); err != nil {
		return err
	}
	return os.Rename(staged.Name(), name)
}

// installGoTestsum installs the pinned wrapper a Go component's instrumented
// suite runs through, and does nothing for the plain and build-only variants
// that do not.
//
// The question is asked of the built command and never of the variant that
// named it, which is the rule runsLLVMCov already follows: what a runner needs
// is a property of what it is about to run, and a second list of which
// variants use the wrapper is a list that is right until a variant changes and
// only one of the two is updated.
//
// It installs *lydite's* tool, so it gets the install environment alone and
// nothing the scanned repository declared — `go install` reads GOPROXY and
// GOSUMDB, and the cache key names the version rather than where it came from,
// so one substituted build outlives the run.
func installGoTestsum(ctx context.Context, inv Invocation, _, _, _ string, env executil.Env, _ io.Writer) error {
	if inv.Name != gotestsumName {
		return nil
	}
	_, err := gotool.Ensure(ctx, env.Install, gotestsumName, gotestsumVersion, gotestsumPkg, "")
	return err
}

// runsLLVMCov reports whether an invocation drives cargo-llvm-cov. It reads
// the built command, so what gets installed and what gets run cannot come
// apart — the alternative is a second list of which variants are instrumented,
// which is right until a runner changes and only one of the two is updated.
func runsLLVMCov(inv Invocation) bool {
	return inv.Name == "cargo" && len(inv.Args) > 0 && inv.Args[0] == "llvm-cov"
}

// cargoBinDirs is where the pinned cargo tools live.
//
// They go on PATH rather than being invoked by absolute path, because `cargo
// nextest` is how cargo finds a subcommand, and it is the invocation a reader
// can re-run from the failure detail — an absolute path into a version-keyed
// cache is neither. The caller prepends them, so an older copy already on the
// machine cannot win.
//
// Both tools' directories are returned whichever variant runs. The entry for
// a tool this variant does not invoke costs a directory nothing looks in, and
// splitting the list per variant would put the same construction in two
// places for that.
func cargoBinDirs() []string {
	var dirs []string
	for _, t := range []cargotool.Tool{cargoNextest, cargoLLVMCov} {
		if dir, err := t.BinDir(); err == nil {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// installNodeDeps runs the install internal/nodedeps resolves from the nearest
// lockfile at or above the component directory, or from the typescript.install
// override.
//
// Doing nothing is not a failure: a root no single lockfile identifies has
// nothing lydite can install without guessing, and guessing writes a lockfile
// the repository does not use.
// installNodeDeps installs the *repository's* dependencies, so it gets the
// environment the repository declared: a workspace whose install needs a
// registry or a token said so in its own declaration, and lydite is running
// that repository's package manager over that repository's lockfile.
//
// This is the opposite of installCargoTools below, and the difference is whose
// software is being fetched.
//
// root is the caller's own answer to "what tree is dir under" — the scan root
// for an ordinary run — and bounds the walk directly. Empty only when the
// caller has no such answer to give, which is declarationRoot's case to cover.
func installNodeDeps(ctx context.Context, _ Invocation, dir, root, override string, env executil.Env, out io.Writer) error {
	if root == "" {
		root = declarationRoot(dir)
	}
	return nodedeps.Install(ctx, dir, root, override, env.Check, out)
}

// declarationRoot is the fallback bound for a caller with no scan root of its
// own to hand down: the nearest ancestor of dir holding a .lydite directory.
//
// A mutation worker runs a component out of a copy of the scan root, and the
// copy is all that closure has — the outer run's own root would bound the
// walk by a directory the worker's dir is not under, either stopping the walk
// short inside the copy or letting it climb into the repository the copy came
// from. The copy carries its own .lydite because it is a copy of everything
// git tracks, so reading the bound off the tree the worker's dir actually
// sits in resolves the copy's own root correctly — and only that closure asks
// for this fallback; every other caller has the real scan root to hand down
// directly, since a directory between a component and the true scan root can
// hold a .lydite of its own — a vendored subtree that is itself a lydite
// target — and stopping there would be exactly the silent under-install this
// package exists to close.
//
// A dir under no declaration at all is its own bound, which is the install a
// lockfile in the component directory alone resolves: nothing above a
// directory lydite was pointed at is ever installed from.
func declarationRoot(dir string) string {
	dir = filepath.Clean(dir)
	for d := dir; ; d = filepath.Dir(d) {
		if info, err := os.Stat(filepath.Join(d, config.Dir)); err == nil && info.IsDir() {
			return d
		}
		if filepath.Dir(d) == d {
			return dir
		}
	}
}

// buildVitest runs through the package manager's own binary directory rather
// than a global vitest, so the version the repository pinned is the version
// that runs.
func buildVitest(variant Variant, args []string) (Invocation, bool) {
	switch variant {
	case Plain:
		return Invocation{Name: "npx", Args: append([]string{"vitest", "run"}, args...)}, true
	case Instrumented:
		// The reporter and the directory are named rather than left to the
		// repository's own vitest config. lcov is the one format both gates
		// read, and vitest's default reporter set is text and html — a
		// component whose config says nothing would produce a coverage run
		// with no report lydite can parse, and report as unmeasured having
		// paid for the instrumentation.
		//
		// clean=false is not tidiness. Vitest empties its reports directory
		// before a run, and for a component rooted at the scan root that
		// directory is the one holding every component's log — including the
		// logs of components running concurrently beside it, whose failing
		// rows then name a file that no longer exists. The subdirectory alone
		// would fix it for every name but `coverage`; the flag fixes it for
		// all of them.
		instrumented := append([]string{
			"vitest", "run", "--coverage",
			"--coverage.reporter=lcovonly",
			"--coverage.reportsDirectory=" + coverageDir,
			"--coverage.clean=false",
		}, vitestJUnitArgs(junitReport)...)
		return Invocation{
			Name:           "npx",
			Args:           append(instrumented, args...),
			CoverageReport: path.Join(coverageDir, "lcov.info"),
			JUnitReport:    junitReport,
		}, true
	case BuildOnly:
		// tsc, because there is no compile step in a JavaScript test run to
		// separate an unviable mutant from a killed one — a syntactically
		// broken mutant fails at import time and reads as a test failure.
		// --noEmit, since nothing here wants the output.
		return Invocation{Name: "npx", Args: []string{"tsc", "--noEmit"}}, true
	default:
		return Invocation{}, false
	}
}

// vitestJUnitArgs is what turns vitest's JUnit report on, written once because
// the plain-with-JUnit run and the rerun differ only in where the report lands.
//
// The default reporter is named beside junit for the reason the instrumented
// variant names it: --reporter=junit alone replaces the reporter set, and the
// component's log would then hold nothing for a failing row to show.
func vitestJUnitArgs(report string) []string {
	return []string{"--reporter=default", "--reporter=junit", "--outputFile.junit=" + report}
}

// VitestJUnitPlain is the plain vitest suite with the JUnit report turned on
// and no instrumentation.
//
// GoJUnitPlain's counterpart, for the same reason and with the same shape: the
// flaky gate reads run 1's outcomes from the report the suite wrote, and under
// --no-coverage the plain variant writes none (ADR 0041). Not a fourth Variant,
// because mutation runs Plain once per mutant.
func VitestJUnitPlain(args []string) (Invocation, bool) {
	return Invocation{
		Name:        "npx",
		Args:        append(append([]string{"vitest", "run"}, vitestJUnitArgs(junitReport)...), args...),
		JUnitReport: junitReport,
	}, true
}

// VitestRerun is the flaky gate's second run for a TypeScript component: every
// file contributing a new test, named positionally, and one -t pattern covering
// every new test's full name.
//
// One invocation per component and not per file. A rerun per file would pay a
// fresh worker pool and module graph for each, for a gate whose whole budget is
// meant to be the new tests' own duration.
//
// Every metacharacter in a title is escaped, which is where this departs from
// RunPattern's unescaped splice: `-t` is a real regular expression matched
// against the full name, and a title is prose written by whoever wrote the
// test. An alternation built verbatim from `matches ^a (b) [c] + d$` does not
// match the title it was built from, and vitest reports that test skipped —
// which, under the gate's rule that a skip is an outcome, is a deterministic
// test reported as flaky by lydite's own filter.
//
// The report is the rerun's own and never run 1's, for GoRerun's reason: the
// ledger records run 1's counts, and a rerun of four tests overwriting them
// would put "4 tests" in the quality history of a component that ran six
// hundred.
//
// It answers false for an empty name set, for GoRerun's reason.
func VitestRerun(args []string, files []string, names []string) (Invocation, bool) {
	if len(names) == 0 {
		return Invocation{}, false
	}
	argv := append([]string{"vitest", "run"}, vitestJUnitArgs(rerunJUnitReport)...)
	argv = append(argv, vitestFlags(args)...)
	argv = append(argv, files...)
	argv = append(argv, "-t", TitlePattern(names))
	return Invocation{Name: "npx", Args: argv, JUnitReport: rerunJUnitReport}, true
}

// TitlePattern is the anchored alternation vitest's -t takes for an exact set
// of full test names, with every regex metacharacter in each name escaped.
//
// Anchored the way RunPattern is, so a rerun of `holds` cannot also select
// `holds a title`, and escaped because a vitest title is prose rather than an
// identifier.
func TitlePattern(names []string) string {
	quoted := make([]string, 0, len(names))
	for _, n := range names {
		quoted = append(quoted, regexp.QuoteMeta(n))
	}
	return RunPattern(quoted)
}

// vitestFlags is the declared arguments with the flags run 2 supplies itself
// removed.
//
// The coverage flags go for the reason Go's do: the rerun must not overwrite
// the measurement the coverage gate is about to read, nor pay for
// instrumentation nothing reads. The reporter, the report path and any declared
// test-name pattern go because the rerun states its own, and vitest resolves a
// repeated --reporter by accumulating rather than replacing — a declared one
// would add a reporter to a run whose output the gate parses.
//
// A flag may spell its value in the next argument as readily as after an equals
// sign, so vitestValueFlag says which ones do: dropping --outputFile.junit and
// leaving its path behind hands vitest a path where it expects a file filter.
// A positional argument is kept, since it is the component's own file filter
// and it constrained run 1 just as it constrains this one.
func vitestFlags(args []string) []string {
	out := []string{}
	// Walked by reslicing rather than by an index skipped ahead: a value
	// flag's own value is never read here, only stepped past, and a check
	// against the wrong boundary would read args past its end rather than
	// silently doing nothing — a real consequence a test can observe, where
	// an index that merely overshoots a length nothing indexes with cannot be
	// told from one that stopped exactly on it.
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		name, _, inline := strings.Cut(a, "=")
		if !vitestRerunSupplies(name) {
			out = append(out, a)
			continue
		}
		if !inline && vitestValueFlag(name) && len(args) > 0 {
			args = args[1:]
		}
	}
	return out
}

// vitestRerunSupplies reports whether the rerun states this flag itself, so a
// declared one is dropped rather than carried into run 2.
func vitestRerunSupplies(name string) bool {
	return name == "--coverage" || vitestValueFlag(name)
}

// vitestValueFlag reports whether a flag the rerun supplies may carry its value
// in the argument after it, which is what keeps a dropped flag from leaving its
// value behind as a file filter.
func vitestValueFlag(name string) bool {
	switch name {
	case "--reporter", "--outputFile.junit", "-t", "--testNamePattern":
		return true
	}
	return strings.HasPrefix(name, "--coverage.")
}

func buildJest(variant Variant, args []string) (Invocation, bool) {
	switch variant {
	case Plain:
		return Invocation{Name: "npx", Args: append([]string{"jest"}, args...)}, true
	case Instrumented:
		// Named for the reason vitest's are: jest's default reporters do not
		// include lcov, and a coverage run whose report lydite cannot parse
		// costs the instrumentation and measures nothing. Its own
		// subdirectory for the reason vitest's is, so a runner that empties
		// what it is pointed at cannot reach the component logs.
		return Invocation{
			Name: "npx",
			Args: append([]string{
				"jest", "--coverage",
				"--coverageReporters=lcovonly",
				"--coverageDirectory=" + coverageDir,
			}, args...),
			CoverageReport: path.Join(coverageDir, "lcov.info"),
		}, true
	case BuildOnly:
		return Invocation{Name: "npx", Args: []string{"tsc", "--noEmit"}}, true
	default:
		return Invocation{}, false
	}
}

// pytestName runs the suite through the interpreter rather than through a
// `pytest` on PATH.
//
// `python3 -m pytest` is the pytest installed for that interpreter — a bare
// `pytest` belongs to whichever environment created the script first, which on
// a machine with a virtualenv beside a system install is not the environment
// the dependencies went into. It also prepends the invocation's own directory
// to sys.path, so a component's package is importable without having been
// installed, which a bare `pytest` does not do.
//
// python3 rather than python: a virtualenv links both names, and a system
// without a virtualenv frequently has only the versioned one.
const pytestName = "python3"

// pytestArgs is the `python3 -m pytest` prefix every variant shares. pytest
// with no path argument collects from its rootdir down, which is the component
// directory the invocation runs in — so unlike `go test`, there is no default
// target to supply.
func pytestArgs(args ...string) []string {
	return append([]string{"-m", "pytest"}, args...)
}

// buildPytest derives Python's three variants.
//
// The instrumented form names an explicit `--cov` target because a bare --cov
// measures nothing: coverage.py with no source to measure records no files, and
// the component reports unmeasured having paid for the instrumentation. The
// target is `.` — the component's own directory, which is where the invocation
// runs — so what is measured is the tree the component declares, the same scope
// Go's -coverpkg=./... gives a module.
//
// lcov is asked for by name for the reason the JavaScript runners ask: it is
// the format both gates read, and coverage.py's default report is a terminal
// summary neither can parse. --junitxml is pytest's own flag and needs no
// plugin, unlike the coverage report, which comes from pytest-cov.
func buildPytest(variant Variant, args []string) (Invocation, bool) {
	switch variant {
	case Plain:
		return Invocation{Name: pytestName, Args: pytestArgs(args...)}, true
	case Instrumented:
		lcov := path.Join(coverageDir, "lcov.info")
		instrumented := pytestArgs(
			"--cov=.",
			"--cov-report=lcov:"+lcov,
			"--junitxml="+junitReport,
		)
		return Invocation{
			Name:           pytestName,
			Args:           append(instrumented, args...),
			CoverageReport: lcov,
			JUnitReport:    junitReport,
		}, true
	case BuildOnly:
		// Collection, because Python has no compile step a mutant can fail on
		// its own: importing every test module and the code it imports is the
		// most a run can check without executing a test, and it catches a
		// syntax error and an import-time failure — which is what a mutant that
		// cannot run at all usually is.
		//
		// The line between an unviable mutant and a killed one is less precise
		// for Python than for Go or Rust by construction. Names are bound when
		// a call executes, so a mutant that breaks an attribute, a signature or
		// an operand's type collects cleanly and fails only once the test runs,
		// where it counts as killed. Collecting the declared arguments' own
		// selection keeps the question about the modules the suite runs rather
		// than about a wider tree.
		return Invocation{Name: pytestName, Args: pytestArgs(append([]string{"--collect-only", "-q"}, args...)...)}, true
	default:
		return Invocation{}, false
	}
}

// PytestJUnitPlain is the plain pytest suite with the JUnit report turned on
// and no instrumentation.
//
// GoJUnitPlain's counterpart, for the same reason and with the same shape: the
// flaky gate reads run 1's outcomes from the report the suite wrote, and under
// --no-coverage the plain variant writes none. Not a fourth Variant, because
// mutation runs Plain once per mutant and a report written and discarded
// thousands of times is work in the way of the thing being timed.
func PytestJUnitPlain(args []string) (Invocation, bool) {
	return Invocation{
		Name:        pytestName,
		Args:        pytestArgs(append([]string{"--junitxml=" + junitReport}, args...)...),
		JUnitReport: junitReport,
	}, true
}

// PytestRerun is the flaky gate's second run for a Python component: the named
// tests alone, given as exact node ids, with the report landing beside run 1's.
//
// Node ids and not -k. A node id is `path/to/test_mod.py::Class::test_name` —
// the file, so two tests sharing a name in different modules stay distinct, and
// exact, so a rerun of `test_add` cannot also select `test_added`. -k is a
// substring expression over names and does both of those wrong.
//
// One invocation for every named test rather than one per file, because a
// rerun per file pays a fresh interpreter and conftest import for each, for a
// gate whose whole budget is meant to be the new tests' own duration.
//
// The declared arguments are copied so the two runs differ in as little as
// possible, with the coverage and report flags stripped and the declared paths
// dropped: pytest unions its positional arguments, so a declared path left in
// place reruns the whole suite beside the tests the gate asked for. There is no
// -count=1 counterpart to GoRerun's — pytest caches no result, so a second run
// of the same ids executes them again.
//
// It answers false for an empty name set, for GoRerun's reason: a pytest with
// no ids collects the whole suite, so a rerun of nothing would report on every
// test there is.
func PytestRerun(args []string, ids []string) (Invocation, bool) {
	if len(ids) == 0 {
		return Invocation{}, false
	}
	argv := pytestArgs("--junitxml=" + rerunJUnitReport)
	argv = append(argv, pytestFlags(args)...)
	argv = append(argv, ids...)
	return Invocation{Name: pytestName, Args: argv, JUnitReport: rerunJUnitReport}, true
}

// pytestFlags is the declared arguments with the flags run 2 supplies itself
// removed, and the declared paths dropped.
//
// The coverage flags go for the reason Go's do: the rerun must not overwrite
// the measurement the coverage gate is about to read, nor pay for
// instrumentation nothing reads. The report path goes because the rerun states
// its own, and pytest resolves a repeated --junitxml by taking the last, which
// would put run 2's outcomes where the ledger reads run 1's counts.
//
// A path is an argument that is not a flag, and it is dropped wherever it sits
// — the node ids are the selection now. A declared -k or -m is kept: run 1
// reported these tests through that filter, so it cannot deselect them, and
// dropping it would make the two runs differ for a reason that is not the
// test's.
//
// A flag may spell its value in the next argument as readily as after an equals
// sign, so pytestValueFlags says which ones do: dropping --cov-report and
// leaving its argument behind hands pytest a path where it expects a node id,
// and keeping -k without its pattern turns the pattern into one.
func pytestFlags(args []string) []string {
	out := []string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name, _, inline := strings.Cut(a, "=")
		value, separate := "", false
		if !inline && pytestValueFlags[name] && i+1 < len(args) {
			value, separate = args[i+1], true
			i++
		}
		if pytestRerunSupplies(name) {
			continue
		}
		out = append(out, a)
		if separate {
			out = append(out, value)
		}
	}
	return out
}

// pytestRerunSupplies reports whether the rerun states this flag itself, so a
// declared one is dropped rather than carried into run 2. Every --cov* flag
// belongs to pytest-cov, and the rerun is not instrumented at all.
func pytestRerunSupplies(name string) bool {
	return strings.HasPrefix(name, "--cov") || name == "--junitxml" || name == "--junit-xml"
}

// pytestValueFlags is the pytest and pytest-cov flags whose value may be the
// argument after them, which is what keeps a dropped flag from leaving its
// value behind as a node id and a kept flag's value from being read as a
// declared path.
//
// A flag this table does not name is taken to carry its value inline, which is
// the spelling that is unambiguous for every flag there is. A boolean flag left
// out of it is right: only a flag that takes a value can swallow the argument
// behind it.
var pytestValueFlags = map[string]bool{
	"--cov": true, "--cov-report": true, "--cov-config": true,
	"--cov-fail-under": true, "--cov-context": true, "--junitxml": true,
	"--junit-xml": true, "--junit-prefix": true, "-k": true, "-m": true,
	"-p": true, "-n": true, "-c": true, "-o": true, "--override-ini": true,
	"--maxfail": true, "--rootdir": true, "--basetemp": true,
	"--confcutdir": true, "--deselect": true, "--ignore": true,
	"--ignore-glob": true, "--import-mode": true, "--log-level": true,
	"--durations": true, "--timeout": true, "--dist": true, "-W": true,
	"-r": true,
}

// pythonManifests maps each recognised dependency manifest to the install it
// implies, run in the directory holding it.
//
// A lockfile's install is a frozen one, for nodedeps' reason: an install that
// resolves a version the repository did not lock would have lydite change what
// the tree under measurement contains, and then gate the result. A requirements
// file is installed as written, which is as pinned as the repository chose to
// make it — pip has no stricter form to ask for, and lydite is not the one to
// decide that file should have been a lockfile.
var pythonManifests = map[string][]string{
	"uv.lock":          {"uv", "sync", "--frozen"},
	"poetry.lock":      {"poetry", "install", "--no-interaction"},
	"Pipfile.lock":     {"pipenv", "sync"},
	"requirements.txt": {pytestName, "-m", "pip", "install", "-r", "requirements.txt"},
}

// installPythonDeps installs the repository's own Python dependencies, from the
// nearest directory at or above the component that holds exactly one
// recognised manifest.
//
// It gets the environment the repository declared, the way installNodeDeps
// does and unlike installCargoTools: this is the repository's own package
// manager reading the repository's own lockfile, and a workspace whose install
// needs an index URL or a token said so in its own declaration.
//
// Doing nothing is not a failure. A tree with no manifest lydite recognises, or
// with two of them, has nothing that can be installed without guessing — and a
// pytest run against an environment somebody else provisioned is an ordinary
// way to run a Python suite, unlike a JavaScript one, which cannot import
// anything without a node_modules. A component whose dependencies are genuinely
// missing fails its own collection, naming them.
//
// root bounds the walk — the scan root for an ordinary run, or the tree's own
// .lydite when the caller has none to give, which is declarationRoot's case.
func installPythonDeps(ctx context.Context, _ Invocation, dir, root, _ string, env executil.Env, out io.Writer) error {
	if root == "" {
		root = declarationRoot(dir)
	}
	at, argv, ok := pythonInstall(dir, root)
	if !ok {
		return nil
	}
	res := executil.RunOutput(ctx, at, env.Check, out, argv[0], argv[1:]...)
	if !res.Ok() {
		return fmt.Errorf("%s: %w", strings.Join(argv, " "), res.Err)
	}
	return nil
}

// pythonInstall resolves where a component's dependencies are installed from
// and what installs them: the nearest directory from dir up to root holding
// exactly one recognised manifest.
//
// The walk is what turns a component nested in a repository whose requirements
// sit at the root into a directory an install is possible in — the same walk
// nodedeps makes for a workspace member. Two manifests in one directory is
// ambiguous and installs nothing rather than picking a priority order, since
// installing through the wrong manager resolves versions the repository does
// not use — and it ends the walk rather than continuing past it, because that
// directory is where this project's dependencies are declared and a parent's
// manifest belongs to a different project.
//
// The walk never climbs above root, so a component outside the tree lydite was
// pointed at is its own bound and nothing above a scan root is ever installed
// from.
func pythonInstall(dir, root string) (string, []string, bool) {
	dir, root = filepath.Clean(dir), filepath.Clean(root)
	for d := dir; ; d = filepath.Dir(d) {
		var found [][]string
		for manifest, argv := range pythonManifests {
			if _, err := os.Stat(filepath.Join(d, manifest)); err == nil {
				found = append(found, argv)
			}
		}
		if len(found) == 1 {
			return d, found[0], true
		}
		// Exactly one manifest returned above, so a set that is not empty here
		// is two or more — the ambiguous directory, which ends the walk. An
		// empty one continues, up to the bound.
		if len(found) != 0 || d == root || filepath.Dir(d) == d {
			return "", nil, false
		}
	}
}

// Producer names what wrote a component's coverage report, for the baseline to
// record beside the counts.
//
// It exists because a coverage figure is only comparable to one taken by the
// same instrument. A runner or coverage-provider bump changes what a line is:
// vitest 3.2.7 to 4.1.11 took one workspace from 345 lines to 152 over an
// identical tree, and the gate reported the fall as a regression by whoever
// bumped it. Recorded, the difference reports the component new instead.
//
// It lives here because this is where the instrumented variants are built and
// where the pins those variants run through are read, so the name and the
// version can never come from a different place than the invocation does. dir
// is the component's directory, root is the scan root — the same one Install
// resolves a workspace root against, so a hoisted package is found where the
// install actually wrote it, unless override names typescript.install, which
// Install runs in dir itself regardless of any lockfile above it — lang is the
// resolved language toolchain — the Go toolchain that wrote a profile, or the
// Rust toolchain whose LLVM wrote an lcov — and args are the component's
// declared arguments, the same ones Build hands the invocation, because a
// component may declare a narrower package set for its coverage to be measured
// over and two figures taken over different denominators do not compare.
//
// args are opaque here: a runner reads them the way the invocation it builds
// does. internal/component imports this package, so a typed scope travelling
// the other way is not available.
//
// An empty answer means lydite could not identify the instrument, which is
// possible for a language whose measuring tool lydite deliberately does not
// pin: JavaScript, because installing one into the tree it is about to gate
// would have lydite change what the repository resolves to, and Python, whose
// pytest and coverage.py are whatever the repository's own install put in the
// interpreter. Both are read back out of what actually ran, and both answer
// empty for exactly one reason — either half of the pair is unidentifiable.
// Gradle's is empty only when its wrapper cannot be read, and names any other
// part it cannot read as unidentified.
func (r Runner) Producer(dir, root, override, lang string, args ...string) string {
	switch r.Name {
	case GoTest:
		// The profile is the toolchain's own output; nothing else is
		// involved, so there is no second version to name — but the package
		// set it was taken over is part of the instrument, and a component
		// is free to narrow it.
		if scope := goScope(args); scope != "" {
			return both(join("go", lang), scope)
		}
		return join("go", lang)
	case CargoNextest, CargoLLVMCovNextest:
		// Both instrumented variants run through cargo-llvm-cov, and its
		// line records follow the LLVM in the toolchain that built them —
		// so the pair is the instrument, not either half.
		return both(join("cargo-llvm-cov", cargoLLVMCov.Version), join("rust", lang))
	case Vitest:
		return jsProducer(dir, root, override, "vitest", "@vitest/coverage-v8", "@vitest/coverage-istanbul")
	case Jest:
		// Jest instruments through babel-plugin-istanbul, which it bundles,
		// so the runner's own version is the whole of the answer.
		return jsProducer(dir, root, override, "jest")
	case PythonPytest:
		// pytest runs the suite and coverage.py records the lines, and the
		// two are versioned independently — so the pair is the instrument.
		return pythonProducer(dir)
	case GradleKotlin:
		return gradleProducer(context.Background(), dir, root, nil)
	default:
		return ""
	}
}

// goScope names the package set a Go component's coverage is measured over, or
// nothing at all when that is lydite's own default.
//
// Only what moves the denominator belongs in a producer. Two arguments do:
// buildGoTest places -coverpkg=./... ahead of the declared args and `go test`
// honours the last occurrence of a repeated flag, so a declared -coverpkg is
// the effective one; and the declared package patterns decide which packages
// are built and tested at all. Everything else a component declares — a
// -timeout, a -race — leaves the measured tree alone, and folding it in would
// report a component as newly measured for an edit that changed no figure.
//
// The default scope renders as nothing rather than as its own spelling. It is
// the scope every component that declares none already measured through, so
// naming it would say the instrument changed where it did not. Every other
// scope renders as the arguments themselves, which no two scopes spell alike.
//
// Scanning stops at -args: `go test` passes everything after it to the test
// binary, so a bare word there is an argument to a test and not a package.
func goScope(args []string) string {
	coverpkg := "./..."
	pkgs := []string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-args" || a == "--args" {
			break
		}
		if !strings.HasPrefix(a, "-") {
			pkgs = append(pkgs, a)
			continue
		}
		name, value, ok := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !ok && goTestValueFlags[name] && i+1 < len(args) {
			value, ok = args[i+1], true
			i++
		}
		if name == "coverpkg" && ok {
			coverpkg = value
		}
	}
	// A component declaring flags but no pattern tests the component
	// directory alone, the way `go test` with no package argument does;
	// only one declaring nothing at all falls back to goTestArgs' ./....
	if len(pkgs) == 0 && len(args) > 0 {
		pkgs = []string{"."}
	}
	if coverpkg == "./..." && (len(pkgs) == 0 || (len(pkgs) == 1 && pkgs[0] == "./...")) {
		return ""
	}
	return "scope -coverpkg=" + coverpkg + " " + strings.Join(pkgs, " ")
}

// jsProducer names the installed runner and, where one is separate, the
// coverage provider beside it.
//
// Every named package must be identifiable or the answer is empty: a producer
// naming half of what measured is one that compares equal across a change to
// the half it left out, which is worse than admitting it does not know. A
// provider is looked for in order and the first one installed wins, since a
// workspace carries the one its config selects.
//
// Read from the same directory Install actually wrote to: the workspace root
// WorkspaceRoot resolves — for a detected install nested in a workspace whose
// install hoists its packages above the component, or for an override that
// coalesces onto that same root — or dir itself only when no root resolves.
func jsProducer(dir, scanRoot, override, run string, providers ...string) string {
	root := dir
	if r, ok := nodedeps.WorkspaceRoot(dir, scanRoot); ok {
		root = r
	}
	version, ok := nodedeps.PackageVersion(root, run)
	if !ok {
		return ""
	}
	out := join(run, version)
	if len(providers) == 0 {
		return out
	}
	for _, p := range providers {
		if v, ok := nodedeps.PackageVersion(root, p); ok {
			return both(out, join(p, v))
		}
	}
	return ""
}

// pythonProducer names the pytest that ran the suite and the coverage.py that
// recorded its lines, or nothing when either cannot be identified.
//
// It asks the interpreter rather than the tree, because there is nothing in the
// tree to read: a Python install writes into the environment `python3` resolves
// to — a virtualenv, a uv-managed one, the system site-packages — and which of
// those it was is a property of the process, not of a directory lydite can
// walk. The question is put to `python3` in dir, the same name and the same
// working directory the invocation itself runs through, so a tree that selects
// its environment by sitting in a directory — a pyenv `.python-version`, a
// `.venv` a wrapper resolves relative to the cwd — is asked in the one it
// selects.
//
// The interpreter runs in isolated mode (`-I`), because that directory belongs
// to the tree under scan and must not decide what the lookup imports or which
// metadata it reads. `python -c` otherwise puts the cwd first on sys.path, and
// importlib.metadata both imports stdlib modules lazily and scans sys.path for
// `*.dist-info`: a scanned tree carrying its own `email/`, `csv.py` or
// `importlib_metadata.py` would execute tree-controlled code in a process
// holding lydite's own environment — the `review` job's credentials among it —
// and a hand-written `pytest-9.9.dist-info` in the tree would name a version
// nothing installed. `-I` drops the cwd from sys.path, ignores every `PYTHON*`
// variable and skips user site-packages, while a venv selected by PATH still
// resolves through its own pyvenv.cfg, which is what makes it the right shape
// here: RunQuietIsolatedEnv would also have to reproduce whatever a pyenv shim
// or wrapper needs to find an interpreter at all, and a lookup that cannot
// reach the interpreter the suite ran under answers about a different one.
//
// Producer is given no declared environment, so a component reaching its
// interpreter only through its own `env:` declaration answers from lydite's
// interpreter instead. That leaves the packages unidentifiable and the producer
// empty rather than wrong, which is the safe half of the trade.
//
// importlib.metadata reads the installed distribution's own metadata, so the
// answer is the version of the package that would be imported. Parsing
// `--version` output instead would read prose a release is free to reword, and
// `coverage --version` names a console script belonging to whichever
// environment created it first rather than to this interpreter.
func pythonProducer(dir string) string {
	// An interpreter that never answers must not hold a measurement open.
	ctx, cancel := context.WithTimeout(context.Background(), pythonProducerTimeout)
	defer cancel()

	argv := append([]string{"-I", "-c", pythonVersionScript}, pythonProducerPackages...)
	res := executil.RunQuiet(ctx, dir, pytestName, argv...)
	if !res.Ok() {
		return ""
	}
	versions := strings.Split(strings.TrimSuffix(res.Output, "\n"), "\n")
	if len(versions) != len(pythonProducerPackages) {
		return ""
	}
	named := make([]string, len(versions))
	for i, v := range versions {
		named[i] = join(pythonProducerPackages[i], strings.TrimSpace(v))
	}
	return both(named[0], named[1])
}

// pythonProducerPackages is the distributions pythonProducer names, in the
// order pythonVersionScript prints them.
var pythonProducerPackages = []string{"pytest", "coverage"}

// pythonProducerTimeout bounds the version lookup. It is generous because a
// cold interpreter start on a loaded runner is slow, and the cost of being
// wrong is a producer lost, not a suite.
const pythonProducerTimeout = 30 * time.Second

// pythonVersionScript prints one line per package named on its command line,
// in that order, and an empty line for one that is not installed — so a
// missing package is told apart from an interpreter that could not run at all,
// and each half reaches join as its own unknown.
const pythonVersionScript = `
import importlib.metadata as metadata, sys
for name in sys.argv[1:]:
    try:
        print(metadata.version(name))
    except Exception:
        print("")
`

// both names two halves of one instrument, or nothing when either is unknown.
// A producer naming half of what measured compares equal to itself across a
// change to the half it omitted, which is the comparison this exists to
// prevent — so an incomplete answer is no answer.
func both(a, b string) string {
	if a == "" || b == "" {
		return ""
	}
	return a + ", " + b
}

// join names a tool and its version, or nothing at all when the version is
// unknown — a bare tool name would compare equal to itself across every
// version of it, which is the comparison a producer exists to prevent.
func join(name, version string) string {
	if version == "" {
		return ""
	}
	return name + " " + version
}
