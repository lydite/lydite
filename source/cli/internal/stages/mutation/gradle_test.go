package mutationstages

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/mutation"
	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/toolchain"
)

// kotlinSource is one function whose second line yields several mutants.
const kotlinSource = "package probe\n\nfun less(x: Int, y: Int): Boolean {\n    return x < y\n}\n"

const (
	// unmutatedBuilds ends a build that passes wherever A.kt holds no mutant.
	unmutatedBuilds = `grep -qx '    return x < y' src/main/kotlin/A.kt && exit 0; `

	failedTest  = `mkdir -p build/test-results/test && echo '<testsuite><testcase name="t" classname="C"><failure/></testcase></testsuite>' > build/test-results/test/TEST-C.xml; exit 1`
	skippedTest = `mkdir -p build/test-results/test && echo '<testsuite><testcase name="t" classname="C"><skipped/></testcase></testsuite>' > build/test-results/test/TEST-C.xml; `
	executorEnd = `echo "> Process 'Gradle Test Executor 1' finished with non-zero exit value %d"; exit 1`
)

// kotlinFixture is a Kotlin component whose ./gradlew is a script, run through
// the runner's own invocations.
type kotlinFixture struct {
	*webFixture
	// jdk is a file outside the tree holding the JDK the wrapper names.
	jdk string
}

func newKotlinFixture(t *testing.T, build, suite string) kotlinFixture {
	t.Helper()
	f := kotlinFixture{newWebFixture(t), filepath.Join(t.TempDir(), "jdk")}
	f.c = component.Component{Name: "kt", Dir: "kt", Runner: runner.GradleKotlin}
	f.changed = map[string][]int{"kt/src/main/kotlin/A.kt": {4}}
	f.files = []string{"kt/src/main/kotlin/A.kt", "kt/gradlew"}
	writeFile(t, f.root, "kt/src/main/kotlin/A.kt", kotlinSource)
	f.setJDK(t, "21.0.1")
	writeFile(t, f.root, "kt/gradlew", fmt.Sprintf(`#!/bin/sh
case "$*" in
*--version*) echo "Launcher JVM:  $(cat '%s')" ;;
*koverXmlReport*)
  mkdir -p build/reports/kover
  echo '<report><package name="probe"><sourcefile name="A.kt"><line nr="4" mi="0" ci="1"/></sourcefile></package></report>' > build/reports/kover/report.xml ;;
*testClasses*) %s ;;
*) %s ;;
esac
`, f.jdk, build, suite))
	if err := os.Chmod(filepath.Join(f.root, "kt/gradlew"), 0o700); err != nil { // #nosec G302 -- the fixture's wrapper is run
		t.Fatal(err)
	}
	git(t, f.root, "init", "--quiet")
	return f
}

func (f kotlinFixture) setJDK(t *testing.T, version string) {
	t.Helper()
	if err := os.WriteFile(f.jdk, []byte(version), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f kotlinFixture) input(t *testing.T) RunMutantsIn {
	shape := f.shape(t, "", "", "")
	shape.lang = runnerLang
	shape.invocation = func(c component.Component, v runner.Variant) (runner.Invocation, error) {
		r, _ := runner.Lookup(c.Runner)
		inv, ok := r.BuildWith(v, c.Args, c.Gradle)
		if !ok {
			return inv, fmt.Errorf("no %s variant", v)
		}
		return inv, nil
	}
	return f.in(shape, f.lifecycle(t))
}

// Gradle exits 1 whatever went wrong, so a mutant's verdict is read from what
// the command left behind, and a failure that is not the mutant's ends the run
// with an error rather than counting as a kill or an unviable mutant.
func TestAGradleFailureIsTheMutantsOnlyWhereSomethingShowsIt(t *testing.T) {
	for _, c := range []struct {
		name, build, suite string
		kind               OutcomeKind
		err                string
		count              func(mutation.Summary) int
	}{
		{name: "a passing suite", build: "true", suite: "true", kind: KindCompleted,
			count: func(s mutation.Summary) int { return s.Survived }},
		{name: "a failed test", build: "true", suite: failedTest, kind: KindCompleted,
			count: func(s mutation.Summary) int { return s.Killed }},
		{name: "code that ends the test JVM", build: "true", suite: fmt.Sprintf(executorEnd, 1), kind: KindCompleted,
			count: func(s mutation.Summary) int { return s.Killed }},
		{name: "code that ends the test JVM with a negative status", build: "true", suite: fmt.Sprintf(executorEnd, 255), kind: KindCompleted,
			count: func(s mutation.Summary) int { return s.Killed }},
		{name: "a compile failure", build: `echo "e: file:///A.kt:4:5 Unresolved reference"; exit 1`, suite: failedTest, kind: KindCompleted,
			count: func(s mutation.Summary) int { return s.Unviable }},
		{name: "a compile failure with a parenthesised location", build: `echo "e: /path/A.kt: (4, 5): Unresolved reference"; exit 1`, suite: failedTest, kind: KindCompleted,
			count: func(s mutation.Summary) int { return s.Unviable }},
		{name: "a warning refused by -Werror", build: `echo "e: warnings found and -Werror specified"; exit 1`, suite: failedTest, kind: KindCompleted,
			count: func(s mutation.Summary) int { return s.Unviable }},

		{name: "a compiler that could not write", build: "echo 'e: java.io.IOException: No space left on device'; exit 1", suite: "true",
			kind: KindIncomplete, err: "no compiler error"},
		{name: "a compiler crash naming a source file", build: "echo 'e: org.x.FileAnalysisException: While analysing /x/A.kt:4:5'; exit 1", suite: "true",
			kind: KindIncomplete, err: "no compiler error"},
		{name: "a test JVM that cannot start", build: "true", kind: KindIncomplete, err: "initialization of VM",
			suite: "echo 'Error occurred during initialization of VM'; " + fmt.Sprintf(executorEnd, 1)},
		{name: "a test JVM killed by a signal", build: "true", suite: fmt.Sprintf(executorEnd, 137), kind: KindIncomplete, err: "no failed test"},
		{name: "a suite that failed no test", build: "true", suite: skippedTest + `printf '* What went wrong:\nCould not resolve junit\n'; exit 1`,
			kind: KindIncomplete, err: "Could not resolve junit"},
		{name: "a report that cannot be read", build: "true", kind: KindIncomplete, err: "reading the test reports",
			suite: `mkdir -p build/test-results/test && echo '<testsuite><testcase' > build/test-results/test/TEST-C.xml; exit 1`},
		{name: "a daemon that cannot start", build: "echo 'Unable to start the daemon process.'; exit 1", suite: "true",
			kind: KindIncomplete, err: "Unable to start the daemon process"},
		{name: "a compiler out of memory", build: "echo 'e: java.lang.OutOfMemoryError: Java heap space'; exit 1", suite: "true",
			kind: KindIncomplete, err: "OutOfMemoryError"},
		{name: "a build that failed elsewhere", build: "exit 1", suite: "true", kind: KindIncomplete, err: "no compiler error"},
	} {
		t.Run(c.name, func(t *testing.T) {
			o := only(t, newKotlinFixture(t, unmutatedBuilds+c.build, c.suite).input(t))
			if o.Kind != c.kind {
				t.Fatalf("kind = %s (%v), want %s", o.Kind, o.Err, c.kind)
			}
			if c.kind == KindIncomplete {
				if !strings.Contains(o.Err.Error(), c.err) || !strings.Contains(o.Err.Error(), "src/main/kotlin/A.kt:4") ||
					!strings.Contains(o.Err.Error(), "exclude_from_mutation") {
					t.Errorf("err = %v, want %q and the mutant named", o.Err, c.err)
				}
				return
			}
			if n := c.count(o.Summary); n == 0 || n != o.Summary.Total() {
				t.Errorf("summary = %+v, want every mutant counted once, in the one column", o.Summary)
			}
		})
	}
}

// A suite whose reports cannot be looked for has shown nothing about its
// mutant, whatever its output says.
func TestASuiteWhoseReportsCannotBeFoundIsNoVerdict(t *testing.T) {
	err := gradleInconclusive(filepath.Join(t.TempDir(), "gone"), runner.Invocation{JUnitReports: []string{"**/TEST-*.xml"}},
		executil.Result{Output: "Process 'Gradle Test Executor 1' finished with non-zero exit value 1", Err: errors.New("exit status 1")})
	if err == nil || !strings.Contains(err.Error(), "finding the test reports") {
		t.Errorf("err = %v, want the reports named as what could not be found", err)
	}
}

// A run that ended while a worker waited for a slot starts no build, and the
// worker reports the ending rather than a tree that built.
func TestAWorkersFirstBuildIsNotStartedOnceTheRunHasEnded(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dir := t.TempDir()
	err := warmGradle(ctx, dir, nil, runner.Invocation{Name: "touch", Args: []string{"built"}}, nil, io.Discard)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the run's own ending", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "built")); !os.IsNotExist(err) {
		t.Errorf("stat = %v, want no build started", err)
	}
}

// A worker the runner cannot be prepared in reports the runner's own failure,
// and no build of the unmutated source is tried in it.
func TestAKotlinWorkerThatCannotBePreparedNamesTheCause(t *testing.T) {
	built := filepath.Join(t.TempDir(), "built")
	in := newKotlinFixture(t, "touch '"+built+"'", failedTest).input(t)
	in.Lifecycle.(*fakeLifecycle).prepare = func(_ context.Context, _ string, _ runner.Invocation, _, root string, _ config.Config, _ *toolchain.Env) error {
		// Only a worker is prepared with no root of its own.
		if root == "" {
			return errors.New("no wrapper to run")
		}
		return nil
	}
	o := only(t, in)
	if o.Kind != KindExecuteFailed || o.Err == nil || !strings.Contains(o.Err.Error(), "no wrapper to run") || len(o.Results) != 0 {
		t.Errorf("kind = %s (%v) with %d result(s), want the preparation's own failure and none", o.Kind, o.Err, len(o.Results))
	}
	if _, err := os.Stat(built); !os.IsNotExist(err) {
		t.Errorf("stat = %v, want no build in an unprepared worker", err)
	}
}

// Coverage reports that cannot be cleared stop the component before its
// baseline, which could otherwise be judged by an earlier run's lines.
func TestCoverageReportsThatCannotBeClearedStopTheComponent(t *testing.T) {
	f := newKotlinFixture(t, "true", "true")
	in := f.input(t)
	if err := os.RemoveAll(filepath.Join(f.root, "kt")); err != nil {
		t.Fatal(err)
	}
	o := only(t, in)
	if o.Kind != KindClearReportFailed || o.Err == nil || !strings.Contains(o.Err.Error(), "clearing the coverage reports of an earlier run") {
		t.Errorf("kind = %s (%v), want the reports that could not be cleared", o.Kind, o.Err)
	}
}

// A worker's first build compiles everything and its later ones a file, so the
// first is held to no mutant's budget.
func TestAWorkersFirstBuildIsNotAMutants(t *testing.T) {
	in := newKotlinFixture(t, "[ -e built ] || sleep 3; touch built", failedTest).input(t)
	in.Timeout = 2 * time.Second
	if o := only(t, in); o.Kind != KindCompleted || o.Summary.Killed == 0 || o.Summary.Killed != o.Summary.Total() {
		t.Errorf("kind = %s (%v), summary = %+v, want every mutant killed", o.Kind, o.Err, o.Summary)
	}
}

// A worker whose unmutated source does not build leaves the component with the
// cause and no mutant run.
func TestAWorkerThatCannotBuildTheUnmutatedSourceNamesTheCause(t *testing.T) {
	for build, want := range map[string]string{
		`echo "e: file:///A.kt:4:5 Unresolved reference"; exit 1`:        "e: file:///A.kt:4:5 Unresolved reference",
		`printf '* What went wrong:\nCould not resolve junit\n'; exit 1`: "Could not resolve junit",
	} {
		o := only(t, newKotlinFixture(t, build, failedTest).input(t))
		if o.Kind != KindExecuteFailed || o.Err == nil || !strings.Contains(o.Err.Error(), want) || len(o.Results) != 0 {
			t.Errorf("kind = %s (%v) with %d result(s), want %q and none", o.Kind, o.Err, len(o.Results), want)
		}
	}
}

// A deadline that lands in a worker's first build cancels it, and the run is
// cut short rather than failed.
func TestADeadlineInAWorkersFirstBuildIsIncomplete(t *testing.T) {
	in := newKotlinFixture(t, "sleep 60", failedTest).input(t)
	started := time.Now()
	_, o := runUntil(t, t.Context(), in, 3*time.Second)
	if o.Kind != KindIncomplete || o.Err != nil || o.Measured != 0 || o.Wanted == 0 {
		t.Errorf("kind = %s (%v), measured %d of %d, want incomplete with none measured", o.Kind, o.Err, o.Measured, o.Wanted)
	}
	if took := time.Since(started); took > 30*time.Second {
		t.Errorf("the run took %s, want the build cancelled at the deadline", took)
	}
}

// A worker is reused, so the reports one mutant's failed test left are never
// what the next mutant's failure is read from.
func TestAnEarlierMutantsReportsAreNotReadAsTheNextOnes(t *testing.T) {
	once := `if [ -e ran ]; then exit 1; fi; touch ran; ` + failedTest
	o := only(t, newKotlinFixture(t, "true", once).input(t))
	if o.Kind != KindIncomplete || o.Err == nil || !strings.Contains(o.Err.Error(), "no failed test") {
		t.Errorf("kind = %s (%v), want the second mutant's failure to say nothing", o.Kind, o.Err)
	}
}

// A command that says nothing ends the component and takes back no verdict
// decided before it: a survivor is still reported, whether or not the deadline
// has passed by the time the component ends.
func TestASurvivorStandsWhenALaterCommandSaysNothing(t *testing.T) {
	suite := `if [ -e ran ]; then ` + fmt.Sprintf(executorEnd, 137) + `; fi; touch ran`
	check := func(t *testing.T, o ComponentOutcome) {
		t.Helper()
		if o.Summary.Survived != 1 || o.Summary.Total() != 1 || len(o.Results) != 1 || o.Results[0].Outcome != mutation.Survived {
			t.Errorf("summary %+v over %+v, want the one survivor alone", o.Summary, o.Results)
		}
		if o.Measured != 1 || o.Wanted < 2 || len(o.Scoped) == 0 || o.Elapsed <= 0 {
			t.Errorf("measured %d of %d over %v in %s, want how far it got", o.Measured, o.Wanted, o.Scoped, o.Elapsed)
		}
	}
	t.Run("no deadline", func(t *testing.T) {
		o := only(t, newKotlinFixture(t, "true", suite).input(t))
		if o.Kind != KindIncomplete || o.Err == nil || !strings.Contains(o.Err.Error(), "no failed test") {
			t.Fatalf("kind = %s (%v), want incomplete naming the cause", o.Kind, o.Err)
		}
		check(t, o)
		doc := countsOf("tree", nil, []ComponentOutcome{o})
		got := doc.IncompleteComponents[o.Component.Name]
		if got.Survived != 1 || got.Incomplete == nil || got.Incomplete.Measured != o.Measured || got.Incomplete.Wanted != o.Wanted || doc.Components != nil {
			t.Errorf("counts = %+v, want the component incomplete at %d of %d", doc, o.Measured, o.Wanted)
		}
	})
	t.Run("the deadline passes too", func(t *testing.T) {
		in := newKotlinFixture(t, "true", suite).input(t)
		const deadline = 3 * time.Second
		passed := time.Now().Add(deadline + time.Second)
		lifecycle := in.Lifecycle.(*fakeLifecycle)
		plan := lifecycle.plan
		lifecycle.plan = func(ctx context.Context, root string, selected []component.Component, stream bool) []Planned {
			planned := plan(ctx, root, selected, stream)
			planned[0].Log = &stallingLog{until: passed}
			return planned
		}
		_, o := runUntil(t, t.Context(), in, deadline)
		if o.Kind != KindIncomplete || o.Err != nil {
			t.Fatalf("kind = %s (%v), want incomplete", o.Kind, o.Err)
		}
		check(t, o)
	})
}

// stallingLog is a component's log that holds the run until an instant once a
// mutant is said to have no verdict.
type stallingLog struct{ until time.Time }

func (l *stallingLog) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("no verdict")) {
		time.Sleep(time.Until(l.until))
	}
	return len(p), nil
}

// A worker links to the machine's local.properties, which git lists nowhere,
// and closing it leaves the original. One git does list is copied instead.
func TestAWorkerHoldsTheMachinesLocalProperties(t *testing.T) {
	f := newKotlinFixture(t, `[ "$(cat local.properties)" = sdk.dir=/sdk ] || exit 1`, "true")
	writeFile(t, f.root, "kt/local.properties", "sdk.dir=/sdk")
	if o := only(t, f.input(t)); o.Kind != KindCompleted {
		t.Errorf("kind = %s (%v), want a build that found local.properties", o.Kind, o.Err)
	}
	backend, err := backendFor(runner.Kotlin, f.root, "kt", runner.Invocation{}, runner.Invocation{}, []string{"kt/gradlew"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tree, ok := backend.(mutation.Tree)
	if !ok {
		t.Fatalf("backend = %+v, want a tree", backend)
	}
	tree.Parent = t.TempDir()
	w, err := tree.Worker(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	held, err := filepath.Glob(filepath.Join(tree.Parent, "*", "kt", "local.properties"))
	if err != nil || len(held) != 1 {
		t.Fatalf("workers hold %v (%v), want one local.properties", held, err)
	}
	if target, err := os.Readlink(held[0]); err != nil || target != filepath.Join(f.root, "kt", "local.properties") {
		t.Errorf("the worker's local.properties links to %q (%v), want the original", target, err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if got := read(t, f.root, "kt/local.properties"); got != "sdk.dir=/sdk" {
		t.Errorf("the original holds %q after the worker closed", got)
	}
	listed := []string{"kt/local.properties"}
	backend, err = backendFor(runner.Kotlin, f.root, "kt", runner.Invocation{}, runner.Invocation{}, listed, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tree, ok := backend.(mutation.Tree); !ok || len(tree.Files) != 1 || len(tree.Links) != 0 {
		t.Errorf("backend = %+v, want a tree copying the one listed file once", backend)
	}
}

// Recorded verdicts are reused only on the JDK, and under the
// local.properties, they were decided with. A wrapper naming no JDK reuses
// nothing and measures everything.
func TestAKotlinRunResumesOnlyOnTheSameMachine(t *testing.T) {
	f := newKotlinFixture(t, "true", "true")
	state := t.TempDir()
	run := func() (ComponentOutcome, string) {
		var diagnostics bytes.Buffer
		in := f.input(t)
		in.StateDir, in.TreeDigest, in.Diagnostics = state, "tree", &diagnostics
		o := only(t, in)
		if o.Kind != KindCompleted {
			t.Fatalf("kind = %s (%v), want completed", o.Kind, o.Err)
		}
		return o, diagnostics.String()
	}
	if o, _ := run(); o.Reused != 0 {
		t.Fatalf("the first run reused %d", o.Reused)
	}
	if o, _ := run(); o.Reused != len(o.Results) {
		t.Errorf("reused %d of %d on the same JDK", o.Reused, len(o.Results))
	}
	f.setJDK(t, "21.0.2")
	if o, _ := run(); o.Reused != 0 {
		t.Errorf("reused %d verdict(s) of another JDK", o.Reused)
	}
	writeFile(t, f.root, "kt/local.properties", "sdk.dir=/other")
	if o, _ := run(); o.Reused != 0 {
		t.Errorf("reused %d verdict(s) of another SDK", o.Reused)
	}
	writeFile(t, f.root, "kt/gradlew", strings.Replace(read(t, f.root, "kt/gradlew"), "Launcher JVM:", "Gradle", 1))
	if o, said := run(); o.Reused != 0 || !strings.Contains(said, "named no JVM") {
		t.Errorf("reused %d, said %q, want nothing reused and the reason given", o.Reused, said)
	}
}

// What names the machine moves with the JDK and with local.properties, and
// nothing is named where either cannot be read: a partial name would match
// verdicts decided on another machine.
func TestTheMachineIsNamedByItsJDKAndItsLocalProperties(t *testing.T) {
	f := newKotlinFixture(t, "true", "true")
	dir := filepath.Join(f.root, "kt")
	named := func() (string, error) {
		return gradleMachine(t.Context(), dir, nil, runner.Invocation{Name: "./gradlew"})
	}
	seen := map[string]string{}
	expectNew := func(what string) {
		t.Helper()
		machine, err := named()
		if err != nil || !strings.Contains(machine, "Launcher JVM:") {
			t.Fatalf("%s: machine = %q (%v), want one naming the JVM", what, machine, err)
		}
		if was, ok := seen[machine]; ok {
			t.Errorf("%s names the same machine as %s", what, was)
		}
		seen[machine] = what
	}
	expectNew("no local.properties")
	writeFile(t, f.root, "kt/local.properties", "sdk.dir=/a")
	expectNew("one SDK")
	writeFile(t, f.root, "kt/local.properties", "sdk.dir=/b")
	expectNew("another SDK")
	f.setJDK(t, "21.0.2")
	expectNew("another JDK")

	properties := filepath.Join(dir, localProperties)
	if err := os.Remove(properties); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(properties, 0o750); err != nil {
		t.Fatal(err)
	}
	if machine, err := named(); err == nil || machine != "" {
		t.Errorf("machine = %q (%v) with an unreadable local.properties, want none and an error", machine, err)
	}
	writeFile(t, f.root, "kt/gradlew", "#!/bin/sh\nexit 1\n")
	if machine, err := named(); err == nil || machine != "" || !strings.Contains(err.Error(), "named no JVM") {
		t.Errorf("machine = %q (%v) with a failing wrapper, want none and an error", machine, err)
	}
}

// A fresh run discards the recorded state even when the wrapper cannot name the
// machine, so no later run reuses it.
func TestAFreshKotlinRunDiscardsStateWhenTheWrapperFails(t *testing.T) {
	f := newKotlinFixture(t, "true", "true")
	state := t.TempDir()
	in := f.input(t)
	in.StateDir, in.TreeDigest = state, "tree"
	only(t, in)
	dir := mutation.StateDir(state, f.c.Name)
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("no state recorded: %v", err)
	}
	writeFile(t, f.root, "kt/gradlew", strings.Replace(read(t, f.root, "kt/gradlew"), "*--version*) ", "*--version*) exit 1; ", 1))
	in = f.input(t)
	in.StateDir, in.TreeDigest, in.Fresh = state, "tree", true
	only(t, in)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("stat %s = %v, want the state discarded", dir, err)
	}
}

func read(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))) // #nosec G304 -- a fixture's own file
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A report names a file by package and base name, so a nested component's or an
// excluded path's file of the same name leaves the component's own changed file
// mutated only when the declaration says whose the other one is.
func TestAFileElsewhereDoesNotMakeAReportEntryAmbiguous(t *testing.T) {
	for _, c := range []struct {
		name, other string
		declared    component.File
	}{
		{name: "a nested component", other: "kt/sample/src/main/kotlin/A.kt", declared: component.File{
			Components: []component.Component{{Name: "sample", Dir: "kt/sample", Runner: runner.GradleKotlin}}}},
		{name: "an excluded path", other: "kt/testdata/A.kt", declared: component.File{Excludes: []string{"kt/testdata/**"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newKotlinFixture(t, "true", failedTest)
			writeFile(t, f.root, c.other, kotlinSource)
			in := f.input(t)
			in.File = c.declared
			in.File.Components = append(in.File.Components, f.c)
			o := only(t, in)
			if o.Kind != KindCompleted || o.Summary.Killed == 0 {
				t.Errorf("kind = %s (%v) with %+v, want the component's own file mutated", o.Kind, o.Err, o.Summary)
			}
		})
	}
}

// The reports a baseline is measured from are its own: one an earlier run left
// is cleared, and a baseline that writes none has no executed lines.
func TestAKotlinBaselineIsNotMeasuredFromAnEarlierRunsReport(t *testing.T) {
	f := newKotlinFixture(t, "true", "true")
	writeFile(t, f.root, "kt/build/reports/kover/report.xml", "<report/>")
	writeFile(t, f.root, "kt/gradlew", "#!/bin/sh\n")
	o := only(t, f.input(t))
	if o.Kind != KindMeasureFailed || !strings.Contains(o.Err.Error(), "no report matches") {
		t.Errorf("kind = %s (%v), want no report to measure", o.Kind, o.Err)
	}
}

// A file the reports list and the parser cannot read is named on the outcome,
// though coverage holds none of its lines, and the other files' mutants still
// run. A .java file with a changed line that ran is said to be skipped, and
// returned.
func TestAnUnreadableKotlinFileStopsNothingElse(t *testing.T) {
	f := newKotlinFixture(t, "true", failedTest)
	writeFile(t, f.root, "kt/src/main/kotlin/Broken.kt", "package probe\n\nfun f() {\n")
	writeFile(t, f.root, "kt/src/main/java/J.java", "package probe;\nclass J {}\n")
	writeFile(t, f.root, "kt/gradlew", strings.Replace(read(t, f.root, "kt/gradlew"), "</package>",
		`<sourcefile name="Broken.kt"><line nr="3" mi="0" ci="1"/></sourcefile></package>`, 1))
	f.changed["kt/src/main/kotlin/Broken.kt"] = []int{3}
	in := f.input(t)
	o := only(t, in)
	if o.Kind != KindCompleted || o.Summary.Killed == 0 {
		t.Errorf("kind = %s (%v) with %+v, want the readable file's mutants killed", o.Kind, o.Err, o.Summary)
	}
	if len(o.Unread) != 1 || !strings.HasPrefix(o.Unread[0], "kt/src/main/kotlin/Broken.kt: ") {
		t.Errorf("unread = %q, want the one file named", o.Unread)
	}

	var said bytes.Buffer
	mutants, unread, _, ungenerated, _, err := generate(f.root, f.c, runner.Kotlin,
		mutation.Baseline{Executed: map[string]map[int]int{"kt/src/main/java/J.java": {2: 1}}},
		map[string][]int{"kt/src/main/java/J.java": {2}}, nil, &said)
	if err != nil || len(mutants)+len(unread) != 0 || !strings.Contains(said.String(), "J.java") {
		t.Errorf("a .java file gave %d mutant(s), unread %q, %v, and said %q", len(mutants), unread, err, said.String())
	}
	if want := []string{"kt/src/main/java/J.java"}; !slices.Equal(ungenerated, want) {
		t.Errorf("ungenerated = %q, want %q", ungenerated, want)
	}
}

// A changed file in a module no report mentions is named on the outcome, by a
// run that read the reports and by one that resumes from its state: as unread if
// the parser cannot read it, and as ungenerated, and on the diagnostics, if it
// has no grammar. Test files, another component's, excluded ones no report lists
// and those of a reported module that no report lists are not.
func TestAChangedFileInACoverageGapIsNamedOnAFreshAndAResumedRun(t *testing.T) {
	f := newKotlinFixture(t, "true", failedTest)
	writeFile(t, f.root, "kt/build.gradle.kts", "")
	writeFile(t, f.root, "kt/lib/build.gradle.kts", "")
	writeFile(t, f.root, "kt/gradlew", strings.Replace(read(t, f.root, "kt/gradlew"), "</package>",
		`</package><package name="gen"><sourcefile name="Twin.kt"><line nr="1" mi="0" ci="1"/></sourcefile></package>`+
			`<package name="probe"><sourcefile name="Listed.kt"><line nr="1" mi="0" ci="1"/></sourcefile></package>`, 1))
	for file, src := range map[string]string{
		"kt/lib/src/main/kotlin/B.kt":         kotlinSource,
		"kt/lib/src/main/kotlin/Broken.kt":    "package probe\n\nfun f() {\n",
		"kt/sample/src/main/kotlin/Broken.kt": "package probe\n\nfun f() {\n",
		"kt/testdata/Broken.kt":               "package probe\n\nfun f() {\n",
		"kt/testdata/Listed.kt":               "package probe\n\nfun f() {\n",
		"kt/lib/src/main/java/J.java":         "package probe;\nclass J {}\n",
		"kt/lib/src/test/java/JTest.java":     "package probe;\nclass JTest {}\n",
		"kt/src/main/java/K.java":             "package probe;\ninterface K {}\n",
		"kt/sample/src/main/java/S.java":      "package probe;\nclass S {}\n",
		"kt/lib/gen/G.java":                   "package probe;\nclass G {}\n",
		"kt/src/main/kotlin/Twin.kt":          kotlinSource,
		"kt/src/main/kotlin/Plain.kt":         kotlinSource,
		"kt/src/test/kotlin/Twin.kt":          kotlinSource,
		"kt/sample/src/main/kotlin/Twin.kt":   kotlinSource,
	} {
		writeFile(t, f.root, file, src)
		f.changed[file] = []int{3}
	}
	state := t.TempDir()
	for _, resumed := range []bool{false, true} {
		in := f.input(t)
		in.StateDir, in.TreeDigest = state, "tree"
		in.File.Components = []component.Component{f.c, {Name: "sample", Dir: "kt/sample", Runner: runner.GradleKotlin}}
		in.File.Excludes = []string{"kt/testdata/**", "kt/lib/gen/**"}
		var said bytes.Buffer
		in.Diagnostics = &said
		o := only(t, in)
		if o.Kind != KindCompleted || (o.Reused > 0) != resumed {
			t.Fatalf("resumed %v: kind = %s (%v), reused %d", resumed, o.Kind, o.Err, o.Reused)
		}
		if want := []string{"kt/lib/src/main/kotlin/B.kt", "kt/src/main/kotlin/Twin.kt"}; !slices.Equal(o.Unreported, want) {
			t.Errorf("resumed %v: unreported = %q, want %q", resumed, o.Unreported, want)
		}
		if want := []string{"kt/lib/src/main/java/J.java"}; !slices.Equal(o.Ungenerated, want) {
			t.Errorf("resumed %v: ungenerated = %q, want %q", resumed, o.Ungenerated, want)
		}
		var unread []string
		for _, entry := range o.Unread {
			file, _, _ := strings.Cut(entry, ": ")
			unread = append(unread, file)
		}
		if want := []string{"kt/lib/src/main/kotlin/Broken.kt", "kt/testdata/Listed.kt"}; !slices.Equal(unread, want) {
			t.Errorf("resumed %v: unread = %q, want %q", resumed, o.Unread, want)
		}
		for file, want := range map[string]int{"lib/src/main/java/J.java": 1, "src/main/java/K.java": 0, "JTest.java": 0, "S.java": 0, "G.java": 0} {
			if got := strings.Count(said.String(), file+": lydite generates no"); got != want {
				t.Errorf("resumed %v: %s named %d time(s), want %d, in %q", resumed, file, got, want, said.String())
			}
		}
	}
}

// A symlink to a directory is not a source file, whatever its name. It is named
// where a coverage gap holds it, passed over where the reports account for its
// module, and stops no other file's mutants either way.
func TestASymlinkNamedLikeASourceFileStopsNothingElse(t *testing.T) {
	for link, want := range map[string][]string{
		"kt/docs.kt":     nil,
		"kt/lib/docs.kt": {"kt/lib/docs.kt: not a regular file"},
	} {
		f := newKotlinFixture(t, "true", failedTest)
		writeFile(t, f.root, "kt/build.gradle.kts", "")
		writeFile(t, f.root, "kt/lib/build.gradle.kts", "")
		if err := os.Symlink(t.TempDir(), filepath.Join(f.root, filepath.FromSlash(link))); err != nil {
			t.Fatal(err)
		}
		f.changed[link] = []int{1}
		o := only(t, f.input(t))
		if o.Kind != KindCompleted || o.Summary.Killed == 0 {
			t.Errorf("%s: kind = %s (%v) with %+v, want the other file's mutants killed", link, o.Kind, o.Err, o.Summary)
		}
		if !slices.Equal(o.Unread, want) {
			t.Errorf("%s: unread = %q, want %q", link, o.Unread, want)
		}
	}
}

// The error that ends a component names a file the change's author named, so it
// is escaped before a row shows it.
func TestAGenerateErrorHoldsNoControlCharacter(t *testing.T) {
	f := newKotlinFixture(t, "true", failedTest)
	writeFile(t, f.root, "kt/gradlew", strings.Replace(read(t, f.root, "kt/gradlew"), "</package>",
		`<sourcefile name="B&#10;.kt"><line nr="4" mi="0" ci="1"/></sourcefile></package>`, 1))
	file := "kt/src/main/kotlin/B\n.kt"
	writeFile(t, f.root, file, kotlinSource+"// [lydite:exclude_from_mutation]\n")
	f.changed[file] = []int{4}
	o := only(t, f.input(t))
	if o.Kind != KindGenerateFailed || !strings.Contains(o.Err.Error(), `B\n.kt`) || strings.ContainsFunc(o.Err.Error(), unicode.IsControl) {
		t.Errorf("kind = %s, err = %q, want the file named with its line break escaped", o.Kind, o.Err)
	}
}
