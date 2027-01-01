package teststages

import (
	"context"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/coverage"
	"lydite/lydite/internal/gitstate"
	"lydite/lydite/internal/runner"
	testmeasure "lydite/lydite/internal/test/measure"
	testrun "lydite/lydite/internal/test/run"
)

// measured is a component that produced a measurement.
func measured(name string, covered, total int) testmeasure.Measurement {
	return testmeasure.Measurement{Name: name, Dir: name, Lang: runner.Go, Lines: contract.LineCount{Covered: covered, Total: total}}
}

// suitesAndOneWithout is two Go suites and a component declaring none.
func suitesAndOneWithout() component.File {
	return component.File{Components: []component.Component{
		{Name: "api", Dir: "api", Runner: runner.GoTest},
		{Name: "sdk", Dir: "sdk", Runner: runner.GoTest},
		{Name: "scripts", Dir: "scripts", DeclaredLang: runner.Shell},
	}}
}

// --no-coverage reports no coverage row at all, not even for a component
// declaring no suite: a row saying `unmeasured` on every fast local run trains
// readers to ignore the tag that exists to be noticed.
func TestCoverageWithoutInstrumentationReportsNothing(t *testing.T) {
	decl := suitesAndOneWithout()
	out, err := Coverage(context.Background(), CoverageIn{
		Dir: t.TempDir(), Decl: decl, Own: decl.Components, Config: config.Default(),
	})
	if err != nil {
		t.Fatalf("Coverage: %v", err)
	}
	if len(out.Rows) != 0 || len(out.NoSuiteRows) != 0 || out.Candidate != nil {
		t.Errorf("out = %+v, want nothing", out)
	}
}

// A run that measured and did not gate never renders as a pass, and says the
// baseline was not read. A component declaring no suite takes no part in any
// figure, and its own rows follow the section. A declaration covering no
// function is named on stderr.
func TestCoverageUngatedNeverRendersAsAPass(t *testing.T) {
	decl := suitesAndOneWithout()
	api := measured("api", 9, 10)
	api.Unused = []string{"api/x.go:3"}
	var warned strings.Builder

	out, err := Coverage(context.Background(), CoverageIn{
		Dir: t.TempDir(), Decl: decl, Own: decl.Components, Config: config.Default(),
		Measurements: []testmeasure.Measurement{api, measured("sdk", 8, 10)},
		Instrument:   true, Stderr: &warned,
	})
	if err != nil {
		t.Fatalf("Coverage: %v", err)
	}
	if got := labels(out.Rows); !strings.HasPrefix(got, "coverage(api),crap(api),coverage(sdk),crap(sdk),coverage(repo),") ||
		strings.Contains(got, "scripts") {
		t.Errorf("rows = %s, want each suite's coverage beside its CRAP, then the repository, and nothing about scripts", got)
	}
	for _, label := range []string{"coverage(api)", "coverage(sdk)", "coverage(repo)"} {
		if r := row(t, out.Rows, label); r.Status != contract.StatusContext {
			t.Errorf("%s = %+v, want context: nothing was gated", label, r)
		}
	}
	if b := row(t, out.Rows, "baseline"); b.Status != contract.StatusContext || !strings.Contains(b.Value, "pass --gate-coverage") {
		t.Errorf("baseline = %+v, want context naming the flag", b)
	}
	want := testrun.NoSuiteCoverageRows("scripts", 0)
	if labels(out.NoSuiteRows) != labels(want) {
		t.Errorf("no-suite rows = %s, want %s", labels(out.NoSuiteRows), labels(want))
	}
	if out.Candidate != nil || out.Findings != nil {
		t.Errorf("candidate = %+v, findings = %+v, want neither from a run that compared nothing", out.Candidate, out.Findings)
	}
	if !strings.Contains(warned.String(), "warning: api/x.go:3: ") {
		t.Errorf("stderr = %q, want the declaration covering no function named", warned.String())
	}
}

// A component this run was responsible for and never measured still takes its
// rows, and a run narrowed by `--component` answers nothing about the
// repository.
func TestCoverageNarrowedAccountsForEveryOwnedComponentAndNotTheRepository(t *testing.T) {
	decl := suitesAndOneWithout()
	out, err := Coverage(context.Background(), CoverageIn{
		Dir: t.TempDir(), Decl: decl, Own: decl.Components[:2], Config: config.Default(),
		Measurements: []testmeasure.Measurement{measured("api", 9, 10)},
		Instrument:   true, Narrowed: true,
	})
	if err != nil {
		t.Fatalf("Coverage: %v", err)
	}
	if strings.Contains(labels(out.Rows), "(repo)") {
		t.Errorf("rows = %s, want no figure over the repository from a narrowed run", labels(out.Rows))
	}
	if r := row(t, out.Rows, "coverage(sdk)"); r.Status != contract.StatusUnmeasured {
		t.Errorf("coverage(sdk) = %+v, want unmeasured: this run owned it and did not measure it", r)
	}
}

// A gate asked for and not run fails through a row and keeps the
// measurements, because they are what a reader needs to act on it.
func TestCoverageThatCouldNotGateFailsThroughARow(t *testing.T) {
	decl := suitesAndOneWithout()
	out, err := Coverage(context.Background(), CoverageIn{
		Dir: t.TempDir(), Decl: decl, Own: decl.Components[:1], Config: config.Default(),
		Measurements: []testmeasure.Measurement{measured("api", 9, 10)},
		Instrument:   true, Gate: true, Concurrency: 1,
	})
	if err != nil {
		t.Fatalf("Coverage: %v", err)
	}
	if b := row(t, out.Rows, "baseline"); b.Status != contract.StatusFail || b.Value != "not gated" || len(b.Detail) == 0 {
		t.Errorf("baseline = %+v, want a failure with its reason", b)
	}
	row(t, out.Rows, "coverage(api)")
	if out.Candidate != nil {
		t.Errorf("candidate = %+v, want none from a gate that could not run", out.Candidate)
	}
}

// On the default branch HEAD is its own merge-base: nothing is compared, the
// figures render as an ungated run's do, and this tree's measurement is
// proposed for recording.
func TestCoverageOnItsOwnMergeBaseProposesThisTree(t *testing.T) {
	root := pushedRepo(t, map[string]string{"api/x.go": "package api\n"})
	decl := component.File{Components: []component.Component{{Name: "api", Dir: "api", Runner: runner.GoTest}}}

	out, err := Coverage(context.Background(), CoverageIn{
		Dir: root, Decl: decl, Own: decl.Components, Config: config.Default(),
		Measurements: []testmeasure.Measurement{measured("api", 9, 10)},
		Instrument:   true, Gate: true, Concurrency: 1,
		Logs: refusingLogs(t),
	})
	if err != nil {
		t.Fatalf("Coverage: %v", err)
	}
	last := out.Rows[len(out.Rows)-1]
	if last.Label != "baseline" || last.Status != contract.StatusContext || !strings.Contains(last.Value, "HEAD is its own merge-base") {
		t.Errorf("last row = %+v, want the baseline row saying nothing was compared", last)
	}
	if r := row(t, out.Rows, "coverage(api)"); r.Status != contract.StatusContext {
		t.Errorf("coverage(api) = %+v, want context: nothing was compared", r)
	}
	tree, err := gitstate.TreeSHA(context.Background(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	c := out.Candidate
	if c == nil || c.Reason != "" || c.Tree != tree || c.Gated || c.GatedAgainst != nil {
		t.Fatalf("candidate = %+v, want this tree's, ungated", c)
	}
	if e, ok := c.Record["api"]; !ok || e.LineCount != (contract.LineCount{Covered: 9, Total: 10}) {
		t.Errorf("record = %+v, want api's measurement", c.Record)
	}
	if want := "1 of 1 component(s) ready for " + shortSHA(tree) + " — `lydite test record` lands it"; c.Value != want {
		t.Errorf("value = %q, want %q", c.Value, want)
	}
}

// A component this run selected and could not measure blocks the recording:
// the candidate still carries what was measured, and the record row says what
// blocked it.
func TestCoverageNamesTheComponentThatBlocksItsRecording(t *testing.T) {
	root := pushedRepo(t, map[string]string{"api/x.go": "package api\n"})
	decl := suitesAndOneWithout()
	var warned strings.Builder

	out, err := Coverage(context.Background(), CoverageIn{
		Dir: root, Decl: decl, Own: decl.Components, Config: config.Default(),
		Measurements: []testmeasure.Measurement{
			measured("api", 9, 10),
			testmeasure.UnmeasuredComponent(decl.Components[1], "test(sdk) did not pass: failed"),
		},
		Instrument: true, Gate: true, Concurrency: 1, Stderr: &warned,
	})
	if err != nil {
		t.Fatalf("Coverage: %v", err)
	}
	c := out.Candidate
	if c == nil || c.Reason != "" || len(c.Record) != 1 {
		t.Fatalf("candidate = %+v, want api's measurement kept", c)
	}
	if !strings.HasPrefix(c.Value, "not recorded — sdk has no coverage to record") {
		t.Errorf("value = %q, want sdk named as what blocks the recording", c.Value)
	}
	if !strings.Contains(warned.String(), `component "sdk" has no coverage to record`) {
		t.Errorf("stderr = %q, want the blocked recording explained", warned.String())
	}
}

// A base tree with no cached baseline is measured in a throwaway worktree,
// through the logs the run was given, at the base tree's own scan root. A
// base tree that measured nothing is said so, and a run that measured nothing
// proposes a candidate that establishes nothing.
func TestCoverageMeasuresAnUncachedBaseTreeInAWorktree(t *testing.T) {
	declared := "components:\n  - name: sh\n    dir: .\n    command: [\"sh\", \"-c\", \"exit 0\"]\n"
	root := pushedRepo(t, map[string]string{component.FileName: declared})
	commit(t, root, "README.md", "a change\n")
	decl := component.File{Components: []component.Component{{Name: "sh", Dir: ".", Command: []string{"sh", "-c", "exit 0"}}}}
	var roots []string
	logs := func(r, _ string, stream bool) (testrun.Opener, func()) {
		roots = append(roots, r)
		if stream {
			t.Error("a base tree's run was mirrored to the terminal")
		}
		return Logs(nil).open(r, stream)
	}
	var warned strings.Builder

	out, err := Coverage(context.Background(), CoverageIn{
		Dir: root, Decl: decl, Own: decl.Components, Config: config.Default(),
		Measurements: []testmeasure.Measurement{testmeasure.UnmeasurableComponent(decl.Components[0], "a raw command")},
		Instrument:   true, Gate: true, Concurrency: 1, Logs: logs, Stderr: &warned,
	})
	if err != nil {
		t.Fatalf("Coverage: %v", err)
	}
	if len(roots) != 1 || roots[0] == root || !strings.HasPrefix(filepath.Base(roots[0]), "lydite-baseline-") {
		t.Errorf("logs opened under %v, want once, under a throwaway worktree", roots)
	}
	if first := out.Rows[0]; first.Label != "baseline" || !strings.Contains(first.Value, "measuring it now") {
		t.Errorf("first row = %+v, want the base tree's measurement announced", first)
	}
	if !strings.Contains(warned.String(), "measured no coverage at all at ") {
		t.Errorf("stderr = %q, want a base tree that measured nothing named", warned.String())
	}
	if c := out.Candidate; c == nil || c.Reason != "no component produced a measurement" || c.Tree == "" || !strings.HasPrefix(c.Value, "nothing to record — ") {
		t.Errorf("candidate = %+v, want one that establishes nothing and names its tree", c)
	}
}

func TestAKotlinPatchRowNamesAChangeInAGapAsUnmeasured(t *testing.T) {
	root := pushedRepo(t, map[string]string{"app/A.kt": "class A\n", "app/B.kt": "class B\n"})
	git(t, root, "checkout", "-q", "-b", "change")
	commit(t, root, "app/B.kt", "class B2\n")
	m := testmeasure.Measurement{Name: "app", Dir: "app", Lang: runner.Kotlin,
		Lines: contract.LineCount{Covered: 1, Total: 1}, Hits: coverage.LineHits{"app/A.kt": {1: 1}},
		Gaps: coverage.Gaps{Unreadable: []string{"app/B.kt"}}}

	rows, parts, files, _, err := patchRows(context.Background(), io.Discard, root, "main", component.File{},
		[]testmeasure.Measurement{m}, gitstate.Baseline{}, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	if rows["app"].Status != contract.StatusUnmeasured || len(parts) != 0 || !maps.Equal(files, map[string]bool{"app/B.kt": false}) {
		t.Fatalf("rows = %+v parts = %+v files = %v, want one unmeasured row and the file unmeasured", rows, parts, files)
	}

	// A covered line beside it gives the change a figure, which does not pass.
	commit(t, root, "app/A.kt", "class A2\n")
	_, parts, files, _, err = patchRows(context.Background(), io.Discard, root, "main", component.File{},
		[]testmeasure.Measurement{m}, gitstate.Baseline{"app": m.Entry()}, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	if got := testmeasure.ComposedPatchRow("patch(repo)", parts, files, 0); got.Status != contract.StatusUnmeasured ||
		!strings.Contains(got.Value, "100.0% (1/1 new lines)") {
		t.Errorf("patch(repo) = %+v, want it unmeasured with the line it read", got)
	}
}

// A changed file with no per-line coverage is warned about by count, and a
// change to lines no report counts, in a file one lists, takes no row at all.
func TestOnlyAChangeInAGapIsWarnedAbout(t *testing.T) {
	root := pushedRepo(t, map[string]string{"app/A.kt": "class A\n", "app/B.kt": "class B\n"})
	git(t, root, "checkout", "-q", "-b", "change")
	commit(t, root, "app/A.kt", "class A\n// a comment\n")
	m := testmeasure.Measurement{Name: "app", Dir: "app", Lang: runner.Kotlin,
		Lines: contract.LineCount{Covered: 1, Total: 1}, Hits: coverage.LineHits{"app/A.kt": {1: 1}},
		Gaps: coverage.Gaps{Unreadable: []string{"app/B.kt"}}}
	patch := func() (int, string) {
		t.Helper()
		var warned strings.Builder
		rows, _, _, _, err := patchRows(context.Background(), &warned, root, "main", component.File{},
			[]testmeasure.Measurement{m}, gitstate.Baseline{}, config.Default())
		if err != nil {
			t.Fatal(err)
		}
		return len(rows), warned.String()
	}

	if rows, warned := patch(); rows != 0 || warned != "" {
		t.Errorf("%d row(s), stderr = %q, want neither a row nor a warning", rows, warned)
	}
	commit(t, root, "app/B.kt", "class B2\n")
	if rows, warned := patch(); rows != 1 || !strings.Contains(warned, `component "app" and 1 of its changed file(s) have no per-line coverage`) {
		t.Errorf("%d row(s), stderr = %q, want one row and B.kt warned about", rows, warned)
	}
}

// A component whose every reported line is in a gap has no measurement, and its
// changed files still keep patch(repo) from passing.
func TestAPatchOverAComponentEntirelyInAGapIsUnmeasured(t *testing.T) {
	root := pushedRepo(t, map[string]string{"a/A.kt": "class A\n", "b/B.kt": "class B\n"})
	git(t, root, "checkout", "-q", "-b", "change")
	commit(t, root, "a/A.kt", "class A2\n")
	commit(t, root, "b/B.kt", "class B2\n")
	a := testmeasure.Measurement{Name: "a", Dir: "a", Lang: runner.Kotlin,
		Lines: contract.LineCount{Covered: 1, Total: 1}, Hits: coverage.LineHits{"a/A.kt": {1: 1}}}
	b := testmeasure.Measurement{Name: "b", Dir: "b", Lang: runner.Kotlin, Why: "no line", Hits: coverage.LineHits{},
		Gaps: coverage.Gaps{Unreadable: []string{"b/B.kt"}}}

	rows, parts, files, _, err := patchRows(context.Background(), io.Discard, root, "main", component.File{},
		[]testmeasure.Measurement{a, b}, gitstate.Baseline{"a": a.Entry()}, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	if rows["a"].Status != contract.StatusPass || rows["b"].Status != contract.StatusUnmeasured {
		t.Errorf("rows = %+v, want patch(a) passing and patch(b) unmeasured", rows)
	}
	if got := testmeasure.ComposedPatchRow("patch(repo)", parts, files, 0); got.Status != contract.StatusUnmeasured ||
		!strings.Contains(got.Value, "1 changed source file(s)") {
		t.Errorf("patch(repo) = %+v, want it unmeasured, counting b's file", got)
	}

	// b's own shard records nothing, and its candidate still carries the file.
	c := candidateThisTree(context.Background(), io.Discard, root, component.File{}, []testmeasure.Measurement{b},
		gitstate.Snapshot{}, gitstate.Snapshot{}, true, nil, map[string]bool{"b/B.kt": false}, 0)
	if c.Reason == "" || !maps.Equal(c.PatchFiles, map[string]bool{"b/B.kt": false}) {
		t.Errorf("candidate = %+v, want a reason and b's file", c)
	}
}

// A component that should have been measured and was not keeps patch(repo) from
// passing over its changed source, with no gap to name the files. One no run
// could measure, or this run did not select, does not.
func TestAPatchOverAComponentWithNoReportIsUnmeasured(t *testing.T) {
	root := pushedRepo(t, map[string]string{"README.md": "base\n"})
	git(t, root, "checkout", "-q", "-b", "change")
	for _, file := range []string{"a/a.go", "b/b.go", "b/b_test.go", "b/testdata/f.go", "k/src/main/K.java", "k/src/test/KTest.java", "ts/x.ts", "ts/x.test.ts"} {
		commit(t, root, file, "changed\n")
	}
	a := measured("a", 1, 1)
	a.Hits = coverage.LineHits{"a/a.go": {1: 1}}
	for name, tc := range map[string]struct {
		m      testmeasure.Measurement
		status contract.Status
	}{
		"go":           {testmeasure.Measurement{Name: "b", Dir: "b", Lang: runner.Go}, contract.StatusUnmeasured},
		"kotlin":       {testmeasure.Measurement{Name: "k", Dir: "k", Lang: runner.Kotlin}, contract.StatusUnmeasured},
		"typescript":   {testmeasure.Measurement{Name: "ts", Dir: "ts", Lang: runner.TypeScript}, contract.StatusUnmeasured},
		"unmeasurable": {testmeasure.Measurement{Name: "b", Dir: "b", Lang: runner.Go, Unmeasurable: true}, contract.StatusPass},
		"unselected":   {testmeasure.Measurement{Name: "b", Dir: "b", Lang: runner.Go, Unselected: true}, contract.StatusPass},
	} {
		tc.m.Why = "its report could not be read"
		rows, parts, files, _, err := patchRows(context.Background(), io.Discard, root, "main", component.File{},
			[]testmeasure.Measurement{a, tc.m}, gitstate.Baseline{"a": a.Entry()}, config.Default())
		if err != nil {
			t.Fatal(err)
		}
		if rows[tc.m.Name].Status != contract.StatusUnmeasured {
			t.Errorf("%s: its own row = %+v, want unmeasured", name, rows[tc.m.Name])
		}
		got := testmeasure.ComposedPatchRow("patch(repo)", parts, files, 0)
		if got.Status != tc.status || (tc.status == contract.StatusUnmeasured) != strings.Contains(got.Value, "1 changed source file(s)") {
			t.Errorf("%s: patch(repo) = %+v, want %s", name, got, tc.status)
		}
	}
}

// A report that was read and lists no coverable line answers for the component:
// the change holds nothing to cover, as a declaration in a measured one does not.
func TestAPatchOverAComponentWithNoCoverableLinePasses(t *testing.T) {
	root := pushedRepo(t, map[string]string{"types/go.mod": "module types\n\ngo 1.24\n"})
	git(t, root, "checkout", "-q", "-b", "change")
	commit(t, root, "a/a.go", "package a\n")
	commit(t, root, "types/types.go", "package types\n\ntype T int\n")
	types := component.Component{Name: "types", Dir: "types", Runner: runner.GoTest}
	measure := func() testmeasure.Measurement {
		return testmeasure.Measure(context.Background(), root, types, runner.Invocation{CoverageReport: "c.out"},
			config.Default(), nil, true, os.Environ(), nil)
	}
	a := measured("a", 1, 1)
	a.Hits = coverage.LineHits{"a/a.go": {1: 1}}
	check := func(why string, want contract.Status) {
		t.Helper()
		m := measure()
		if m.Measured() || !strings.Contains(m.Why, why) {
			t.Fatalf("measurement = %+v, want none, because %q", m, why)
		}
		_, parts, files, _, err := patchRows(context.Background(), io.Discard, root, "main", component.File{},
			[]testmeasure.Measurement{a, m}, gitstate.Baseline{"a": a.Entry()}, config.Default())
		if err != nil {
			t.Fatal(err)
		}
		if got := testmeasure.ComposedPatchRow("patch(repo)", parts, files, 0); got.Status != want {
			t.Errorf("%s: patch(repo) = %+v, want %s", why, got, want)
		}
	}
	check("reading the coverage report", contract.StatusUnmeasured)
	if err := os.WriteFile(filepath.Join(root, "types", "c.out"), []byte("mode: set\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("lists no coverable line", contract.StatusPass)
}

// A component with no report owes only the files its report would have counted.
// One another component measured, a deeper component of its language owns, an
// exclude names or a generator wrote is none of them. A file under a deeper
// component of another language, or under one with no runner, still is.
func TestAComponentWithNoReportOwesOnlyItsOwnFiles(t *testing.T) {
	decl := component.File{
		Components: []component.Component{
			{Name: "root", Dir: ".", Runner: runner.GoTest},
			{Name: "twin", Dir: ".", Runner: runner.GoTest},
			{Name: "b", Dir: "b", Runner: runner.GoTest},
			{Name: "web", Dir: "web", Runner: runner.Vitest},
			{Name: "tools", Dir: "tools", Command: []string{"make"}},
			{Name: "lint", Dir: "lint", DeclaredLang: runner.Go},
		},
		Excludes: []string{"old/**"},
	}
	unread := func(name, dir string) testmeasure.Measurement {
		return testmeasure.Measurement{Name: name, Dir: dir, Lang: runner.Go, Why: "its suite failed"}
	}
	b, twin := measured("b", 1, 1), measured("twin", 1, 1)
	b.Hits = coverage.LineHits{"b/x.go": {1: 1}}
	twin.Dir, twin.Hits = ".", coverage.LineHits{"y.go": {1: 1}}
	for name, tc := range map[string]struct {
		file, text string
		ms         []testmeasure.Measurement
		want       string
	}{
		"deeper component's":              {"b/x.go", "package b\n", []testmeasure.Measurement{unread("root", "."), b}, ""},
		"deeper component's, no line":     {"b/types.go", "package b\n", []testmeasure.Measurement{unread("root", "."), b}, ""},
		"deeper component's, both unread": {"b/x.go", "package b\n", []testmeasure.Measurement{unread("root", "."), unread("b", "b")}, "b/x.go"},
		"measured by a twin":              {"y.go", "package y\n", []testmeasure.Measurement{unread("root", "."), twin}, ""},
		"excluded":                        {"old/x.go", "package old\n", []testmeasure.Measurement{unread("root", ".")}, ""},
		"generated":                       {"x.gen.go", "// Code generated by x. DO NOT EDIT.\n\npackage x\n", []testmeasure.Measurement{unread("root", ".")}, ""},
		"under another language's":        {"web/embed.go", "package web\n", []testmeasure.Measurement{unread("root", ".")}, "web/embed.go"},
		"under a raw command's":           {"tools/x.go", "package tools\n", []testmeasure.Measurement{unread("root", "."), b}, "tools/x.go"},
		"under a declared language's":     {"lint/x.go", "package lint\n", []testmeasure.Measurement{unread("root", "."), b}, "lint/x.go"},
	} {
		root := pushedRepo(t, map[string]string{"README.md": "base\n"})
		git(t, root, "checkout", "-q", "-b", "change")
		commit(t, root, tc.file, tc.text)
		_, _, files, _, err := patchRows(context.Background(), io.Discard, root, "main", decl, tc.ms, gitstate.Baseline{}, config.Default())
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(testmeasure.Unmeasured(files), " "); got != tc.want {
			t.Errorf("%s: unmeasured = %q, want %q", name, got, tc.want)
		}
	}
}

// A Kover report lists the Java compiled beside the Kotlin, and its lines are
// held to the same gate.
func TestAnUncoveredChangedJavaFileFailsAKotlinComponentsPatch(t *testing.T) {
	root := pushedRepo(t, map[string]string{"app/A.kt": "class A\n"})
	git(t, root, "checkout", "-q", "-b", "change")
	commit(t, root, "app/Billing.java", "class Billing {}\n")
	m := testmeasure.Measurement{Name: "app", Dir: "app", Lang: runner.Kotlin, Lines: contract.LineCount{Covered: 1, Total: 2},
		Hits: coverage.LineHits{"app/A.kt": {1: 1}, "app/Billing.java": {1: 0}}}

	rows, _, _, findings, err := patchRows(context.Background(), io.Discard, root, "main", component.File{},
		[]testmeasure.Measurement{m}, gitstate.Baseline{"app": m.Entry()}, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	if rows["app"].Status != contract.StatusFail || len(findings) != 1 || findings[0].Path != "app/Billing.java" {
		t.Errorf("rows = %+v findings = %+v, want patch(app) failed on Billing.java", rows, findings)
	}
}
