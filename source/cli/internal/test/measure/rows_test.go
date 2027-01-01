package measure

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/coverage"
	"lydite/lydite/internal/crap"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/gitstate"
	"lydite/lydite/internal/orphan"
	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/ui"
)

// lines is a measured count, for a test that cares about the ratio rather than
// about which report produced it.
func lines(covered, total int) contract.LineCount {
	return contract.LineCount{Covered: covered, Total: total}
}

// entry is a baseline entry with no producer, for a test whose subject is the
// arithmetic rather than the instrument. A test about the producer names one.
func entry(covered, total int) contract.Entry {
	return contract.Entry{LineCount: lines(covered, total)}
}

// producing builds a measured entry attributed to one instrument.
func producing(covered, total int, producer string) contract.Entry {
	return contract.Entry{LineCount: lines(covered, total), Producer: producer}
}

// measured is a component that produced a measurement.
func measured(name string, lang runner.Lang, covered, total int) Measurement {
	return Measurement{Name: name, Dir: name, Lang: lang, Lines: lines(covered, total)}
}

// The three altitudes are sums over one stored quantity, so they cannot
// disagree — and the language figure weights by lines rather than averaging
// percentages. A 1000-line component at 90% and a 10-line one at 0% is 89.1%,
// not the 45% a mean would report.
func TestComposedFiguresAreLineWeighted(t *testing.T) {
	ms := []Measurement{
		measured("big", runner.Go, 900, 1000),
		measured("tiny", runner.Go, 0, 10),
	}
	got, fresh, carried := composed(ms, nil, Everything)
	if got != lines(900, 1010) {
		t.Fatalf("composed = %+v, want {900 1010}", got)
	}
	if fresh != 2 || carried != 0 {
		t.Errorf("contributors = %d fresh, %d carried; want 2 and 0", fresh, carried)
	}
	if pct := got.Percent(); pct < 89.1 || pct > 89.2 {
		t.Errorf("percent = %v, want ~89.1 — a mean of the two would be 45", pct)
	}
}

// A component that produced no measurement contributes the counts already
// recorded for the tree it is unchanged from, and the row says how many of
// each the figure is made of. A composed figure that does not say what it
// measured is indistinguishable from one that measured everything.
func TestACarriedComponentIsCountedAndNamed(t *testing.T) {
	current := []Measurement{
		measured("api", runner.Go, 50, 100),
		{Name: "sdk", Dir: "sdk", Lang: runner.Go, Lines: lines(80, 100)},
	}
	baseline := gitstate.Baseline{"api": entry(50, 100), "sdk": entry(80, 100)}
	row := ComposedRow("coverage(subset)", current, map[string]bool{"sdk": true}, baseline, onlyLang(runner.Go), 0.1)
	if row.Status != contract.StatusPass {
		t.Fatalf("row = %+v, want a pass", row)
	}
	if !strings.Contains(row.Value, "2 of 2 component(s), 1 carried forward") {
		t.Errorf("value = %q, want it to name what it measured and what it carried", row.Value)
	}
}

// The baseline side of a composed comparison sums exactly the components the
// current side covers. Summing the whole baseline instead would compare this
// run's components against the base tree's, so every narrowed run would read
// as a regression the size of the component it did not run.
func TestAComposedComparisonOnlyCoversWhatItMeasured(t *testing.T) {
	// api is measured and unchanged; sdk did not run and the baseline has no
	// entry for it, so it contributes to neither side.
	current := []Measurement{
		measured("api", runner.Go, 50, 100),
		UnmeasuredComponent(component.Component{Name: "sdk", Dir: "sdk", Runner: runner.GoTest}, "not affected"),
	}
	baseline := gitstate.Baseline{"api": entry(50, 100), "sdk": entry(5, 1000)}
	row := ComposedRow("coverage(subset)", current, nil, baseline, onlyLang(runner.Go), 0.1)
	if row.Status == contract.StatusFail {
		t.Fatalf("row = %+v — the unrun component's baseline must not drag the comparison", row)
	}
	if !strings.Contains(row.Value, "1 of 2 component(s)") {
		t.Errorf("value = %q, want it to say only one component was in the figure", row.Value)
	}
}

// A composed figure whose baseline does not cover every component in it is
// reported as new rather than compared. A partial comparison is a different
// quantity, and rendering one as a comparison is exactly the class of error
// this gate exists to avoid.
func TestAComposedFigureWithAnIncompleteBaselineIsNotCompared(t *testing.T) {
	current := []Measurement{
		measured("api", runner.Go, 50, 100),
		measured("sdk", runner.Go, 90, 100),
	}
	row := ComposedRow("coverage(subset)", current, nil, gitstate.Baseline{"api": entry(50, 100)}, onlyLang(runner.Go), 0.1)
	if row.Status != contract.StatusNew {
		t.Errorf("row = %+v, want new — the baseline covers one of the two components", row)
	}
}

// Only a component this run did not select carries its baseline forward. One
// that ran and failed may be exactly what changed, so its old entry is a guess
// — and carrying it renders as a pass, so a language whose only component
// failed to build would report that component's last good figure with a ✓
// beside it.
func TestOnlyAnUnselectedComponentCarriesForward(t *testing.T) {
	decl := component.File{Components: []component.Component{
		{Name: "web", Dir: "web", Runner: runner.Vitest},
	}}
	for _, tc := range []struct {
		name      string
		carryable bool
		want      contract.Status
	}{
		{"a component selection skipped", true, contract.StatusPass},
		{"a component that failed", false, contract.StatusUnmeasured},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := UnmeasuredComponent(decl.Components[0], "why")
			m.Carryable = tc.carryable
			baseline := gitstate.Baseline{"web": entry(80, 100)}
			current := []Measurement{m}
			carried := map[string]bool{}
			if tc.carryable {
				current = []Measurement{FromEntry(Measurement{Name: "web", Dir: "web", Lang: runner.TypeScript}, baseline["web"])}
				carried["web"] = true
			}
			row := ComposedRow("coverage(subset)", current, carried, baseline, onlyLang(runner.TypeScript), 0.1)
			if row.Status != tc.want {
				t.Errorf("row = %+v, want %q", row, tc.want)
			}
		})
	}
}

// The aggregate says the repository did not get worse; the per-component patch
// rows say each component's new code met its own standard. Neither answers what
// a reviewer asks about a change spanning several components — was the new code
// in this change tested — so a composed patch figure gates it.
func TestComposedPatchGatesNewCodeAcrossComponents(t *testing.T) {
	// Each component's own patch clears its own baseline on tolerance, and the
	// change as a whole does not: this is the case the per-component rows and
	// the aggregate both let through.
	base := contract.LineCount{Covered: 825, Total: 1000} // 82.5%
	parts := []PatchPart{
		{Name: "a", Lang: runner.Go, Hit: 40, Total: 50, Base: base},
		{Name: "b", Lang: runner.Go, Hit: 40, Total: 50, Base: base},
	}
	got := ComposedPatchRow("go patch", parts, nil, 0.1)
	if got.Status != contract.StatusFail {
		t.Fatalf("80.0%% of new lines against an 82.5%% baseline must fail: %+v", got)
	}
	for _, want := range []string{"80.0%", "baseline 82.5%", "below it by 2.5%"} {
		if !strings.Contains(got.Value, want) {
			t.Errorf("the row does not say %q: %q", want, got.Value)
		}
	}
}

// Summed over changed lines, never averaged over components: a mean lets a
// two-line component outvote a two-hundred-line one, which is the error
// ADR 0007 records for the aggregate.
func TestComposedPatchIsWeightedByChangedLines(t *testing.T) {
	base := contract.LineCount{Covered: 50, Total: 100} // 50%
	parts := []PatchPart{
		{Name: "big", Lang: runner.Go, Hit: 190, Total: 200, Base: base},
		{Name: "tiny", Lang: runner.Go, Hit: 0, Total: 2, Base: base},
	}
	got := ComposedPatchRow("go patch", parts, nil, 0.1)
	if got.Status != contract.StatusPass {
		t.Fatalf("190/202 new lines against a 50%% baseline must pass; a mean of 95%% and 0%% would fail it. got %+v", got)
	}
	if !strings.Contains(got.Value, "190/202 new lines") {
		t.Errorf("the row does not show the summed counts: %q", got.Value)
	}
}

// A component with no baseline contributes new lines to the figure and nothing
// to the comparison, so comparing anyway would report movement nobody caused —
// the rule ComposedRow already follows for the aggregate.
func TestComposedPatchWillNotCompareAgainstAPartialBaseline(t *testing.T) {
	parts := []PatchPart{
		{Name: "a", Lang: runner.Go, Hit: 40, Total: 50, Base: contract.LineCount{Covered: 80, Total: 100}},
		{Name: "fresh", Lang: runner.Go, Hit: 50, Total: 50},
	}
	got := ComposedPatchRow("go patch", parts, nil, 0.1)
	if got.Status != contract.StatusNew {
		t.Fatalf("a partial baseline must not be compared against: %+v", got)
	}
	if !strings.Contains(got.Value, "fresh") {
		t.Errorf("the row does not name the component missing a baseline: %q", got.Value)
	}
}

// A composed figure holds no line of a changed file no report measured, so it
// never passes over one.
func TestComposedPatchNeverPassesOverAnUnmeasuredChangedFile(t *testing.T) {
	half := contract.LineCount{Covered: 50, Total: 100}
	for name, tc := range map[string]struct {
		parts  []PatchPart
		status contract.Status
		value  string
	}{
		"a pass": {[]PatchPart{{Name: "a", Hit: 1, Total: 1, Base: half}},
			contract.StatusUnmeasured, "100.0% (1/1 new lines), 1 component(s)"},
		"no figure":   {nil, contract.StatusUnmeasured, "2 changed source file(s)"},
		"a failure":   {[]PatchPart{{Name: "a", Total: 1, Base: half}}, contract.StatusFail, "0.0% (0/1 new lines)"},
		"no baseline": {[]PatchPart{{Name: "a", Total: 1}}, contract.StatusNew, "no baseline yet for a"},
	} {
		got := ComposedPatchRow("patch(repo)", tc.parts, map[string]bool{"a/seen.go": true, "a/x.go": false, "b/x.go": false}, 0.1)
		if got.Status != tc.status || got.Label != "patch(repo)" || !strings.Contains(got.Value, tc.value) {
			t.Errorf("%s: row = %+v, want %s saying %q", name, got, tc.status, tc.value)
		}
		if said := got.Value + strings.Join(got.Detail, " "); !strings.Contains(said, "2 changed source file(s)") || !strings.Contains(said, "b/x.go") || strings.Contains(said, "seen.go") || strings.Contains(said, "NaN") {
			t.Errorf("%s: %q does not count and name what it leaves out", name, said)
		}
	}
}

// onlyLang filters a composed figure to a subset of the components.
//
// A test helper rather than production code: coverage composes at the
// component and the repository, and a language is neither, so nothing in a run
// builds a figure this way. The composition itself is still what these tests
// are about.
func onlyLang(l runner.Lang) func(Measurement) bool {
	return func(m Measurement) bool { return m.Lang == l }
}

// A composed figure refuses to compare when any component in it was measured by
// a different instrument, and says which — the same rule it already applies to a
// component with no baseline, with words that tell the two apart. A reader
// cannot act on "no baseline yet" for a component that has had one for months.
func TestAComposedFigureNamesAReinstrumentedComponent(t *testing.T) {
	api := measured("api", "go", 50, 100)
	api.Producer = "go 1.26.6"
	web := measured("web", "typescript", 80, 100)
	web.Producer = "vitest 4.1.11, @vitest/coverage-v8 4.1.11"
	baseline := gitstate.Baseline{
		"api": producing(50, 100, "go 1.26.6"),
		"web": producing(80, 100, "vitest 3.2.7, @vitest/coverage-v8 3.2.7"),
	}

	row := ComposedRow(RepoLabel("coverage"), []Measurement{api, web}, nil, baseline, Everything, 0.1)
	if row.Status != "new" {
		t.Errorf("coverage(repo) = %+v, want new — its baseline does not cover every component", row)
	}
	if !strings.Contains(row.Value, "different instrument") || !strings.Contains(row.Value, "web") {
		t.Errorf("row = %q, want the reinstrumented component named", row.Value)
	}
	if strings.Contains(row.Value, "no baseline yet") {
		t.Errorf("row = %q, want a baseline that exists not described as absent", row.Value)
	}
}

// A component declaring a raw command has no producer, because lydite does not
// know what such a run would invoke, let alone what wrote a report.
func TestAComponentWithARawCommandHasNoProducer(t *testing.T) {
	c := component.Component{Name: "docs", Dir: "docs", Command: []string{"make", "docs"}}
	if got := producerOf(t.Context(), t.TempDir(), c, config.Default(), nil, nil); got != "" {
		t.Errorf("producer = %q, want nothing for a component lydite does not invoke", got)
	}
}

// A deeper component's build, and an excluded fixture's, are not this one's
// instrument, by the same predicate the coverage gaps leave their files out.
func TestAGradleProducerLeavesOutWhatIsAnotherComponents(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "init", "--quiet", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	for name, content := range map[string]string{
		"svc/gradle/wrapper/gradle-wrapper.properties": "distributionUrl=https://example.test/gradle-8.14.9-bin.zip\n",
		"svc/build.gradle.kts":                         `kotlin("jvm") version "2.2.21"`,
		"svc/mobile/build.gradle.kts":                  `kotlin("jvm") version "9.9.9"`,
		"svc/testdata/build.gradle.kts":                `kotlin("jvm") version "9.9.9"`,
	} {
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	svc := component.Component{Name: "svc", Dir: "svc", Runner: runner.GradleKotlin}
	declared := component.File{Excludes: []string{"svc/testdata/**"},
		Components: []component.Component{svc, {Name: "mobile", Dir: "svc/mobile", Runner: runner.GradleKotlin}}}
	const want = "kotlin 2.2.21, gradle 8.14.9, kover unidentified, kover xml"
	if got := producerOf(t.Context(), root, svc, config.Default(), nil, orphan.Elsewhere(declared, svc)); got != want {
		t.Errorf("producer = %q, want %q", got, want)
	}
}

// A producer holds versions the change's author writes, and a comment over the
// platform's size limit is refused whole.
func TestAMismatchRowBoundsAVeryLongProducer(t *testing.T) {
	m := measured("app", "kotlin", 50, 100)
	m.Producer = "kotlin " + strings.Repeat("9", 70_000)
	row := ComponentRow(m, gitstate.Baseline{"app": producing(50, 100, "kotlin 2.2.21")}, 0.1)
	if row.Status != contract.StatusNew || !strings.Contains(row.Value, "baseline by kotlin 2.2.21") {
		t.Errorf("row = %+v, want a mismatch naming both producers", row)
	}
	if len(row.Value) > 2*gitdiff.ReportedRunes {
		t.Errorf("row value is %d bytes, want the producer cut", len(row.Value))
	}
}

// A scope is a component's declared arguments, which the change's author writes.
// Two that differ only past the cut are still two scopes.
func TestAScopeChangeRowBoundsTheScope(t *testing.T) {
	long := "go 1.27.5, scope -coverpkg=" + strings.Repeat("x", 70_000)
	for name, producer := range map[string]string{
		"over-long": long + "y",
		"newline":   "go 1.27.5, scope ./a\n./b",
	} {
		m := measured("api", runner.Go, 50, 100)
		m.Producer, m.CRAP = producer, crap.Report{Scored: 1}
		coverageRow := ComponentRow(m, gitstate.Baseline{"api": producing(50, 100, long)}, 0.1)
		crapRow, _ := CRAPRow(m, gitstate.CRAPBaseline{"api": {Producer: long}}, true)
		for _, row := range []ui.Row{coverageRow, crapRow} {
			if row.Status != contract.StatusNew || !strings.Contains(row.Value, "the measured scope changed") {
				t.Errorf("%s: %s is %s, want a scope change", name, row.Label, row.Status)
			}
			if len(row.Value) > 3*gitdiff.ReportedRunes || strings.Contains(row.Value, "\n") {
				t.Errorf("%s: %s is %d bytes, want one bounded line", name, row.Label, len(row.Value))
			}
		}
	}
}

func TestACrapFindingCarriesItsFix(t *testing.T) {
	m := Measurement{Name: "app", CRAP: crap.Report{Over: []crap.Function{{Name: "F", File: "a.go", Line: 3}}}}
	findings := crapFindings("crap", m)
	if len(findings) != 1 {
		t.Fatalf("crapFindings = %v, want one", findings)
	}
	const want = "Add tests that cover this function, or split it into smaller functions."
	if findings[0].Fix != want {
		t.Errorf("Fix = %q, want %q", findings[0].Fix, want)
	}
}

func TestAPatchFindingCarriesItsFix(t *testing.T) {
	m := Measurement{Name: "app", Hits: coverage.LineHits{"a.go": {1: 0, 2: 0}}}
	findings := PatchFindings(ui.Row{Status: contract.StatusFail, Label: "patch"}, t.TempDir(), m,
		map[string][]int{"a.go": {1, 2}})
	if len(findings) != 1 {
		t.Fatalf("PatchFindings = %v, want one", findings)
	}
	const want = "Add a test that executes these lines."
	if findings[0].Fix != want {
		t.Errorf("Fix = %q, want %q", findings[0].Fix, want)
	}
}

func TestEachKindOfGapTakesItsOwnUnmeasuredRow(t *testing.T) {
	m := measured("app", runner.Kotlin, 1, 1)
	if rows := GapRows(m); len(rows) != 0 {
		t.Fatalf("rows = %+v, want none without a gap", rows)
	}
	m.Gaps = coverage.Gaps{Unreadable: []string{"a\n✓.kt"}, Unattributed: make([]string, gapNames+2), Modules: []string{"lib"}}
	rows := GapRows(m)
	var labels []string
	for _, row := range rows {
		labels = append(labels, row.Label)
		if row.Status != contract.StatusUnmeasured {
			t.Errorf("%s is %s, want unmeasured", row.Label, row.Status)
		}
	}
	if got, want := strings.Join(labels, " "), "coverage-unreadable(app) coverage-unattributed(app) coverage-unreported(app)"; got != want {
		t.Fatalf("labels = %s, want %s", got, want)
	}
	if strings.Contains(rows[0].Detail[0], "\n") {
		t.Errorf("a file name drew a line of its own: %q", rows[0].Detail[0])
	}
	if d := rows[1].Detail; len(d) != gapNames+1 || d[gapNames] != "and 2 more" {
		t.Errorf("detail = %q", d)
	}
}

func TestAGapOfAsManySitesAsARowNamesCountsNoRest(t *testing.T) {
	if d := gapDetail(make([]string, gapNames)); len(d) != gapNames {
		t.Errorf("detail = %q, want %d sites and nothing after them", d, gapNames)
	}
}

// One file the grammar cannot parse and one no source matches are two reasons
// for a report with no line, and the row blames the files, not the report.
func TestAComponentWhoseEveryReportedLineIsInAGapSaysSo(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "init", "--quiet", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	for name, content := range map[string]string{
		"B.kt": "package p\n\nfun b( = {\n",
		"report.xml": `<report name="r"><package name="p"><sourcefile name="B.kt"><line nr="3" ci="0"/></sourcefile>` +
			`<sourcefile name="Gen.kt"><line nr="1" ci="1"/></sourcefile></package></report>`,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := Measure(t.Context(), root, component.Component{Name: "app", Dir: ".", Runner: runner.GradleKotlin},
		runner.Invocation{CoverageReports: []string{"report.xml"}}, config.Default(), nil, true, nil, nil)
	if m.Measured() || len(m.Gaps.Unreadable) != 1 || len(m.Gaps.Unattributed) != 1 {
		t.Fatalf("measurement = %+v, want it unmeasured with one gap of each kind", m)
	}
	if !strings.Contains(m.Why, "in a file lydite could match and parse") {
		t.Errorf("Why = %q, want the unmatched and unparsed files blamed", m.Why)
	}
}

func TestAPatchRowNeverPassesOverAChangedFileInAGap(t *testing.T) {
	m := measured("app", runner.Kotlin, 1, 1)
	m.Hits = coverage.LineHits{"app/src/main/Seen.kt": {1: 1}}
	m.Gaps = coverage.Gaps{
		Unreadable:   []string{"app/src/main/Broken.kt"},
		Unattributed: []string{"p/Twin.kt: 2 files have that name and package: a, b"},
		// The silent module is the component's root, which holds reported
		// ones: only its own files are in the gap.
		Modules: []string{"app"},
		Silent:  []string{"app/lib/src/main/Silent.java", "app/lib/src/main/Silent.kt", "app/lib/src/test/java/SilentIT.java"},
	}
	changed := map[string][]int{}
	for _, file := range []string{"app/src/main/Seen.kt", "app/src/main/Broken.kt", "app/src/main/Twin.kt",
		"app/lib/src/main/Silent.kt", "app/lib/src/main/Silent.java", "app/lib/src/test/java/SilentIT.java", "app/src/main/Interface.kt",
		"app/samples/src/main/Twin.kt"} {
		changed[file] = []int{1}
	}
	skipped := Unmeasured(PatchFiles(t.TempDir(), m, changed, func(file string) bool {
		return strings.HasPrefix(file, "app/samples/")
	}))
	if got, want := strings.Join(skipped, " "), "app/lib/src/main/Silent.java app/lib/src/main/Silent.kt app/src/main/Broken.kt app/src/main/Twin.kt"; got != want {
		t.Fatalf("unmeasured = %s, want %s", got, want)
	}
	for _, row := range []ui.Row{{}, PatchRow("patch(app)", 1, 1, lines(1, 1), 0)} {
		if got := PatchGapRow("patch(app)", row, skipped); got.Status != contract.StatusUnmeasured || got.Label != "patch(app)" {
			t.Errorf("row = %+v, want unmeasured", got)
		}
	}
	failed := PatchGapRow("patch(app)", PatchRow("patch(app)", 0, 1, lines(1, 1), 0), skipped)
	if failed.Status != contract.StatusFail || len(failed.Detail) != len(skipped)+1 {
		t.Errorf("row = %+v, want the failure to stand and name what it left out", failed)
	}
}

// A report listing only what the tests loaded says nothing about a changed file
// it lacks, which is owed when it holds a function. A Rust report lists all the
// code of the crate, unless it lists no coverable line at all.
func TestAChangedFileNoTestLoadedIsOwedWhenItHoldsAFunction(t *testing.T) {
	root := t.TempDir()
	changed := map[string][]int{"gone.ts": {1}, "gone.rs": {1}}
	for file, src := range map[string]string{
		"new.ts":      "export function f() { return 1 }\n",
		"arrow.tsx":   "export const f = () => <p/>\n",
		"types.ts":    "export interface T { f(): void }\nexport declare function g(): void\n",
		"broken.ts":   "export function f( {{{\n",
		"new.test.ts": "function f() { return 1 }\n",
		"other.ts":    "export function f() { return 1 }\n",
		"new.rs":      "pub fn f() -> i32 { 1 }\n",
		"types.rs":    "pub struct T;\n",
		"other.rs":    "pub fn f() -> i32 { 1 }\n",
	} {
		if err := os.WriteFile(filepath.Join(root, file), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		changed[file] = []int{1}
	}
	elsewhere := func(file string) bool { return strings.HasPrefix(file, "other.") }
	const ownTypeScript = "arrow.tsx broken.ts gone.ts new.ts"
	for name, tc := range map[string]struct {
		lang runner.Lang
		hits coverage.LineHits
		want string
	}{
		"typescript, a file listed": {runner.TypeScript, coverage.LineHits{"old.ts": {1: 1}}, ownTypeScript},
		"typescript, none listed":   {runner.TypeScript, coverage.LineHits{}, ownTypeScript},
		"rust, a file listed":       {runner.Rust, coverage.LineHits{"old.rs": {1: 1}}, ""},
		"rust, none listed":         {runner.Rust, coverage.LineHits{}, "gone.rs new.rs"},
	} {
		m := measured("app", tc.lang, len(tc.hits), len(tc.hits))
		m.Dir, m.Hits = ".", tc.hits
		got := strings.Join(Unmeasured(PatchFiles(root, m, ScopeToComponent(changed, m), elsewhere)), " ")
		if got != tc.want {
			t.Errorf("%s: unmeasured = %q, want %q", name, got, tc.want)
		}
	}
}

// A Kotlin component is scored from the hits its Kover reports gave, and its
// row says so. One holding only Java has no function lydite can walk, which is
// a gap in the score and never a clean zero.
func TestAKotlinComponentIsScored(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "A.kt"), []byte("fun f(a: Boolean): Int = if (a) 1 else 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := measured("app", runner.Kotlin, 0, 1)
	m.Hits = coverage.LineHits{"A.kt": {1: 0}, "J.java": {1: 0}}
	m.CRAP, m.CRAPWhy = Score(root, m)
	row, _ := CRAPRow(m, nil, false)
	if want := "0 function(s) above 30, worst 6.0, 1 file(s) not walked"; row.Value != want {
		t.Errorf("value = %q, want %q", row.Value, want)
	}

	m.Hits = coverage.LineHits{"J.java": {1: 0}}
	m.CRAP, m.CRAPWhy = Score(root, m)
	row, _ = CRAPRow(m, nil, false)
	if row.Status != contract.StatusUnmeasured || !strings.Contains(row.Value, "could not be walked (1)") {
		t.Errorf("row = %+v, want it unmeasured and naming the file it could not walk", row)
	}
}

// Only a component that states no language is said to declare a raw command. One
// whose language lydite does not score is told that instead.
func TestAnUnscoredComponentIsToldWhy(t *testing.T) {
	for lang, want := range map[runner.Lang]string{
		"":           "declares a raw command",
		runner.Shell: "lydite does not score shell functions",
	} {
		row, _ := CRAPRow(measured("app", lang, 0, 1), nil, false)
		if row.Status != contract.StatusContext || !strings.Contains(row.Value, want) {
			t.Errorf("%q: row = %+v, want context saying %q", lang, row, want)
		}
	}
}
