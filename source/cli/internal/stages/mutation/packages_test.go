package mutationstages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/mod/module"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/executil"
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

	times, err := packageTimes(t.Context(), dir, nil, nil, "junit.xml")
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

	times, err := packageTimes(t.Context(), filepath.Join(root, "sub"), nil, nil, "junit.xml")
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
	times, err := packageTimes(t.Context(), dir, nil, nil, "junit.xml")
	if err != nil {
		t.Fatal(err)
	}
	if len(times) != 0 {
		t.Errorf("times = %v, want none: a package read from the test cache is not a measurement", times)
	}
}

func TestAMissingReportIsAnError(t *testing.T) {
	if _, err := packageTimes(t.Context(), t.TempDir(), nil, nil, "junit.xml"); err == nil {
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
// at their first failing test, and the build check and the baseline run under
// the same race mode.
func TestAGoComponentsMutantsRunWithoutTheRaceDetector(t *testing.T) {
	in, _ := goFixture(t, true)
	shape := in.Shape.(*fakeShape)
	shape.invocation = func(c component.Component, v runner.Variant) (runner.Invocation, error) {
		r, _ := runner.Lookup(runner.GoTest)
		inv, _ := r.Build(v, []string{"-race", "./..."})
		return inv, nil
	}
	tgt, stopped, ok := prepareTarget(in, Planned{Component: in.Selected[0]}, nil, nil)
	if !ok {
		t.Fatalf("not mutable: %s (%v)", stopped.Kind, stopped.Err)
	}
	if got, want := strings.Join(tgt.suite.Args, " "), "test -failfast -race=false ./..."; got != want {
		t.Errorf("suite = %q, want %q", got, want)
	}
	if got, want := strings.Join(tgt.build.Args, " "), "build -race=false ./..."; got != want {
		t.Errorf("build = %q, want %q", got, want)
	}
	// The baseline proves the suite passes under the race mode its mutants
	// run in.
	if slices.Contains(tgt.inv.Args, "-race") || !slices.Contains(tgt.inv.Args, "-race=false") {
		t.Errorf("baseline = %v, want the race detector off", tgt.inv.Args)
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

	times, err := packageTimes(t.Context(), "cli", nil, nil, "junit.xml")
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
	if _, err := packageTimes(t.Context(), dir, nil, nil, "junit.xml"); err == nil {
		t.Fatal("a report whose packages matched nothing read as a component with no tests")
	}
}

func TestAPackageBehindABuildTagIsKeyedUnderTheSuitesFlags(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/probe\n\ngo 1.24\n")
	writeFile(t, dir, "plain/plain.go", "package plain\n")
	writeFile(t, dir, "tagged/tagged.go", "//go:build integration\n\npackage tagged\n")
	writeFile(t, dir, "junit.xml", suiteReport(map[string]string{
		"example.com/probe/plain":  "0.5",
		"example.com/probe/tagged": "0.7",
	}))
	times, err := packageTimes(t.Context(), dir, nil, []string{"-tags", "integration"}, "junit.xml")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]time.Duration{"./plain": 500 * time.Millisecond, "./tagged": 700 * time.Millisecond}
	if !maps.Equal(times, want) {
		t.Errorf("times = %v, want %v", times, want)
	}
}

func TestAPackageListThatFailsIsAnError(t *testing.T) {
	// No go.mod and a path that is no package: go list answers an error,
	// which costs the run its per-package budgets and nothing else.
	dir := t.TempDir()
	writeFile(t, dir, "junit.xml", suiteReport(map[string]string{"example.com/probe/a": "0.5"}))
	if _, err := packageTimes(t.Context(), dir, nil, []string{"-mod=nonsense"}, "junit.xml"); err == nil {
		t.Fatal("a go list that failed read as a join")
	}
}

func TestAUnitsBudgetComesFromItsRecordedTime(t *testing.T) {
	unit := unitTimeouts(map[string]time.Duration{"./a": 2 * time.Minute}, 15*time.Minute, 0)
	if got, want := unit("./a"), 2*time.Minute*budgetFactor; got != want {
		t.Errorf("a recorded unit's budget = %s, want %s", got, want)
	}
	if got := unit("./b"); got != 0 {
		t.Errorf("an unrecorded unit's budget = %s, want none, which holds it to the whole budget", got)
	}
	if got := unitTimeouts(nil, 15*time.Minute, 7*time.Second)("./a"); got != 7*time.Second {
		t.Errorf("--timeout gave a unit %s, want the override", got)
	}
}

// clears counts each ClearReport call the fixture's lifecycle answers for the
// JUnit report, and lets the test fail one.
func clears(in RunMutantsIn, fail error) *int {
	n := new(int)
	lc := in.Lifecycle.(*fakeLifecycle)
	prev := lc.clearReport
	lc.clearReport = func(dir, report string) error {
		if report == "junit.xml" {
			*n++
			return fail
		}
		return prev(dir, report)
	}
	return n
}

func TestAResumedRunLeavesTheReportAlone(t *testing.T) {
	in, _ := goFixture(t, true)
	n := clears(in, nil)
	runToSummary(t, in)
	runToSummary(t, in)
	if *n != 1 {
		t.Errorf("the report was cleared %d time(s), want once: a resumed run does not rewrite it", *n)
	}
}

// The baseline still writes the report under --timeout, so it is cleared all
// the same, and only the reading is skipped.
func TestUnderAnOverrideTheReportIsClearedAndNeverRead(t *testing.T) {
	in, _ := goFixture(t, true)
	in.Timeout = time.Minute
	n := clears(in, nil)
	runToSummary(t, in)
	if *n != 1 {
		t.Errorf("the report was cleared %d time(s) under --timeout, want once: the baseline still writes it", *n)
	}
	if len(recordedBaseline(t, in).Packages) != 0 {
		t.Error("per-package times were read under --timeout")
	}
}

func TestAReportThatCannotBeClearedIsNeverRead(t *testing.T) {
	in, log := goFixture(t, true)
	clears(in, errors.New("read-only"))
	runToSummary(t, in)
	if len(recordedBaseline(t, in).Packages) != 0 {
		t.Error("a report that could not be cleared was read as this baseline's")
	}
	if !strings.Contains(log.String(), "read-only") {
		t.Errorf("the log does not say why the budgets fell back:\n%s", log.String())
	}
}

func TestAComponentDirectoryThatDoesNotExistIsAnError(t *testing.T) {
	if _, err := goPackageDirs(t.Context(), filepath.Join(t.TempDir(), "gone"), nil, nil, []string{"example.com/a"}); err == nil {
		t.Fatal("a component directory that does not exist was listed")
	}
}

func TestOnlyADirectoryUnderTheComponentIsAUnit(t *testing.T) {
	root, err := resolvedDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "a/a.go", "package a\n")
	elsewhere := t.TempDir()
	for name, tc := range map[string]struct {
		dir, want string
		ok        bool
	}{
		"the component's own":     {dir: root, want: ".", ok: true},
		"a package under it":      {dir: filepath.Join(root, "a"), want: "./a", ok: true},
		"a directory outside it":  {dir: elsewhere},
		"a directory that is not": {dir: filepath.Join(root, "gone")},
		"no directory at all":     {dir: ""},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := unitOf(root, tc.dir)
			if got != tc.want || ok != tc.ok {
				t.Errorf("unitOf(%s) = %q, %v; want %q, %v", tc.dir, got, ok, tc.want, tc.ok)
			}
		})
	}
}

// A lookup the run's end cuts short leaves the baseline unsaved and reported
// as interrupted, so a resume measures it again rather than holding every
// phase to the whole budget for good. The go on PATH here hangs at the
// lookup's `go list -e` and says when it got there, so the test ends the run
// exactly then.
func TestARunEndedDuringThePackageLookupSavesNoBaseline(t *testing.T) {
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go on PATH")
	}
	bin := t.TempDir()
	reached := filepath.Join(t.TempDir(), "listing")
	writeFile(t, bin, "go", "#!/bin/sh\nif [ \"$1 $2\" = 'list -e' ]; then touch '"+reached+"'; exec sleep 30; fi\nexec '"+realGo+"' \"$@\"\n")
	if err := os.Chmod(filepath.Join(bin, "go"), 0o700); err != nil { // #nosec G302 -- an executable stub inside the test's own temporary directory
		t.Fatal(err)
	}
	in, _ := goFixture(t, true)
	in.Shape.(*fakeShape).env = func(*toolchain.Env, component.Component, runner.Invocation) []string {
		return []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(reached); err == nil {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	out, err := RunMutants(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if got := out.Components[0].Kind; got != KindBaselineInterrupted {
		t.Errorf("kind = %s, want %s", got, KindBaselineInterrupted)
	}
	if _, err := os.Stat(filepath.Join(mutation.StateDir(in.StateDir, in.Selected[0].Name), "baseline.json")); err == nil {
		t.Error("a baseline whose lookup was cut short was saved")
	}
}

// recordingGo puts a go on PATH that appends each `go list` argv, and the
// environment it ran under, to a file, then runs the real go.
func recordingGo(t *testing.T) (env []string, record string) {
	t.Helper()
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go on PATH")
	}
	bin := t.TempDir()
	record = filepath.Join(t.TempDir(), "argv")
	writeFile(t, bin, "go", "#!/bin/sh\nif [ \"$1\" = list ]; then echo \"$* GOPROXY=$GOPROXY GOPRIVATE=$GOPRIVATE GONOPROXY=$GONOPROXY GOVCS=$GOVCS GOSUMDB=$GOSUMDB\" >> '"+record+"'; fi\nexec '"+realGo+"' \"$@\"\n")
	if err := os.Chmod(filepath.Join(bin, "go"), 0o700); err != nil { // #nosec G302 -- an executable stub inside the test's own temporary directory
		t.Fatal(err)
	}
	return []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "GOPRIVATE=example.com/*"}, record
}

// The lookup carries the suite's build-selection flags, runs with every
// network route closed, and never hands go list a name it would read as a
// flag.
func TestThePackageLookupCarriesTheSuitesFlagsAndStaysOffline(t *testing.T) {
	env, record := recordingGo(t)
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/probe\n\ngo 1.24\n")
	writeFile(t, dir, "plain/plain.go", "package plain\n")
	writeFile(t, dir, "junit.xml", suiteReport(map[string]string{
		"example.com/probe/plain": "0.5",
		"-toolexec=evil":          "0.5",
	}))
	if _, err := packageTimes(t.Context(), dir, env, []string{"-tags", "integration"}, "junit.xml"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(record) // #nosec G304 -- the test's own temporary file
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	for _, want := range []string{"list -e -race=false -tags integration ", "GOPROXY=off GOPRIVATE=#lydite-offline GONOPROXY=#lydite-offline GOVCS=*:off GOSUMDB=off"} {
		if !strings.Contains(got, want) {
			t.Errorf("go list ran as %q, want it to carry %q", got, want)
		}
	}
	if strings.Contains(got, "-toolexec") {
		t.Errorf("go list was handed a suite name that reads as a flag: %q", got)
	}
}

// A private-module pattern saved with `go env -w` comes back when the variable
// is merely emptied; the lookup's own values have to win over it.
func TestThePackageLookupsSettingsWinOverSavedGoEnv(t *testing.T) {
	saved := filepath.Join(t.TempDir(), "go.env")
	writeFile(t, filepath.Dir(saved), "go.env", "GOPRIVATE=example.com/*\nGONOPROXY=example.com/*\nGOPROXY=https://proxy.example.com\nGOSUMDB=sum.golang.org\n")
	env := append([]string{"GOENV=" + saved}, lookupEnv...)
	res := executil.RunOutputBounded(t.Context(), t.TempDir(), env, io.Discard, 0, "go", "env", "GOPRIVATE", "GONOPROXY", "GOPROXY", "GOVCS", "GOSUMDB")
	if !res.Ok() {
		t.Fatal(res.Err)
	}
	want := noModule + "\n" + noModule + "\noff\n*:off\noff"
	if got := strings.TrimSpace(res.Output); got != want {
		t.Errorf("go's effective settings under the lookup =\n%s\nwant\n%s", got, want)
	}
}

// Output still held open after go list exits zero is no complete answer.
func TestALookupWhoseOutputIsHeldOpenIsAnError(t *testing.T) {
	bin := t.TempDir()
	writeFile(t, bin, "go", "#!/bin/sh\nprintf '\"example.com/probe/a\"\\t\"%s\"\\n' \"$PWD\"\n(sleep 30) &\nexit 0\n")
	if err := os.Chmod(filepath.Join(bin, "go"), 0o700); err != nil { // #nosec G302 -- an executable stub inside the test's own temporary directory
		t.Fatal(err)
	}
	env := []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
	if _, err := goPackageDirs(t.Context(), t.TempDir(), env, nil, []string{"example.com/probe/a"}); err == nil {
		t.Fatal("a partial answer from a lookup whose output was held open read as complete")
	}
}

// The pattern standing in for "no private module" must match no module path
// prefix at all. It is one literal pattern, with no glob syntax and no list
// separator, holding a character no module path may: a pattern like that can
// only ever match a path holding the same character.
func TestTheNoModulePatternMatchesNoModulePath(t *testing.T) {
	if strings.ContainsAny(noModule, "*?[]\\,") {
		t.Errorf("%q is not one literal pattern", noModule)
	}
	if err := module.CheckPath(noModule); err == nil {
		t.Errorf("%q is a valid module path, so a module could be named by it", noModule)
	}
	for _, modulePath := range []string{"example.com", "example.com/widgets/lib", "github.com/a/b", "lydite.invalid", "lydite-offline", "golang.org/x/mod"} {
		if module.MatchPrefixPatterns(noModule, modulePath) {
			t.Errorf("%q matches the module path %q", noModule, modulePath)
		}
	}
}

// go list reports a package's directory with every symlink resolved, so the
// component's own directory is resolved the same way before the two are
// compared.
func TestAComponentDirectoryIsResolvedThroughItsSymlinks(t *testing.T) {
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	got, err := resolvedDir(link)
	if err != nil {
		t.Fatal(err)
	}
	if got != real {
		t.Errorf("resolvedDir(%s) = %s, want %s", link, got, real)
	}
}

// No report path is answered for a baseline whose times are not to be read:
// a component that is not Go or writes no report, a report that could not be
// cleared, and a run under --timeout.
func TestNoReportIsReadWhereNoTimesAreWanted(t *testing.T) {
	in, _ := goFixture(t, true)
	goTarget := target{lang: runner.Go, inv: runner.Invocation{JUnitReport: "junit.xml"}, dir: t.TempDir()}
	for name, tc := range map[string]struct {
		t       target
		timeout time.Duration
		fail    error
	}{
		"not go":      {t: target{lang: runner.TypeScript, inv: goTarget.inv, dir: goTarget.dir}},
		"no report":   {t: target{lang: runner.Go, dir: goTarget.dir}},
		"not cleared": {t: goTarget, fail: errors.New("read-only")},
		"--timeout":   {t: goTarget, timeout: time.Minute},
	} {
		in.Timeout = tc.timeout
		clears(in, tc.fail)
		if got := clearTimingReport(in, tc.t, io.Discard); got != "" {
			t.Errorf("%s: the report %q is read", name, got)
		}
	}
	in.Timeout = 0
	clears(in, nil)
	if got := clearTimingReport(in, goTarget, io.Discard); got != "junit.xml" {
		t.Errorf("a baseline about to be measured reads %q, want its report", got)
	}
}

// A directory whose name holds a newline still keys its package: each
// record's fields are quoted, so a line break inside one is not the end of it.
func TestAPackageUnderADirectoryWithANewlineInItsNameIsKeyed(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "check\nout")
	writeFile(t, dir, "go.mod", "module example.com/probe\n\ngo 1.24\n")
	writeFile(t, dir, "a/a.go", "package a\n")
	writeFile(t, dir, "junit.xml", suiteReport(map[string]string{"example.com/probe/a": "0.5"}))
	times, err := packageTimes(t.Context(), dir, nil, nil, "junit.xml")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := times, map[string]time.Duration{"./a": 500 * time.Millisecond}; !maps.Equal(got, want) {
		t.Errorf("times = %v, want %v", got, want)
	}
}

func TestALineThatIsNoRecordIsSkipped(t *testing.T) {
	for _, line := range []string{"go: warning", "\"a\"\tb", "a\t\"b\""} {
		if first, second, ok := unquotedPair(line); ok || first != "" || second != "" {
			t.Errorf("unquotedPair(%q) = %q, %q, %v; want nothing read", line, first, second, ok)
		}
	}
	if first, second, ok := unquotedPair("\"a\"\t\"b\\nc\""); !ok || first != "a" || second != "b\nc" {
		t.Errorf("unquotedPair of a record = %q, %q, %v; want a, b\\nc, true", first, second, ok)
	}
}
