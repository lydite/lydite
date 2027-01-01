package scanstages

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/toolchain"
)

// The name and never the directory: unique names are enforced and unique
// directories are not, and a scan row and a test row about one component have
// to carry the same token.
func TestLabelledNamesTheComponent(t *testing.T) {
	got := labelled([]executil.Result{{Name: "gosec"}, {Name: "govulncheck"}}, "api", "services/api")
	if len(got) != 2 || got[0].Name != "gosec(api)" || got[1].Name != "govulncheck(api)" {
		t.Fatalf("labelled = %+v, want each result named for the component", got)
	}
}

// A component's checks report paths relative to the component, and every
// other producer names a file from the scan root: one file named from two
// roots is two claims, and only one of them can be anchored.
func TestAComponentSFindingsAreRebasedOntoTheScanRoot(t *testing.T) {
	got := labelled([]executil.Result{{
		Name:     "biome",
		Findings: []contract.Finding{{Gate: "biome", Path: "src/a.ts", Line: 3}},
	}}, "web", "source/web")
	if got[0].Findings[0].Path != "source/web/src/a.ts" {
		t.Errorf("the path was not rebased: %q", got[0].Findings[0].Path)
	}
	if got[0].Findings[0].Component != "web" {
		t.Errorf("the claim does not name its component: %q", got[0].Findings[0].Component)
	}
}

// A scanner runs inside its component and reports paths relative to there,
// while every other producer names a file from the scan root. One file named
// from two roots is two claims, and only one of them can be anchored.
func TestAScannersClaimIsRebasedOntoTheScanRoot(t *testing.T) {
	t.Parallel()
	got := labelled([]executil.Result{{
		Name: "biome",
		Findings: []contract.Finding{
			{Gate: "biome", Path: "src/app.ts", Line: 12, Site: "lint/security/noGlobalEval\x1feval(x)"},
		},
	}}, "web", "apps/web")

	if len(got) != 1 || len(got[0].Findings) != 1 {
		t.Fatalf("the claim did not survive labelling: %+v", got)
	}
	f := got[0].Findings[0]
	if f.Path != "apps/web/src/app.ts" {
		t.Errorf("path is %q, want it rebased onto the scan root", f.Path)
	}
	if f.Component != "web" {
		t.Errorf("component is %q, want web", f.Component)
	}
}

// Labelling copies rather than writing through the caller's slice, so a result
// handed to it is not altered underneath whoever still holds it.
func TestLabellingDoesNotAlterTheResultItWasGiven(t *testing.T) {
	t.Parallel()
	original := []executil.Result{{
		Name:     "biome",
		Findings: []contract.Finding{{Gate: "biome", Path: "src/app.ts", Line: 12}},
	}}
	_ = labelled(original, "web", "apps/web")

	if got := original[0].Findings[0].Path; got != "src/app.ts" {
		t.Errorf("the caller's own finding was rewritten to %q", got)
	}
	if original[0].Name != "biome" {
		t.Errorf("the caller's own result was renamed to %q", original[0].Name)
	}
}

// A check's located claims name the row that made them, which is what lets
// the standing comment tell the claims it keeps from the ones a thread
// carries.
func TestACheckSFindingsNameTheirRow(t *testing.T) {
	found := findingsOf([]executil.Result{{
		Name: "biome(cli)", Err: errors.New("failed"),
		Findings: []contract.Finding{{Gate: "biome", Component: "cli", Path: "a.ts", Line: 3,
			Message: "a finding", Site: "one", Anchor: contract.AnchorLine}},
	}})
	if len(found) != 1 {
		t.Fatalf("the check's claim went missing: %+v", found)
	}
	if found[0].Row != "biome(cli)" {
		t.Errorf("the claim does not name the row that made it: %q", found[0].Row)
	}
}

// A scanner's claim on a line the change touched is a review thread on that
// line. Without an anchor every claim lydite makes about a repository's
// security lands in the standing comment, whatever the change did.
func TestAScanSClaimOnAChangedLineIsAnchoredToIt(t *testing.T) {
	changed := map[string][]int{"source/cli/a.go": {3, 4}}
	found := anchoredFindings(labelled([]executil.Result{{
		Name: "gosec", Err: errors.New("failed"),
		Findings: []contract.Finding{
			{Gate: "gosec", Path: "a.go", Line: 3, Message: "on a changed line", Site: "one"},
			{Gate: "gosec", Path: "a.go", Line: 40, Message: "elsewhere in a changed file", Site: "two"},
			{Gate: "gosec", Path: "b.go", Line: 1, Message: "in a file the change never touched", Site: "three"},
		},
	}}, "cli", "source/cli"), changed)

	got := map[string]contract.Anchor{}
	for _, f := range found {
		got[f.Message] = f.Anchor
	}
	want := map[string]contract.Anchor{
		"on a changed line":                  contract.AnchorLine,
		"elsewhere in a changed file":        contract.AnchorFile,
		"in a file the change never touched": contract.AnchorNowhere,
	}
	for message, wantAnchor := range want {
		if got[message] != wantAnchor {
			t.Errorf("%q anchored %q, want %q", message, got[message], wantAnchor)
		}
	}
}

// A scan with no --diff-base reaches no change at all, so every claim it makes
// belongs in the standing comment rather than on a line of somebody's pull
// request. It is the shape `lydite-baseline.yml` runs on main.
func TestAScanOverAWholeRepositoryAnchorsNothing(t *testing.T) {
	found := anchoredFindings([]executil.Result{{
		Name: "gosec(cli)", Err: errors.New("failed"),
		Findings: []contract.Finding{{Gate: "gosec", Path: "a.go", Line: 3, Message: "a claim", Site: "one"}},
	}}, nil)
	if len(found) != 1 {
		t.Fatalf("the check's claim went missing: %+v", found)
	}
	for _, f := range found {
		if f.Anchor != contract.AnchorNowhere {
			t.Errorf("anchor = %q, want the claim unanchorable", f.Anchor)
		}
	}
}

// A crash is named by the gate its findings carry and the component they are
// bucketed under — never by the row's label, which is prose — and only for a
// result that says it crashed: a failing one that parsed is what found
// something.
func TestCrashesOfNamesTheBareGateAndTheComponent(t *testing.T) {
	results := []executil.Result{
		{Name: "gosec", Crashed: true, Err: errors.New("did not compile")},
		{Name: "govulncheck", Err: errors.New("exit status 3")},
	}
	got := crashesOf(results, "api")
	want := []contract.Crash{{Gate: "gosec", Component: "api"}}
	if !slices.Equal(got, want) {
		t.Errorf("crashes = %+v, want %+v", got, want)
	}
	if root := crashesOf([]executil.Result{{Name: "gitleaks", Crashed: true}}, ""); !slices.Equal(root, []contract.Crash{{Gate: "gitleaks"}}) {
		t.Errorf("root crashes = %+v, want gitleaks naming no component", root)
	}
}

// The names reported are the ones the child actually reads, so the two cases
// where the composition disagrees with the declaration are pinned here: a
// declared PATH is folded into lydite's own entry rather than set, and a key
// the resolved toolchain also sets is cancelled by composing last. A component
// that composed nothing says nothing at all — a warning for every component is
// a warning nobody reads.
func TestDeclaredEnvNamesWhatWasComposed(t *testing.T) {
	cases := []struct {
		name     string
		c        component.Component
		composed []string
		want     []string
	}{
		{
			name:     "no declaration at all",
			c:        component.Component{Name: "cli"},
			composed: []string{"PATH=/usr/bin"},
		},
		{
			name:     "an empty declaration is no declaration",
			c:        component.Component{Name: "cli", Env: map[string]string{}},
			composed: []string{"PATH=/usr/bin"},
		},
		{
			name:     "a declared variable is named",
			c:        component.Component{Name: "cli", Env: map[string]string{"SQLX_OFFLINE": "true", "CGO_ENABLED": "0"}},
			composed: []string{"CGO_ENABLED=0", "SQLX_OFFLINE=true"},
			want:     []string{"CGO_ENABLED", "SQLX_OFFLINE"},
		},
		{
			name:     "an empty value is still a declaration",
			c:        component.Component{Name: "cli", Env: map[string]string{"SQLX_OFFLINE": ""}},
			composed: []string{"SQLX_OFFLINE="},
			want:     []string{"SQLX_OFFLINE"},
		},
		{
			name:     "a declared PATH is the extension it is",
			c:        component.Component{Name: "cli", Env: map[string]string{"PATH": "ci-bin"}},
			composed: []string{"PATH=/usr/bin" + string(os.PathListSeparator) + "ci-bin"},
			want:     []string{"PATH (appended after lydite's own)"},
		},
		{
			name:     "a key the toolchain composes last never reached the check",
			c:        component.Component{Name: "cli", Env: map[string]string{"GOTOOLCHAIN": "auto"}},
			composed: []string{"GOTOOLCHAIN=auto", "GOTOOLCHAIN=local"},
			want:     []string{"GOTOOLCHAIN (overridden by the resolved toolchain)"},
		},
		{
			name:     "a known steering variable is marked",
			c:        component.Component{Name: "cli", Env: map[string]string{"GOVULNDB": "https://db.example"}},
			composed: []string{"GOVULNDB=https://db.example"},
			want:     []string{"GOVULNDB (steers a check)"},
		},
		{
			name:     "an ordinary variable that merely resembles a steering name is not marked",
			c:        component.Component{Name: "cli", Env: map[string]string{"GOFLAG": "not-a-steering-name"}},
			composed: []string{"GOFLAG=not-a-steering-name"},
			want:     []string{"GOFLAG"},
		},
		{
			name:     "a steering variable the toolchain overrides carries both marks",
			c:        component.Component{Name: "cli", Env: map[string]string{"GOFLAGS": "-tags x"}},
			composed: []string{"GOFLAGS=-tags x", "GOFLAGS=-tags y"},
			want:     []string{"GOFLAGS (steers a check, overridden by the resolved toolchain)"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dirs, vars := testEnvironment{}.Declared(tc.c)
			if got := declaredEnvNames(dirs, vars, tc.composed); !slices.Equal(got, tc.want) {
				t.Errorf("declaredEnvNames = %q, want %q", got, tc.want)
			}
			var buf bytes.Buffer
			warnDeclaredEnv(&buf, tc.c.Name, dirs, vars, tc.composed)
			if (buf.Len() == 0) != (len(tc.want) == 0) {
				t.Errorf("warnDeclaredEnv wrote %q for %d composed name(s)", buf.String(), len(tc.want))
			}
		})
	}
}

// Names, never values. A declared value is arbitrary text the repository
// controls, and this line goes to a CI log that is world-readable on a public
// repository — so the value of a variable, and the directories of a declared
// PATH, must never appear however the names are assembled.
func TestDeclaredEnvValuesNeverReachTheWarning(t *testing.T) {
	const secret = "ghp_examplesecretvaluenobodyshouldsee"
	c := component.Component{Name: "cli", Env: map[string]string{
		"NPM_TOKEN":    secret,
		"DATABASE_URL": "postgres://user:" + secret + "@db/app",
		"PATH":         "/opt/" + secret + "/bin",
	}}
	dirs, vars := testEnvironment{}.Declared(c)
	var buf bytes.Buffer
	warnDeclaredEnv(&buf, c.Name, dirs, vars, testEnvironment{}.Compose(&toolchain.Env{}, c))
	if strings.Contains(buf.String(), secret) {
		t.Fatalf("a declared value reached the warning:\n%s", buf.String())
	}
	for _, want := range []string{"NPM_TOKEN", "DATABASE_URL", "PATH (appended after lydite's own)"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("warning is missing %q:\n%s", want, buf.String())
		}
	}
}

// Only a language a check is written for is ever handed one. Any other planned
// for scanning is refused before a single check runs, so a plan that names a
// language nothing checks cannot pass for a clean scan — nor leave some
// components' checks half-run ahead of the error.
func TestRunChecksRefusesALanguageItHasNoChecksFor(t *testing.T) {
	plan := []Planned{
		{Component: component.Component{Name: "cli", Env: map[string]string{"LYDITE_MARK": "1"}}, Lang: runner.Go,
			Disposition: Scan, Dir: t.TempDir(), Env: executil.Env{Check: []string{"LYDITE_MARK=1"}}},
		{Component: component.Component{Name: "tools"}, Lang: runner.Python, Disposition: Scan, Dir: t.TempDir()},
	}
	var diagnostics bytes.Buffer
	_, err := RunChecks(context.Background(), RunChecksIn{Plan: plan, Environment: testEnvironment{}, Diagnostics: &diagnostics})
	if err == nil {
		t.Fatal("RunChecks accepted a planned language it has no checks for")
	}
	if !strings.Contains(err.Error(), "tools") || !strings.Contains(err.Error(), string(runner.Python)) {
		t.Errorf("error = %v, want the component and its language named", err)
	}
	if diagnostics.Len() != 0 {
		t.Errorf("diagnostics = %q, want nothing: the refusal comes before any component's checks", diagnostics.String())
	}
	for _, lang := range []runner.Lang{runner.Go, runner.Rust, runner.TypeScript, runner.Kotlin, runner.Shell} {
		if _, err := advisoriesFor(lang, nil); err != nil {
			t.Errorf("advisoriesFor(%s): %v, want every language with a scanner handled", lang, err)
		}
		if _, err := checksFor(lang, nil); err != nil {
			t.Errorf("checksFor(%s): %v, want every language with a scanner handled", lang, err)
		}
	}
}

// Under DependenciesOnly each language runs its advisory check and nothing
// else, and one that cannot be installed is that component's crashed result:
// the cancelled context and the empty home leave no tool to run and no way to
// fetch one.
func TestDependenciesOnlyRunsEachLanguagesAdvisoryCheckAlone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", home)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	want := map[runner.Lang][]string{
		runner.Go:         {"govulncheck(c)"},
		runner.Rust:       {"cargo-audit(c)"},
		runner.TypeScript: nil,
		runner.Shell:      nil,
	}
	for lang, rows := range want {
		plan := []Planned{{Component: component.Component{Name: "c"}, Lang: lang, Disposition: Scan, Dir: t.TempDir()}}
		out, err := RunChecks(ctx, RunChecksIn{Plan: plan, Environment: testEnvironment{}, DependenciesOnly: true, Diagnostics: io.Discard})
		if err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		var got []string
		for _, r := range out.Checks[0].Results {
			got = append(got, r.Name)
			if r.Ok() || !r.Crashed || r.Detail == "" {
				t.Errorf("%s = %+v, want a crash saying why nothing was installed", r.Name, r)
			}
		}
		if !slices.Equal(got, rows) {
			t.Errorf("%s ran %q, want %q", lang, got, rows)
		}
	}
	if _, err := advisoriesFor(runner.Python, nil); err == nil {
		t.Error("a language with no checks was handed an advisory check")
	}
}

// An entry nothing checks answers the zero value at its own index, so the
// caller walking the plan never pairs one component with another's checks.
func TestRunChecksAnswersEveryEntryThatIsNotAScanWithNothing(t *testing.T) {
	plan := []Planned{
		{Component: component.Component{Name: "legacy"}, Disposition: Unscanned},
		{Component: component.Component{Name: "scripts", Env: map[string]string{"LYDITE_MARK": "1"}}, Lang: runner.Shell, Disposition: Disabled},
		{Component: component.Component{Name: "api-integration"}, Lang: runner.Go, Disposition: Duplicate, DuplicateOf: "api"},
	}
	var diagnostics bytes.Buffer
	out, err := RunChecks(context.Background(), RunChecksIn{Plan: plan, Environment: testEnvironment{}, Diagnostics: &diagnostics})
	if err != nil {
		t.Fatalf("RunChecks: %v", err)
	}
	if len(out.Checks) != len(plan) {
		t.Fatalf("checks = %d entries for a plan of %d, want one per entry", len(out.Checks), len(plan))
	}
	for i, c := range out.Checks {
		if c.Results != nil || c.Findings != nil || c.Crashes != nil {
			t.Errorf("entry %d (%s) = %+v, want nothing for an entry nothing checks", i, plan[i].Component.Name, c)
		}
	}
	if diagnostics.Len() != 0 {
		t.Errorf("diagnostics = %q, want no warning for a component whose checks never run", diagnostics.String())
	}
}

// goModule writes a dependency-free Go module under root/rel.
func goModule(t *testing.T, root, rel string) string {
	t.Helper()
	write(t, root, rel+"/go.mod", "module "+filepath.Base(rel)+"\n\ngo 1.26\n")
	write(t, root, rel+"/main.go", "package main\n\nfunc main() {}\n")
	return filepath.Join(root, filepath.FromSlash(rel))
}

// The declared-environment warning reaches the diagnostics writer before that
// component's checks stream a byte, and each component's checks land at that
// component's own index, whatever sits between them in the plan.
//
// The scanners stream through executil's process-wide target, pointed here at
// the same buffer as the diagnostics, so the one buffer holds both in the
// order they happened. This test runs the real Go scanners, and
// does not run in parallel with anything that streams.
func TestRunChecksWarnsBeforeEachComponentsChecksAndAnswersAtItsIndex(t *testing.T) {
	root := t.TempDir()
	aDir := goModule(t, root, "a")
	bDir := goModule(t, root, "b")
	a := component.Component{Name: "a", Dir: "a", Runner: runner.GoTest, Env: map[string]string{"LYDITE_A": "secretvalue-a"}}
	b := component.Component{Name: "b", Dir: "b", Runner: runner.GoTest, Env: map[string]string{"LYDITE_B": "secretvalue-b"}}
	plan := []Planned{
		{Component: a, Lang: runner.Go, Disposition: Scan, Dir: aDir,
			Env: executil.Env{Check: testEnvironment{}.Compose(nil, a)}, ToolchainKey: (*toolchain.Env)(nil).Key()},
		{Component: component.Component{Name: "legacy", Dir: "legacy"}, Disposition: Unscanned},
		{Component: b, Lang: runner.Go, Disposition: Scan, Dir: bDir,
			Env: executil.Env{Check: testEnvironment{}.Compose(nil, b)}, ToolchainKey: (*toolchain.Env)(nil).Key()},
		{Component: component.Component{Name: "a-again", Dir: "a"}, Lang: runner.Go, Disposition: Duplicate, DuplicateOf: "a"},
	}

	var stream bytes.Buffer
	executil.StreamTo(&stream)
	t.Cleanup(func() { executil.StreamTo(os.Stdout) })

	out, err := RunChecks(context.Background(), RunChecksIn{Plan: plan, Environment: testEnvironment{}, Diagnostics: &stream})
	if err != nil {
		t.Fatalf("RunChecks: %v", err)
	}

	text := stream.String()
	warnA := "warning: a's checks are composed with the environment " + component.FileName + " declares: LYDITE_A"
	warnB := "warning: b's checks are composed with the environment " + component.FileName + " declares: LYDITE_B"
	if !strings.HasPrefix(text, warnA) {
		t.Fatalf("stream begins %q, want a's warning ahead of anything its checks printed", firstLine(text))
	}
	endA := strings.Index(text, "\n") + 1
	atB := strings.Index(text, warnB)
	if atB < 0 {
		t.Fatalf("stream carries no warning for b:\n%s", text)
	}
	if strings.TrimSpace(text[endA:atB]) == "" {
		t.Errorf("nothing streamed between a's warning and b's, want a's checks to have run there:\n%s", text)
	}
	endB := atB + strings.Index(text[atB:], "\n") + 1
	if strings.TrimSpace(text[endB:]) == "" {
		t.Errorf("nothing streamed after b's warning, want b's checks to have run after it:\n%s", text)
	}
	if strings.Contains(text, "secretvalue") {
		t.Errorf("a declared value reached the stream:\n%s", text)
	}

	if len(out.Checks) != len(plan) {
		t.Fatalf("checks = %d entries for a plan of %d, want one per entry", len(out.Checks), len(plan))
	}
	for i, want := range [][]string{
		{"golangci-lint(a)", "gosec(a)", "govulncheck(a)"},
		nil,
		{"golangci-lint(b)", "gosec(b)", "govulncheck(b)"},
		nil,
	} {
		var names []string
		for _, r := range out.Checks[i].Results {
			names = append(names, r.Name)
		}
		if !slices.Equal(names, want) {
			t.Errorf("entry %d (%s) ran %v, want %v", i, plan[i].Component.Name, names, want)
		}
	}
}

// An entry covered for every check but the lint runs golangci-lint alone. This
// runs the real linter.
func TestACoveredComponentRunsTheLintAlone(t *testing.T) {
	c := component.Component{Name: "e2e", Dir: "cli", Runner: runner.GoTest}
	plan := []Planned{{Component: c, Lang: runner.Go, Disposition: Scan, CoveredBy: "unit", Tags: []string{"e2e"},
		Dir: goModule(t, t.TempDir(), c.Dir), Env: executil.Env{Check: testEnvironment{}.Compose(nil, c)},
		ToolchainKey: (*toolchain.Env)(nil).Key()}}

	out, err := RunChecks(context.Background(), RunChecksIn{Plan: plan, Environment: testEnvironment{}, Diagnostics: io.Discard})
	if err != nil {
		t.Fatalf("RunChecks: %v", err)
	}
	var names []string
	for _, r := range out.Checks[0].Results {
		names = append(names, r.Name)
	}
	if want := []string{"golangci-lint(e2e)"}; !slices.Equal(names, want) {
		t.Errorf("ran %v, want %v", names, want)
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// A setup is the change's own code, so a component that runs none is answered
// before the first one starts, wherever the plan declares it: here the setup
// breaks the other component's source. Each answer stays at its own index.
// This runs the real Go scanners, as the test above does.
func TestAComponentWithoutASetupIsAnsweredBeforeAnySetupRuns(t *testing.T) {
	root := t.TempDir()
	prepared := component.Component{
		Name: "prepared", Dir: "prepared", Runner: runner.GoTest, SetupBeforeScan: true,
		Setup: []string{"echo broken > ../plain/main.go"},
	}
	plain := component.Component{Name: "plain", Dir: "plain", Runner: runner.GoTest}
	var plan []Planned
	for _, c := range []component.Component{prepared, plain} {
		plan = append(plan, Planned{Component: c, Lang: runner.Go, Disposition: Scan, Dir: goModule(t, root, c.Dir),
			Env: executil.Env{Check: testEnvironment{}.Compose(nil, c)}, ToolchainKey: (*toolchain.Env)(nil).Key()})
	}

	out, err := RunChecks(context.Background(), RunChecksIn{Plan: plan, Environment: testEnvironment{}, Diagnostics: io.Discard})
	if err != nil {
		t.Fatalf("RunChecks: %v", err)
	}
	for i, p := range plan {
		var got []string
		for _, r := range out.Checks[i].Results {
			got = append(got, fmt.Sprint(r.Name, " ", r.Ok()))
		}
		name := p.Component.Name
		if want := []string{"golangci-lint(" + name + ") true", "gosec(" + name + ") true", "govulncheck(" + name + ") true"}; !slices.Equal(got, want) {
			t.Errorf("entry %d (%s) = %q, want %q", i, name, got, want)
		}
	}
	if data, err := os.ReadFile(filepath.Join(root, "plain", "main.go")); err != nil || string(data) != "broken\n" {
		t.Errorf("plain/main.go = %q, %v, want what the setup wrote", data, err)
	}
}

// A dependencies-only scan runs no setup, so nothing is held back for one and
// the plan's order is the stream's.
func TestDependenciesOnlyReachesComponentsInPlanOrderWhateverTheirSetup(t *testing.T) {
	var plan []Planned
	for _, c := range []component.Component{
		{Name: "prepared", SetupBeforeScan: true, Setup: []string{"true"}, Env: map[string]string{"A": "1"}},
		{Name: "plain", Env: map[string]string{"A": "1"}},
	} {
		plan = append(plan, Planned{Component: c, Lang: runner.TypeScript, Disposition: Scan})
	}
	var stream bytes.Buffer
	if _, err := RunChecks(context.Background(), RunChecksIn{Plan: plan, Environment: testEnvironment{}, DependenciesOnly: true, Diagnostics: &stream}); err != nil {
		t.Fatalf("RunChecks: %v", err)
	}
	first, second, _ := strings.Cut(stream.String(), "\n")
	if !strings.HasPrefix(first, "warning: prepared's checks") || !strings.HasPrefix(second, "warning: plain's checks") {
		t.Errorf("stream = %q, want prepared and then plain", stream.String())
	}
}

// scanWithSetup checks one component with a check that records whether setup's
// output was there when it ran, and answers one passing result. stream is what
// reached the diagnostics writer.
func scanWithSetup(t *testing.T, c component.Component, dir string, dependenciesOnly bool) (got Checked, sawSetup bool, stream string) {
	t.Helper()
	var buf bytes.Buffer
	check := func(_ context.Context, p Planned) []executil.Result {
		_, err := os.Stat(filepath.Join(p.Dir, "setup.out"))
		sawSetup = err == nil
		return []executil.Result{{Name: "check"}}
	}
	got = checkComponent(context.Background(), RunChecksIn{DependenciesOnly: dependenciesOnly, Environment: testEnvironment{}, Diagnostics: &buf},
		Planned{Component: c, Dir: dir, Env: executil.Env{Check: testEnvironment{}.Compose(nil, c)}}, check)
	return got, sawSetup, buf.String()
}

// Setup runs only for a component asking for it, and never in the scan whose
// answer exempts a change: that one runs no command the change controls.
func TestSetupRunsBeforeTheChecksOnlyWhereAskedForAndNeverForTheEvidenceScan(t *testing.T) {
	for _, tc := range []struct{ asked, dependenciesOnly, want bool }{
		{false, false, false}, {true, false, true}, {true, true, false},
	} {
		dir := t.TempDir()
		got, sawSetup, stream := scanWithSetup(t, component.Component{
			Name: "web", Dir: "web", Env: map[string]string{"LYDITE_MARK": "declared"}, SetupBeforeScan: tc.asked,
			Setup: []string{`printf %s "$LYDITE_MARK" > setup.out`}, Teardown: []string{"mv setup.out teardown.out"},
		}, dir, tc.dependenciesOnly)
		if len(got.Results) != 1 || got.Results[0].Name != "check(web)" {
			t.Errorf("%+v: results = %+v, want the check alone and no row for commands that succeeded", tc, got.Results)
		}
		if sawSetup != tc.want {
			t.Errorf("%+v: the check found setup's output: %v", tc, sawSetup)
		}
		// Moved there by teardown, and holding what the declared environment
		// gave setup.
		data, err := os.ReadFile(filepath.Join(dir, "teardown.out"))
		if ran := err == nil; ran != tc.want || (tc.want && string(data) != "declared") {
			t.Errorf("%+v: teardown.out = %q, %v", tc, data, err)
		}
		if named := strings.Contains(stream, "web: running setup for its checks"); named != tc.want {
			t.Errorf("%+v: stream = %q", tc, stream)
		}
	}
}

func TestAFailedSetupFailsTheScanSaysWhyAndLeavesTheChecksRunning(t *testing.T) {
	dir := t.TempDir()
	got, _, stream := scanWithSetup(t, component.Component{
		Name: "web", Dir: "web", SetupBeforeScan: true,
		Setup: []string{"echo no such package; exit 3", "touch second"}, Teardown: []string{"touch torndown"},
	}, dir, false)
	if len(got.Results) != 2 || got.Results[0].Ok() || got.Results[0].Name != "setup(web)" || got.Results[1].Name != "check(web)" {
		t.Fatalf("results = %+v, want a failing setup(web) and then the check", got.Results)
	}
	if detail := got.Results[0].Detail; !strings.Contains(detail, "exit 3 failed in web: exit status 3\n") || !strings.Contains(detail, "\nno such package") {
		t.Errorf("detail = %q, want the command, its component and what it printed", detail)
	}
	if !strings.Contains(stream, "\nno such package\n") {
		t.Errorf("diagnostics = %q, want what the command printed", stream)
	}
	// The check keeps the row it answered, and its answer is not whole, having
	// read a tree that was not prepared. Setup is no gate, so it names no bucket.
	if !got.Results[1].Ok() || got.Results[1].Detail != "" {
		t.Errorf("check = %+v, want the passing result it answered", got.Results[1])
	}
	if want := []contract.Crash{{Gate: "check", Component: "web"}}; !slices.Equal(got.Crashes, want) {
		t.Errorf("crashes = %+v, want %+v", got.Crashes, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "second")); err == nil {
		t.Error("a command ran after the one that failed")
	}
	if _, err := os.Stat(filepath.Join(dir, "torndown")); err != nil {
		t.Error("teardown did not run after a failed setup")
	}
}

// A process setup leaves running is there until teardown stops it, and the
// stream says its output has to be redirected. This waits out executil's wait
// delay.
func TestASetupThatLeavesAProcessHoldingItsOutputIsNamedAndTheProcessLives(t *testing.T) {
	got, _, stream := scanWithSetup(t, component.Component{
		Name: "web", Dir: "web", SetupBeforeScan: true,
		Setup: []string{"sleep 30 & echo $! > pid"}, Teardown: []string{`kill "$(cat pid)"`},
	}, t.TempDir(), false)
	if len(got.Results) != 1 || got.Results[0].Name != "check(web)" || len(got.Crashes) != 0 {
		t.Errorf("results = %+v, crashes = %+v, want the check alone: setup succeeded and teardown found the process to stop", got.Results, got.Crashes)
	}
	if n := strings.Count(stream, "web: a setup command left a process holding its output"); n != 1 {
		t.Errorf("stream = %q, names the held output %d times, want once", stream, n)
	}
}

// Teardown runs after the checks have answered, so its failure takes nothing
// from what they said.
func TestAFailedTeardownFailsTheScanAndLeavesTheChecksWhole(t *testing.T) {
	got, _, _ := scanWithSetup(t, component.Component{
		Name: "web", Dir: "web", SetupBeforeScan: true, Setup: []string{"true"}, Teardown: []string{"exit 3"},
	}, t.TempDir(), false)
	if len(got.Results) != 2 || got.Results[0].Ok() || got.Results[0].Name != "teardown(web)" {
		t.Fatalf("results = %+v, want a failing teardown(web) and then the check", got.Results)
	}
	if len(got.Crashes) != 0 {
		t.Errorf("crashes = %+v, want none", got.Crashes)
	}
}

// A cancelled context starts no setup, so a component reached after it has
// nothing to tear down, while one whose setup ran is torn down all the same.
func TestTeardownRunsOnlyForAComponentSetUpBeforeTheScanWasCancelled(t *testing.T) {
	for _, before := range []bool{true, false} {
		dir := t.TempDir()
		c := component.Component{
			Name: "web", Dir: "web", SetupBeforeScan: true,
			Setup: []string{"touch setup.out"}, Teardown: []string{"touch torndown"},
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if before {
			cancel()
		}
		check := func(context.Context, Planned) []executil.Result {
			cancel()
			return nil
		}
		checkComponent(ctx, RunChecksIn{Environment: testEnvironment{}, Diagnostics: io.Discard},
			Planned{Component: c, Dir: dir, Env: executil.Env{Check: testEnvironment{}.Compose(nil, c)}}, check)
		if _, err := os.Stat(filepath.Join(dir, "torndown")); (err == nil) == before {
			t.Errorf("cancelled before the component: %v, teardown's marker: %v", before, err)
		}
	}
}

// Teardown undoes what setup made, so nothing of a cancelled setup still runs
// beside it: a process left writing would remake what teardown removed.
func TestTeardownAfterACancelledSetupStartsOnceWhatSetupStartedIsGone(t *testing.T) {
	if tty, err := os.Open("/dev/tty"); err == nil {
		_ = tty.Close()
		t.Skip("with a terminal, setup shares its group and is not killed whole")
	}
	if _, err := exec.LookPath("ps"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c := component.Component{
		Name: "web", Dir: "web", SetupBeforeScan: true,
		Setup:    []string{"sleep 30 & echo $! > pid.new; mv pid.new pid; wait"},
		Teardown: []string{`ps -o stat= -p "$(cat pid)" > stat; kill "$(cat pid)" 2>/dev/null; true`},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		defer cancel()
		for range 1000 {
			if _, err := os.Stat(filepath.Join(dir, "pid")); err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	check := func(context.Context, Planned) []executil.Result { return nil }
	checkComponent(ctx, RunChecksIn{Environment: testEnvironment{}, Diagnostics: io.Discard},
		Planned{Component: c, Dir: dir, Env: executil.Env{Check: testEnvironment{}.Compose(nil, c)}}, check)

	// ps says nothing about a process that is gone, and nothing where it was
	// given none to look for.
	pid, err := os.ReadFile(filepath.Join(dir, "pid"))
	if _, bad := strconv.Atoi(strings.TrimSpace(string(pid))); err != nil || bad != nil {
		t.Fatalf("pid = %q, %v, want the process setup started", pid, err)
	}
	// A killed process nothing has reaped yet is listed as a zombie.
	stat, err := os.ReadFile(filepath.Join(dir, "stat"))
	if state := strings.TrimSpace(string(stat)); err != nil || (state != "" && !strings.HasPrefix(state, "Z")) {
		t.Errorf("setup's process was in state %q as teardown ran, %v, want it gone", state, err)
	}
}
