package golang

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/fixture"
)

// golangciFixture is one of the pinned golangci-lint's real JSON reports, its
// absolute paths templated, written beside the tree it names.
func golangciFixture(t *testing.T, name string) (dir, report string) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	dir = fixture.Tree(t, "testdata/golangciprobe")
	report = filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(report, []byte(strings.ReplaceAll(string(data), "{{DIR}}", dir)), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, report
}

func TestGolangciReadsTheRealReport(t *testing.T) {
	dir, report := golangciFixture(t, "golangci-report.json")
	got := golangciResult(exited(t, 1), dir, report)
	if got.Crashed {
		t.Error("a failing run with a parsed report read as a crash")
	}
	if len(got.Findings) != 4 {
		t.Fatalf("got %d claims, want 4", len(got.Findings))
	}
	first, second := got.Findings[0], got.Findings[1]
	if first.Gate != "golangci-lint" || first.Rule != "errcheck" || first.Path != "main.go" || first.Line != 10 {
		t.Errorf("got %s %s at %s:%d, want golangci-lint errcheck at main.go:10", first.Gate, first.Rule, first.Path, first.Line)
	}
	// Both claims on the line are cut at the first one's column, so the second
	// carries none of the first one's text.
	want := "errcheck\x1fos.Remove"
	if first.Site != want || second.Site != want {
		t.Errorf("sites = %q and %q, want both %q", first.Site, second.Site, want)
	}
	if first.Ordinal != 0 || second.Ordinal != 1 {
		t.Errorf("ordinals = %d and %d, want 0 and 1", first.Ordinal, second.Ordinal)
	}
}

func TestGolangciSiteIsNeverEmptiedByTheColumn(t *testing.T) {
	dir := t.TempDir()
	issue := func(line, col int, text string) golangciIssue {
		i := golangciIssue{FromLinter: "dupl", SourceLines: []string{text}}
		i.Pos.Filename, i.Pos.Line, i.Pos.Column = filepath.Join(dir, "main.go"), line, col
		return i
	}
	got := golangciFindings(dir, golangciReport{Issues: []golangciIssue{
		issue(1, 0, "func a() {"),
		issue(2, 0, "func b() {"),
		issue(3, 0, "func c() {"),
		issue(4, 1, "var d = 1"),
		issue(5, 2, "\tos.Remove(e)"),
		issue(6, 6, "_ = f(g)"),
		issue(6, 0, "_ = f(g)"),
	}})
	want := []string{"func a() {", "func b() {", "func c() {", "var d = 1", "os.Remove(e)", "_ = f", "_ = f"}
	if len(got) != len(want) {
		t.Fatalf("got %d claims, want %d", len(got), len(want))
	}
	for i, f := range got {
		if f.Site != "dupl\x1f"+want[i] {
			t.Errorf("line %d: site = %q, want %q", f.Line, f.Site, "dupl\x1f"+want[i])
		}
	}
}

func TestGolangciPackageThatDidNotCompileIsACrash(t *testing.T) {
	dir, report := golangciFixture(t, "golangci-typecheck.json")
	for name, code := range map[string]int{"failing": 1, "clean": 0} {
		got := golangciResult(exited(t, code), dir, report)
		if !got.Crashed || got.Ok() {
			t.Errorf("%s exit: crashed %v, ok %v; want a crashed failure", name, got.Crashed, got.Ok())
		}
	}
}

func TestGolangciResultCrashesWhereItsClaimsAreIncomplete(t *testing.T) {
	for name, tc := range map[string]struct {
		report string
		code   int
	}{
		"no report":              {"", 3},
		"unparsable":             {"{", 0},
		"report states an error": {`{"Report":{"Error":"timeout"}}`, 0},
		"failed, named nothing":  {`{"Issues":[],"Report":{}}`, 5},
	} {
		path := filepath.Join(t.TempDir(), "report.json")
		if tc.report != "" {
			if err := os.WriteFile(path, []byte(tc.report), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		got := golangciResult(exited(t, tc.code), t.TempDir(), path)
		if !got.Crashed || got.Ok() {
			t.Errorf("%s: crashed %v, ok %v; want a crashed failure", name, got.Crashed, got.Ok())
		}
	}
}

func TestGolangciCleanRunPasses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(path, []byte(`{"Issues":[],"Report":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := golangciResult(exited(t, 0), t.TempDir(), path)
	if got.Crashed || !got.Ok() {
		t.Errorf("crashed %v, ok %v; want a pass", got.Crashed, got.Ok())
	}
}

func TestGolangciConfigIsTheNearestUpToTheScanRoot(t *testing.T) {
	outer := t.TempDir()
	root := filepath.Join(outer, "root")
	dir := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	write := func(path string) string {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write(filepath.Join(outer, ".golangci.yml"))
	if got := golangciConfig(dir, root); got != "" {
		t.Errorf("got %q, want none: a config above the scan root is not the repository's", got)
	}
	atRoot := write(filepath.Join(root, ".golangci.yml"))
	if got := golangciConfig(dir, root); got != atRoot {
		t.Errorf("got %q, want %q", got, atRoot)
	}
	write(filepath.Join(dir, ".golangci.yml"))
	nearest := write(filepath.Join(dir, ".golangci.toml"))
	if got := golangciConfig(dir, root); got != nearest {
		t.Errorf("got %q, want %q", got, nearest)
	}
}

func TestGolangciArgv(t *testing.T) {
	flags := []string{
		"--fix=false",
		"--new=false", "--new-from-rev=", "--new-from-patch=", "--new-from-merge-base=",
		"--max-issues-per-linter=0", "--max-same-issues=0", "--uniq-by-line=false",
		"--issues-exit-code=1",
		"--path-mode=abs", "--path-prefix=",
		"--allow-parallel-runners",
		"--output.json.path=out.json",
		"--output.text.path=stdout",
	}
	for name, tc := range map[string]struct {
		got, want []string
	}{
		"no config": {golangciArgv("", "out.json", nil), slices.Concat([]string{"run", "--no-config"}, flags)},
		"config and tags": {
			golangciArgv("/c.yml", "out.json", []string{"a", "b"}),
			slices.Concat([]string{"run", "--config", "/c.yml"}, flags, []string{"--build-tags=a,b"}),
		},
	} {
		if !slices.Equal(tc.got, tc.want) {
			t.Errorf("%s: argv = %q, want %q", name, tc.got, tc.want)
		}
	}
}

func TestGoflagsTagsReadsTheLastGOFLAGS(t *testing.T) {
	got := goflagsTags([]string{"GOFLAGS=-tags=old", "GOFLAGS=-mod=mod --tags=a,b"})
	if !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("got %q, want [a b]", got)
	}
}

// A command-line -tags replaces GOFLAGS', and the last -tags wins, so any other
// set lints files the suite never builds.
func TestLintTagsAreThoseTheSuiteIsBuiltWith(t *testing.T) {
	for name, tc := range map[string]struct {
		component []string
		goflags   string
		want      []string
	}{
		"test args over GOFLAGS": {[]string{"e2e"}, "-tags=slow", []string{"e2e"}},
		"GOFLAGS alone":          {nil, "-tags=a,b", []string{"a", "b"}},
		"test args state none":   {[]string{}, "-tags=slow", []string{}},
		"repeated in GOFLAGS":    {nil, "-tags=a -mod=mod -tags=b", []string{"b"}},
	} {
		if got := lintTags(tc.component, []string{"GOFLAGS=" + tc.goflags}); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

// golangci-lint reads GOFLAGS for itself, so an empty -tags in the test args
// holds only where the lint's own GOFLAGS says it too.
func TestLintEnvOverridesGOFLAGSTagsWhereTheSuiteStatesNone(t *testing.T) {
	check := []string{"A=1"}
	full := []string{"GOFLAGS=-mod=mod -tags=slow", "A=1"}
	want := []string{"A=1", "GOFLAGS=-mod=mod -tags=slow -tags="}
	if got := lintEnv([]string{}, check, full); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	for name, component := range map[string][]string{"no -tags": nil, "tags stated": {"e2e"}} {
		if got := lintEnv(component, check, full); !slices.Equal(got, check) {
			t.Errorf("%s: got %q, want %q", name, got, check)
		}
	}
}
