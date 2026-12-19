package mutationstages

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/mutation"
	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/toolchain"
)

// suiteReport is a JUnit report in the shape gotestsum writes it — one
// <testsuite> per package, named by its import path and timed in seconds —
// as internal/junit's captured testdata/gotestsum-suite.xml pins it.
func suiteReport(times map[string]string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n<testsuites>\n")
	for name, seconds := range times {
		fmt.Fprintf(&b, "\t<testsuite tests=\"1\" failures=\"0\" time=%q name=%q></testsuite>\n", seconds, name)
	}
	b.WriteString("</testsuites>\n")
	return b.String()
}

func TestEachPackagesTimeIsKeyedAsTheGoBackendNamesItsUnit(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/probe\n\ngo 1.24\n")
	writeFile(t, dir, "probe.go", "package probe\n")
	writeFile(t, dir, "a/a.go", "package a\n")
	writeFile(t, dir, "a/deep/deep.go", "package deep\n")
	writeFile(t, dir, "junit.xml", suiteReport(map[string]string{
		"example.com/probe":        "1.500000",
		"example.com/probe/a":      "0.250000",
		"example.com/probe/a/deep": "2.000000",
		"example.com/elsewhere":    "9.000000",
	}))

	times, err := packageTimes(t.Context(), dir, nil, "junit.xml")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]time.Duration{
		".":        1500 * time.Millisecond,
		"./a":      250 * time.Millisecond,
		"./a/deep": 2 * time.Second,
	}
	if !maps.Equal(times, want) {
		t.Errorf("times = %v, want %v — a package outside the component is nobody's unit", times, want)
	}
}

func TestAComponentBelowItsModuleRootKeysPackagesFromItsOwnDirectory(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "go.mod", "module example.com/probe\n\ngo 1.24\n")
	writeFile(t, root, "sub/x/x.go", "package x\n")
	writeFile(t, root, "sub/junit.xml", suiteReport(map[string]string{"example.com/probe/sub/x": "0.5"}))

	times, err := packageTimes(t.Context(), filepath.Join(root, "sub"), nil, "junit.xml")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]time.Duration{"./x": 500 * time.Millisecond}; !maps.Equal(times, want) {
		t.Errorf("times = %v, want %v", times, want)
	}
}

func TestAReportThatTimesNothingNeedsNoPackageList(t *testing.T) {
	// No go.mod: a `go list` here would fail, so an answer at all says it
	// was never asked.
	dir := t.TempDir()
	writeFile(t, dir, "junit.xml", suiteReport(map[string]string{"example.com/probe/a": "0.000000"}))
	times, err := packageTimes(t.Context(), dir, nil, "junit.xml")
	if err != nil {
		t.Fatal(err)
	}
	if len(times) != 0 {
		t.Errorf("times = %v, want none: a package read from the test cache is not a measurement", times)
	}
}

func TestAMissingReportIsAnError(t *testing.T) {
	if _, err := packageTimes(t.Context(), t.TempDir(), nil, "junit.xml"); err == nil {
		t.Fatal("a report that was never written was read")
	}
}

// goFixture is a Go component under a real toolchain: one package whose
// baseline writes a coverage profile and the JUnit report the per-package
// budgets are read from, with lines the mutation generator has something to
// mutate on.
func goFixture(t *testing.T, writeReport bool) (RunMutantsIn, *lockedBuffer) {
	t.Helper()
	f := newWebFixture(t)
	writeFile(t, f.root, "cli/go.mod", "module example.com/fix\n\ngo 1.24\n")
	writeFile(t, f.root, "cli/a/a.go", "package a\n\nfunc Less(x, y int) bool {\n\treturn x < y\n}\n")
	writeFile(t, f.root, "cli/a/a_test.go",
		"package a\n\nimport \"testing\"\n\nfunc TestLess(t *testing.T) {\n\tif !Less(1, 2) || Less(2, 1) {\n\t\tt.Fatal(\"wrong\")\n\t}\n}\n")
	f.c = component.Component{Name: "cli", Dir: "cli", Runner: "go-test"}
	f.changed = map[string][]int{"cli/a/a.go": {4}}
	f.files = []string{"cli/a/a.go", "cli/a/a_test.go", "cli/go.mod"}

	baseline := "go test -coverprofile=cover.out ./... >/dev/null"
	if writeReport {
		baseline += " && printf '%s' '" + suiteReport(map[string]string{"example.com/fix/a": "0.400000"}) + "' > junit.xml"
	}
	shape := f.shape(t, baseline, "go build ./...", "go test ./...")
	shape.invocation = func(_ component.Component, v runner.Variant) (runner.Invocation, error) {
		switch v {
		case runner.Instrumented:
			return runner.Invocation{Name: "sh", Args: []string{"-c", baseline},
				CoverageReport: "cover.out", JUnitReport: "junit.xml"}, nil
		case runner.BuildOnly:
			return runner.Invocation{Name: "go", Args: []string{"build", "./..."}}, nil
		default:
			return runner.Invocation{Name: "go", Args: []string{"test", "./..."}}, nil
		}
	}
	shape.lang = func(component.Component) runner.Lang { return runner.Go }
	shape.env = func(*toolchain.Env, component.Component, runner.Invocation) []string { return nil }
	in := f.in(shape, f.lifecycle(t))
	in.StateDir, in.TreeDigest, in.LyditeVersion = t.TempDir(), "tree-a", "v1.2.3"
	return in, f.log
}

// recordedBaseline reads back the baseline a run saved for the component.
func recordedBaseline(t *testing.T, in RunMutantsIn) mutation.Baseline {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(mutation.StateDir(in.StateDir, in.Selected[0].Name), "baseline.json")) // #nosec G304 -- inside the test's own temporary directory
	if err != nil {
		t.Fatal(err)
	}
	var b mutation.Baseline
	if err := json.Unmarshal(data, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAGoBaselineRecordsEachPackagesOwnTime(t *testing.T) {
	in, _ := goFixture(t, true)
	runToSummary(t, in)
	if got, want := recordedBaseline(t, in).Packages, map[string]time.Duration{"./a": 400 * time.Millisecond}; !maps.Equal(got, want) {
		t.Errorf("recorded packages = %v, want %v", got, want)
	}
	// A resumed run judges its mutants under the budgets the recorded
	// verdicts were decided under, which it can only do by reading them
	// back: the report on disk is gone, and the times are still there.
	if err := os.Remove(filepath.Join(in.Dir, "cli", "junit.xml")); err != nil {
		t.Fatal(err)
	}
	runToSummary(t, in)
	if got := recordedBaseline(t, in).Packages; len(got) != 1 {
		t.Errorf("a resumed run left the recorded packages as %v", got)
	}
}

func TestABaselineWithNoReportStillRunsEveryMutantUnderTheWholeBudget(t *testing.T) {
	in, log := goFixture(t, false)
	o := runToSummary(t, in)
	if o.Summary.Total() == 0 {
		t.Fatal("no mutant ran")
	}
	if len(recordedBaseline(t, in).Packages) != 0 {
		t.Error("a baseline that wrote no report recorded per-package times")
	}
	if !strings.Contains(log.String(), "per-package budgets unavailable") {
		t.Errorf("the log does not say the budgets fell back:\n%s", log.String())
	}
}

// A Go component's mutants run its suite without the race detector and stop
// at their first failing test, and the build check compiles the same thing;
// the baseline is the declared suite, untouched.
func TestAGoComponentsMutantsRunWithoutTheRaceDetector(t *testing.T) {
	in, _ := goFixture(t, true)
	shape := in.Shape.(*fakeShape)
	shape.invocation = func(c component.Component, v runner.Variant) (runner.Invocation, error) {
		r, _ := runner.Lookup(runner.GoTest)
		inv, _ := r.Build(v, []string{"-race", "./..."})
		return inv, nil
	}
	tgt, stopped, ok := prepareTarget(in, Planned{Component: in.Selected[0]}, nil)
	if !ok {
		t.Fatalf("not mutable: %s (%v)", stopped.Kind, stopped.Err)
	}
	if got, want := strings.Join(tgt.suite.Args, " "), "test -failfast ./..."; got != want {
		t.Errorf("suite = %q, want %q", got, want)
	}
	if got, want := strings.Join(tgt.build.Args, " "), "build ./..."; got != want {
		t.Errorf("build = %q, want %q", got, want)
	}
	if !slices.Contains(tgt.inv.Args, "-race") {
		t.Errorf("baseline = %v, want the declared -race kept", tgt.inv.Args)
	}
}

// `lydite mutation --dir .` hands a component its directory relative to the
// working directory, while go list reports every package's absolutely: the
// two have to meet as absolute paths, or no package is anybody's unit.
func TestARelativeComponentDirectoryStillKeysItsPackages(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "cli/go.mod", "module example.com/probe\n\ngo 1.24\n")
	writeFile(t, root, "cli/a/a.go", "package a\n")
	writeFile(t, root, "cli/junit.xml", suiteReport(map[string]string{"example.com/probe/a": "0.5"}))
	t.Chdir(root)

	times, err := packageTimes(t.Context(), "cli", nil, "junit.xml")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]time.Duration{"./a": 500 * time.Millisecond}; !maps.Equal(times, want) {
		t.Errorf("times = %v, want %v", times, want)
	}
}

func TestAReportTimingNoneOfTheComponentsPackagesIsAnError(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/probe\n\ngo 1.24\n")
	writeFile(t, dir, "a/a.go", "package a\n")
	writeFile(t, dir, "junit.xml", suiteReport(map[string]string{"example.com/elsewhere/a": "0.5"}))
	if _, err := packageTimes(t.Context(), dir, nil, "junit.xml"); err == nil {
		t.Fatal("a report whose packages matched nothing read as a component with no tests")
	}
}
