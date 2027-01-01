package component

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lydite/lydite/internal/config"
	"lydite/lydite/internal/runner"
)

func TestParseFullDeclaration(t *testing.T) {
	f, err := Parse([]byte(`
components:
  - name: cli
    dir: cli
    runner: go-test
    args: ["-race", "./..."]
    watch: ["Makefile", "VERSION"]
    depends_on: [sdk]
    env:
      FOO: bar
    compose:
      file: ./docker/compose.yaml
      up: [db]
      wait: healthy
    setup: ["make migrate"]
    teardown: ["rm -rf ./data"]
    mutation: false
  - name: sdk
    dir: sdk
    runner: go-test
`), "components.yml")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cli := f.Components[0]
	if cli.Dir != "cli" || cli.Runner != runner.GoTest {
		t.Errorf("dir/runner = %q/%q", cli.Dir, cli.Runner)
	}
	if got := cli.Args; len(got) != 2 || got[0] != "-race" {
		t.Errorf("args = %v", got)
	}
	if cli.Env["FOO"] != "bar" {
		t.Errorf("env = %v", cli.Env)
	}
	if cli.Compose.Wait != WaitHealthy || cli.Compose.File != "./docker/compose.yaml" {
		t.Errorf("compose = %+v", cli.Compose)
	}
	if cli.MutationEnabled() {
		t.Error("mutation: false must disable mutation")
	}
	if !f.Components[1].MutationEnabled() {
		t.Error("mutation defaults to enabled — it is an opt-out")
	}
}

// A key lydite silently drops is a component configured differently from
// what its author wrote, with every run still reporting a result.
func TestParseRejectsUnknownKeys(t *testing.T) {
	_, err := Parse([]byte("components:\n  - name: a\n    dir: .\n    runner: go-test\n    language: go\n"), "components.yml")
	if err == nil || !strings.Contains(err.Error(), "language") {
		t.Fatalf("want an error naming the unknown key, got %v", err)
	}
}

// Lang is the runner's language, and a runner is its only source: a component
// with a runner cannot also declare one, so there is nothing for a second
// statement of it to disagree with.
func TestLangIsDerivedFromRunner(t *testing.T) {
	for name, want := range map[runner.Name]runner.Lang{
		runner.GoTest:              runner.Go,
		runner.CargoNextest:        runner.Rust,
		runner.CargoLLVMCovNextest: runner.Rust,
		runner.Vitest:              runner.TypeScript,
		runner.Jest:                runner.TypeScript,
	} {
		if got := (Component{Runner: name}).Lang(); got != want {
			t.Errorf("%s: lang = %q, want %q", name, got, want)
		}
	}
}

// A component states its language at most once: the runner states it where
// one exists, and lang states it beside a command or alone. Lang answers the
// suite's language and never reads a declared lang; ScanLang answers the
// scanned language and reads whichever statement there is.
func TestLangAndScanLangAcrossTheThreeShapes(t *testing.T) {
	f, err := Parse([]byte(`
components:
  - {name: tested, dir: cli, runner: go-test}
  - {name: made, dir: tool, command: [make, test], lang: go}
  - {name: bare-command, dir: tool, command: [make, test]}
  - {name: scripts, dir: scripts, lang: shell}
`), FileName)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for i, want := range []struct{ lang, scan runner.Lang }{
		{runner.Go, runner.Go},
		{"", runner.Go},
		{"", ""},
		{"", runner.Shell},
	} {
		c := f.Components[i]
		if got := c.Lang(); got != want.lang {
			t.Errorf("%s: Lang() = %q, want %q — a declared lang must not reach the suite's language", c.Name, got, want.lang)
		}
		if got := c.ScanLang(); got != want.scan {
			t.Errorf("%s: ScanLang() = %q, want %q", c.Name, got, want.scan)
		}
	}
}

// A lang lydite recognises as source but has no scanner or runner for is still
// declarable: the scan reports what it could not do, rather than the
// declaration being refused.
func TestLangNeedNotHaveARunner(t *testing.T) {
	for _, l := range []runner.Lang{runner.Go, runner.Rust, runner.TypeScript, runner.Python, runner.Shell, runner.Kotlin} {
		doc := "components:\n  - {name: a, dir: cli, lang: " + string(l) + "}\n"
		f, err := Parse([]byte(doc), FileName)
		if err != nil {
			t.Errorf("lang %q alone was refused: %v", l, err)
			continue
		}
		if got := f.Components[0].DeclaredLang; got != l {
			t.Errorf("lang %q parsed as %q", l, got)
		}
	}
}

// A component with no suite refuses every key that configures one: each is a
// declaration nothing reads, which is the ground an unknown key is refused on.
func TestNoSuiteComponentRefusesSuiteKeys(t *testing.T) {
	for _, tc := range []struct{ key, yaml string }{
		{"args", "args: [-race]"},
		{"watch", "watch: [Makefile]"},
		{"occupies", "occupies: [gen]"},
		{"depends_on", "depends_on: [other]"},
		{"compose", "compose: {up: [db]}"},
		{"setup", "setup: [make fixtures]"},
		{"teardown", "teardown: [make clean]"},
		{"mutation", "mutation: false"},
		{"api_surface", "api_surface: {}"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			doc := "components:\n  - {name: other, dir: cli, runner: go-test}\n  - {name: a, dir: scripts, lang: shell, " + tc.yaml + "}\n"
			_, err := Parse([]byte(doc), FileName)
			if err == nil {
				t.Fatalf("%s on a component with no suite was accepted", tc.key)
			}
			if want := tc.key + " configures a suite"; !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not contain %q", err, want)
			}
		})
	}
}

// A tree lydite is measuring reads a suite key on a no-suite component the way
// it reads an unknown key: the declaration can still be measured, and its
// author is not being addressed.
func TestLoadHistoricalToleratesSuiteKeysOnANoSuiteComponent(t *testing.T) {
	root := t.TempDir()
	write(t, root, FileName, "components:\n  - {name: a, dir: scripts, lang: shell, setup: [make fixtures]}\n")
	if err := os.MkdirAll(filepath.Join(root, "scripts"), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err == nil {
		t.Error("Load accepted setup on a component with no suite")
	}
	if _, err := LoadHistorical(root); err != nil {
		t.Errorf("LoadHistorical refused a measurable tree over a key nothing reads: %v", err)
	}
}

// A no-suite component may still declare env, because a declared environment
// reaches the scan's checks as well as a suite. And another component may name
// it in depends_on: a change to what a suite invokes is an invalidation edge
// whether or not the target has a suite of its own.
func TestNoSuiteComponentKeepsEnvAndCanBeDependedOn(t *testing.T) {
	f, err := Parse([]byte(`
components:
  - name: scripts
    dir: scripts
    lang: shell
    env:
      SHELLCHECK_OPTS: -x
  - name: cli
    dir: cli
    runner: go-test
    depends_on: [scripts]
`), FileName)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := f.Components[0].Env["SHELLCHECK_OPTS"]; got != "-x" {
		t.Errorf("env = %v", f.Components[0].Env)
	}
	if got := f.Components[1].DependsOn; len(got) != 1 || got[0] != "scripts" {
		t.Errorf("depends_on = %v", got)
	}
}

// A command component keeps every suite key it could declare before stating
// its language: lang adds scanning and takes nothing from the test side.
func TestCommandComponentWithLangKeepsItsSuiteKeys(t *testing.T) {
	f, err := Parse([]byte(`
components:
  - name: made
    dir: tool
    command: [make, test]
    lang: go
    setup: [make fixtures]
    watch: [Makefile]
`), FileName)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c := f.Components[0]; len(c.Setup) != 1 || len(c.Watch) != 1 || c.DeclaredLang != runner.Go {
		t.Errorf("component = %+v", c)
	}
}

// setup_before_scan with nothing to run, or no check to run before, is a
// declaration nothing reads.
func TestSetupBeforeScanNeedsASetupAndALanguage(t *testing.T) {
	doc := func(rest string) []byte {
		return []byte("components:\n  - {name: a, dir: app, setup_before_scan: true, " + rest + "}\n")
	}
	f, err := Parse(doc("runner: go-test, setup: [make gen]"), FileName)
	if err != nil || !f.Components[0].SetupBeforeScan {
		t.Fatalf("Parse = %+v, %v, want the setup kept for the scan", f, err)
	}
	f, err = Parse(doc("lang: rust, setup: [make gen], teardown: [make clean]"), FileName)
	if err != nil || len(f.Components[0].Setup) != 1 || len(f.Components[0].Teardown) != 1 {
		t.Fatalf("Parse = %+v, %v, want a component with no suite to prepare its scan", f, err)
	}
	_, err = Parse([]byte("components:\n  - {name: a, dir: app, lang: rust, setup: [make gen], teardown: [make clean]}\n"), FileName)
	if err == nil || !strings.Contains(err.Error(), "setup, teardown configures a suite") {
		t.Errorf("err = %v, want setup and teardown refused where neither a suite nor the scan runs them", err)
	}
	for rest, want := range map[string]string{
		"runner: go-test":                          "declares no setup",
		"command: [make, test], setup: [make gen]": "declares no language to scan",
	} {
		if _, err := Parse(doc(rest), FileName); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want it refused because the component %s", rest, err, want)
		}
	}
}

func TestParseRejects(t *testing.T) {
	for _, tc := range []struct {
		name, yaml, want string
	}{
		{
			name: "missing name",
			yaml: "components:\n  - dir: cli\n    runner: go-test\n",
			want: "name is required",
		},
		{
			name: "duplicate name",
			yaml: "components:\n  - {name: a, dir: cli, runner: go-test}\n  - {name: a, dir: cli, runner: go-test}\n",
			want: "duplicate name",
		},
		{
			// A comma splits the --component flag, so this component would
			// never run and two others would run twice.
			name: "a name holding a comma",
			yaml: "components:\n  - {name: \"a,b\", dir: cli, runner: go-test}\n",
			want: "may hold only",
		},
		{
			// A slash is refused by the artifact upload, failing a job the
			// composite action promises never to fail.
			name: "a name holding a slash",
			yaml: "components:\n  - {name: a/b, dir: cli, runner: go-test}\n",
			want: "may hold only",
		},
		{
			// A name is the directory a component's log is written into, and
			// this one resolves to the scan root.
			name: "a name that is a path segment",
			yaml: "components:\n  - {name: \"..\", dir: cli, runner: go-test}\n",
			want: "outside the report directory",
		},
		{
			name: "missing dir",
			yaml: "components:\n  - name: a\n    runner: go-test\n",
			want: "dir is required",
		},
		{
			name: "absolute dir",
			yaml: "components:\n  - {name: a, dir: /etc, runner: go-test}\n",
			want: "must be relative",
		},
		{
			name: "escaping dir",
			yaml: "components:\n  - {name: a, dir: ../elsewhere, runner: go-test}\n",
			want: "escapes the scan root",
		},
		{
			name: "no runner, no command and no lang",
			yaml: "components:\n  - {name: a, dir: cli}\n",
			want: "one of runner, command or lang is required",
		},
		{
			name: "lang beside a runner",
			yaml: "components:\n  - {name: a, dir: cli, runner: go-test, lang: go}\n",
			want: "lang and runner are mutually exclusive",
		},
		{
			name: "unknown lang",
			yaml: "components:\n  - {name: a, dir: cli, lang: cobol}\n",
			want: `unknown lang "cobol" (languages: go, kotlin, python, rust, shell, typescript)`,
		},
		{
			name: "unknown lang beside a command",
			yaml: "components:\n  - {name: a, dir: cli, command: [make, test], lang: cobol}\n",
			want: `unknown lang "cobol"`,
		},
		{
			name: "both runner and command",
			yaml: "components:\n  - {name: a, dir: cli, runner: go-test, command: [make, test]}\n",
			want: "mutually exclusive",
		},
		{
			name: "unknown runner",
			yaml: "components:\n  - {name: a, dir: cli, runner: go-check}\n",
			want: `unknown runner "go-check"`,
		},
		{
			name: "args alongside a command",
			yaml: "components:\n  - {name: a, dir: cli, command: [make, test], args: [-race]}\n",
			want: "args applies to a runner",
		},
		{
			name: "unknown wait",
			yaml: "components:\n  - {name: a, dir: cli, runner: go-test, compose: {wait: ready}}\n",
			want: "compose.wait must be",
		},
		{
			name: "dangling dependency",
			yaml: "components:\n  - {name: a, dir: cli, runner: go-test, depends_on: [ghost]}\n",
			want: "not a declared component",
		},
		{
			name: "self dependency",
			yaml: "components:\n  - {name: a, dir: cli, runner: go-test, depends_on: [a]}\n",
			want: "names itself",
		},
		{
			name: "dependency cycle",
			yaml: "components:\n  - {name: a, dir: cli, runner: go-test, depends_on: [b]}\n  - {name: b, dir: cli, runner: go-test, depends_on: [a]}\n",
			want: "cycle",
		},
		{
			name: "api_surface on a command component",
			yaml: "components:\n  - {name: a, dir: cli, command: [make, test], api_surface: {}}\n",
			want: "this component declares no language",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml), "components.yml")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want an error containing %q, got %v", tc.want, err)
			}
		})
	}
}

// api_surface is opt-in: absent, a component is not measured, and presence
// alone — an empty object — is what opts it in.
func TestAPISurfaceOptIn(t *testing.T) {
	f, err := Parse([]byte(`
components:
  - name: sdk
    dir: sdk
    runner: go-test
    api_surface: {}
  - name: cli
    dir: cli
    runner: go-test
`), "components.yml")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if f.Components[0].APISurface == nil {
		t.Error("api_surface: {} must set APISurface")
	}
	if f.Components[1].APISurface != nil {
		t.Error("an omitted api_surface must leave APISurface nil")
	}
}

// A Rust component opts in the same way a Go one does: the surface it
// carries is whatever cargo resolves from the component's own dir, so
// api_surface itself names nothing language-specific.
func TestAPISurfaceOptInRust(t *testing.T) {
	f, err := Parse([]byte(`
components:
  - name: sdk
    dir: sdk
    runner: cargo-nextest
    api_surface: {}
`), "components.yml")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if f.Components[0].APISurface == nil {
		t.Error("api_surface: {} must set APISurface on a Rust component")
	}
}

// A TypeScript component opts in the same way a Go or Rust one does: the
// surface it carries is whatever its own package.json names as an entry
// point, so api_surface itself names nothing language-specific.
func TestAPISurfaceOptInTypeScript(t *testing.T) {
	f, err := Parse([]byte(`
components:
  - name: sdk
    dir: sdk
    runner: vitest
    api_surface: {}
`), "components.yml")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if f.Components[0].APISurface == nil {
		t.Error("api_surface: {} must set APISurface on a TypeScript component")
	}
}

// occupies names further directories the component holds while it runs, and
// is optional: a component that says nothing occupies nothing beyond its own
// dir.
func TestOccupiesParsesAndIsOptional(t *testing.T) {
	f, err := Parse([]byte(`
components:
  - name: ui
    dir: packages/ui
    runner: vitest
    occupies: ["packages/tokens", "packages/tokens/dist"]
  - name: cli
    dir: cli
    runner: go-test
`), FileName)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := f.Components[0].Occupies; len(got) != 2 || got[0] != "packages/tokens" || got[1] != "packages/tokens/dist" {
		t.Errorf("occupies = %v", got)
	}
	if got := f.Components[1].Occupies; got != nil {
		t.Errorf("an omitted occupies must leave Occupies nil, got %v", got)
	}
}

// The scheduler compares occupied directories as strings, so the declaration
// is cleaned where it is read: three spellings of one directory are one lock,
// not three.
func TestOccupiesIsNormalised(t *testing.T) {
	f, err := Parse([]byte("components:\n  - {name: a, dir: web, runner: vitest, occupies: [\"./tokens/\", \"packages/ui/../gen\"]}\n"), FileName)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []string{"tokens", "packages/gen"}
	for i, w := range want {
		if got := f.Components[0].Occupies[i]; got != w {
			t.Errorf("occupies[%d] = %q, want %q", i, got, w)
		}
	}
}

// An occupied path is a directory lydite locks and a reviewer reads off the
// declaration, so the shapes that name nothing the repository contains are
// refused where they are written.
func TestOccupiesRejects(t *testing.T) {
	for _, tc := range []struct{ name, occupies, want string }{
		{"empty", `""`, "is empty"},
		{"absolute", `"/var/tmp"`, "must be relative to the scan root"},
		{"home", `"~/cache"`, "must be relative to the scan root"},
		{"escaping", `"../outside"`, "escapes the scan root"},
		{"escaping after cleaning", `"packages/../../outside"`, "escapes the scan root"},
		{"the parent alone", `".."`, "escapes the scan root"},
		{"declared twice", `"tokens", "tokens"`, "already occupied"},
		{"declared twice, spelled differently", `"tokens", "./tokens/"`, "already occupied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := "components:\n  - {name: a, dir: web, runner: vitest, occupies: [" + tc.occupies + "]}\n"
			_, err := Parse([]byte(doc), FileName)
			if err == nil {
				t.Fatalf("occupies [%s] was accepted", tc.occupies)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not name %q", err, tc.want)
			}
		})
	}
}

// Two components occupying one path is the whole point of the key: it is what
// makes the scheduler run them in sequence. Uniqueness across components is
// never enforced.
func TestTwoComponentsMayOccupyOnePath(t *testing.T) {
	f, err := Parse([]byte(`
components:
  - {name: ui, dir: packages/ui, runner: vitest, occupies: ["packages/tokens"]}
  - {name: storybook, dir: apps/storybook, runner: vitest, occupies: ["packages/tokens"]}
`), FileName)
	if err != nil {
		t.Fatalf("two components occupying one path were rejected: %v", err)
	}
	if f.Components[0].Occupies[0] != f.Components[1].Occupies[0] {
		t.Error("both components occupy the same path")
	}
}

// A component may occupy a directory its own setup builds, which on a cold
// checkout is not there yet — and a cold checkout is where the collision this
// key prevents actually happens, so requiring the path to exist would refuse
// the declaration on exactly the run that needs it.
func TestOccupiedPathNeedNotExist(t *testing.T) {
	root := t.TempDir()
	write(t, root, FileName, "components:\n  - {name: ui, dir: ui, runner: vitest, occupies: [\"packages/tokens/dist\"]}\n")
	if err := os.MkdirAll(filepath.Join(root, "ui"), 0o750); err != nil {
		t.Fatal(err)
	}
	f, err := Load(root)
	if err != nil {
		t.Fatalf("Load refused a directory the component's own setup creates: %v", err)
	}
	if len(f.Components) != 1 || len(f.Components[0].Occupies) != 1 {
		t.Fatalf("components = %+v", f.Components)
	}
}

// An error naming only "a cycle exists" leaves the reader to find it.
func TestCycleErrorNamesTheCycle(t *testing.T) {
	_, err := Parse([]byte("components:\n  - {name: a, dir: cli, runner: go-test, depends_on: [b]}\n  - {name: b, dir: cli, runner: go-test, depends_on: [a]}\n"), "components.yml")
	if err == nil || !strings.Contains(err.Error(), "a -> b -> a") {
		t.Fatalf("want the cycle named, got %v", err)
	}
}

// A repository that has declared nothing is a state lydite reports, not one
// it refuses to run in.
func TestLoadMissingFileIsNotAnError(t *testing.T) {
	f, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(f.Components) != 0 {
		t.Errorf("want no components, got %v", f.Components)
	}
}

func TestLoadReadsFromConfigDir(t *testing.T) {
	root := t.TempDir()
	write(t, root, FileName, "components:\n  - {name: cli, dir: cli, runner: go-test}\n")
	if err := os.MkdirAll(filepath.Join(root, "cli"), 0o750); err != nil {
		t.Fatal(err)
	}
	f, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(f.Components) != 1 || f.Components[0].Name != "cli" {
		t.Fatalf("components = %v", f.Components)
	}
}

// The declaration lives beside every other file that configures lydite.
func TestFileNameIsInsideTheConfigDir(t *testing.T) {
	if want := config.Dir + "/components.yml"; FileName != want {
		t.Errorf("FileName = %q, want %q", FileName, want)
	}
}

// A dir nobody checks is a component nothing runs: the code it covers is
// tested by nobody and the build stays green.
func TestLoadRejectsAMissingDir(t *testing.T) {
	root := t.TempDir()
	write(t, root, FileName, "components:\n  - {name: cli, dir: nowhere, runner: go-test}\n")
	_, err := Load(root)
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("want a missing-dir error, got %v", err)
	}
}

func TestLoadRejectsADirThatIsAFile(t *testing.T) {
	root := t.TempDir()
	write(t, root, FileName, "components:\n  - {name: cli, dir: file.txt, runner: go-test}\n")
	write(t, root, "file.txt", "")
	_, err := Load(root)
	if err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("want a not-a-directory error, got %v", err)
	}
}

// lydite writes inside a component's directory, so one that resolves outside
// the scan root is a write outside it.
func TestLoadRejectsADirThatEscapesThroughASymlink(t *testing.T) {
	for name, dir := range map[string]string{
		"direct": "out",
		// Lexically "out", though following "sub" first would reach a/out.
		"behind a dot-dot": "sub/../out",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			write(t, root, FileName, "components:\n  - {name: cli, dir: "+dir+", runner: go-test}\n")
			write(t, root, "a/b/file.txt", "")
			write(t, root, "a/out/file.txt", "")
			symlink(t, t.TempDir(), filepath.Join(root, "out"))
			symlink(t, filepath.Join("a", "b"), filepath.Join(root, "sub"))
			_, err := Load(root)
			if err == nil || !strings.Contains(err.Error(), "(cli)") || !strings.Contains(err.Error(), "escapes") {
				t.Fatalf("want an escaping-dir error naming the component, got %v", err)
			}
		})
	}
}

func TestLoadAcceptsARelativeSymlinkWithinTheTree(t *testing.T) {
	root := t.TempDir()
	write(t, root, FileName, "components:\n  - {name: cli, dir: link, runner: go-test}\n  - {name: top, dir: ., runner: go-test}\n")
	write(t, root, "real/file.txt", "")
	symlink(t, "real", filepath.Join(root, "link"))
	if _, err := Load(root); err != nil {
		t.Fatalf("Load: %v", err)
	}
}

// A scan root that cannot be opened leaves every dir unchecked, which is not a
// valid tree even when no component is declared.
func TestValidateTreeReportsARootItCannotOpen(t *testing.T) {
	if err := (File{}).validateTree(filepath.Join(t.TempDir(), "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("want the root's own open error, got %v", err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestSelect(t *testing.T) {
	f, err := Parse([]byte("components:\n  - {name: a, dir: cli, runner: go-test}\n  - {name: b, dir: cli, runner: go-test}\n"), "components.yml")
	if err != nil {
		t.Fatal(err)
	}
	all, err := f.Select(nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("Select(nil) = %v, %v", all, err)
	}
	// Declaration order, not the order the names were given, so a report
	// reads the same however the flags were typed.
	some, err := f.Select([]string{"b", "a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(some) != 2 || some[0].Name != "a" {
		t.Errorf("Select = %v, want declaration order", some)
	}
	if _, err := f.Select([]string{"ghost"}); err == nil {
		t.Error("selecting an undeclared component must be an error, not an empty run")
	}
}

func TestComposeDeclared(t *testing.T) {
	if (Compose{}).Declared() {
		t.Error("an empty compose block declares no services")
	}
	for _, c := range []Compose{{File: "compose.yaml"}, {Up: []string{"db"}}, {Wait: WaitNone}} {
		if !c.Declared() {
			t.Errorf("%+v declares services", c)
		}
	}
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// An exclude that lydite cannot parse is rejected where it is written, not
// treated as one that matches nothing. A pattern matching nothing leaves the
// file it was written for orphaned, and the author has already said what they
// meant.
func TestMalformedExcludeIsRejected(t *testing.T) {
	if _, err := Parse([]byte("excludes: [\"src/[unclosed\"]\n"), FileName); err == nil {
		t.Error("a malformed exclude glob must be rejected at load time")
	}
}

// An exclude naming something outside the scan root describes a file the
// repository does not contain, so nothing about it is reviewable from the
// declaration and no orphan it could clear exists.
func TestExcludeMustStayInsideTheScanRoot(t *testing.T) {
	for _, bad := range []string{"/etc/passwd", "../outside/**", "~/secrets", ""} {
		if _, err := Parse([]byte("excludes: [\""+bad+"\"]\n"), FileName); err == nil {
			t.Errorf("exclude %q must be rejected", bad)
		}
	}
}

func TestExcludesParse(t *testing.T) {
	f, err := Parse([]byte("components: []\nexcludes: [\"scripts/**\", \"tools/gen.go\"]\n"), FileName)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(f.Excludes) != 2 {
		t.Errorf("excludes = %v, want two", f.Excludes)
	}
}

// TestWatchPatternsAreValidated: a watch entry is the pattern deciding whether
// a component runs when a file outside its directory changes, so a malformed
// one must be refused rather than folded into "matches nothing". An exclude
// that covers nothing is fail-safe; a watch that covers nothing is a component
// that silently stops being invalidated by its own declared input.
func TestWatchPatternsAreValidated(t *testing.T) {
	for _, tc := range []struct{ name, watch, want string }{
		{"malformed", "docs/[openapi.json", "watch[0]"},
		{"empty", "", "is empty"},
		{"absolute", "/etc/passwd", "must be relative to the scan root"},
		{"escaping", "../outside/thing", "escapes the scan root"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := "components:\n  - name: a\n    dir: .\n    runner: go-test\n    watch: [\"" + tc.watch + "\"]\n"
			_, err := Parse([]byte(doc), FileName)
			if err == nil {
				t.Fatalf("watch %q was accepted; a pattern that cannot fire is a component that never runs", tc.watch)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not name %q", err, tc.want)
			}
		})
	}
}

func TestValidWatchPatternIsAccepted(t *testing.T) {
	doc := "components:\n  - name: a\n    dir: .\n    runner: go-test\n    watch: [\"Makefile\", \"docs/**\", \"**/VERSION\"]\n"
	if _, err := Parse([]byte(doc), FileName); err != nil {
		t.Errorf("valid watch patterns were rejected: %v", err)
	}
}

// A tree lydite is measuring, rather than being configured by, is read
// leniently on exactly one axis: an unknown key is ignored.
//
// The rejection exists to tell an author that what they wrote is not read, and
// the author of a historical tree is not being addressed and cannot act — while
// it is guaranteed to fire on the one tree it must not, the base tree of the
// pull request that retires the key. Every other check stays, because they are
// what makes the declaration runnable at all.
func TestLoadHistoricalIgnoresAnUnknownKeyAndNothingElse(t *testing.T) {
	write := func(t *testing.T, body string) string {
		t.Helper()
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "svc"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, filepath.FromSlash(FileName))), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(FileName)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return root
	}

	retired := "components:\n  - name: svc\n    dir: svc\n    runner: go-test\n    retired_key: yes\n"
	root := write(t, retired)
	if _, err := Load(root); err == nil {
		t.Error("Load accepted an unknown key — the rejection is what tells an author their declaration is stale")
	}
	f, err := LoadHistorical(root)
	if err != nil {
		t.Fatalf("LoadHistorical refused the tree it exists to read: %v", err)
	}
	if len(f.Components) != 1 || f.Components[0].Name != "svc" {
		t.Fatalf("components = %+v, want the declaration read", f.Components)
	}

	// The name charset is not enforced here, and that is the point. It is a
	// rule about what a later run carries through a flag, a job name and an
	// artifact name — not about whether this tree can be measured — and the
	// base tree of the pull request that renames an offending component still
	// carries the old name, so enforcing it would fail the one change that
	// fixes it.
	lenient, err := LoadHistorical(write(t, "components:\n  - {name: \"a,b\", dir: svc, runner: go-test}\n"))
	if err != nil {
		t.Errorf("LoadHistorical refused a name it cannot ask the author to change: %v", err)
	} else if len(lenient.Components) != 1 {
		t.Errorf("components = %+v, want the declaration read as written", lenient.Components)
	}

	// api_surface on a component that declares no language is Load's rejection
	// to make, not LoadHistorical's: the coverage baseline that calls
	// LoadHistorical never reads api_surface, and a base tree carrying it —
	// set before the component's runner changed, or before this repository's
	// own history — must still be measurable.
	unsupported := "components:\n  - {name: svc, dir: svc, command: [make, test], api_surface: {}}\n"
	if _, err := Load(write(t, unsupported)); err == nil {
		t.Error("Load accepted api_surface on a component that declares no language")
	}
	if _, err := LoadHistorical(write(t, unsupported)); err != nil {
		t.Errorf("LoadHistorical refused a historical tree over api_surface, which it never reads: %v", err)
	}

	// Everything that makes a declaration runnable is still checked, because
	// a tree that cannot be run cannot be measured either.
	for name, body := range map[string]string{
		"an unknown runner":             "components:\n  - name: svc\n    dir: svc\n    runner: not-a-runner\n",
		"a directory that is not there": "components:\n  - name: svc\n    dir: nope\n    runner: go-test\n",
		"a duplicate name":              "components:\n  - name: svc\n    dir: svc\n    runner: go-test\n  - name: svc\n    dir: svc\n    runner: go-test\n",
		"a dangling depends_on":         "components:\n  - name: svc\n    dir: svc\n    runner: go-test\n    depends_on: [ghost]\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := LoadHistorical(write(t, body)); err == nil {
				t.Errorf("LoadHistorical accepted %s", name)
			}
		})
	}
}

func TestGradleKeys(t *testing.T) {
	declare := func(runner, key string) error {
		_, err := Parse([]byte("components:\n  - name: a\n    dir: .\n    runner: "+runner+"\n    gradle:\n      "+key+"\n"), "c.yml")
		return err
	}
	f, err := Parse([]byte("components:\n  - name: a\n    dir: .\n    runner: gradle-kotlin\n    gradle:\n      test_tasks: [':app:test']\n      coverage_tasks: [k]\n      build_tasks: [b]\n      junit_reports: ['**/build/test-results/*/TEST-*.xml']\n      coverage_reports: [app/build/r.xml]\n"), "c.yml")
	if err != nil {
		t.Fatal(err)
	}
	if c := f.Components[0]; c.Lang() != runner.Kotlin || c.Gradle.TestTasks[0] != ":app:test" || c.Gradle.CoverageReports[0] != "app/build/r.xml" {
		t.Errorf("component = %+v", c)
	}
	for _, key := range []string{
		"junit_reports: [/tmp/a.xml]",
		"junit_reports: [../a.xml]",
		"coverage_reports: ['a/../../b.xml']",
		"coverage_reports: ['~/b.xml']",
		"coverage_reports: ['[']",
		"coverage_reports: ['']",
		"junit_reports: ['**/*.xml']",
		"coverage_reports: ['**/build']",
		"test_tasks: [--offline]",
		"build_tasks: ['']",
		"tasks: [test]",
	} {
		if err := declare("gradle-kotlin", key); err == nil {
			t.Errorf("%s was accepted", key)
		}
	}
	if err := declare("go-test", "test_tasks: [test]"); err == nil {
		t.Error("gradle keys beside another runner were accepted")
	}
}
