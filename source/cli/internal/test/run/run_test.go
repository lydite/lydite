package run

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/test/measure"
	"lydite/lydite/internal/toolchain"
	"lydite/lydite/internal/ui"
)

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

// goModule is a scan root holding one buildable Go module at mod/ with a
// passing test.
func goModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write(t, root, "mod/go.mod", "module fixture\n\ngo 1.26\n")
	write(t, root, "mod/fixture.go", "package fixture\n\n// Foo is what the fixture's test exercises.\nfunc Foo() int { return 1 }\n")
	write(t, root, "mod/fixture_test.go", "package fixture\n\nimport \"testing\"\n\nfunc TestFoo(t *testing.T) {\n\tif Foo() != 1 {\n\t\tt.Fatal(\"no\")\n\t}\n}\n")
	return root
}

// gitRepo writes the files and initialises a repository, for a gate that
// reads what the repository holds from git.
func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		write(t, root, rel, body)
	}
	for _, args := range [][]string{{"init", "--quiet"}, {"add", "-A"}} {
		gitIn(t, root, args...)
	}
	return root
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// commitChange writes one file, when rel names one, and commits whatever the
// tree holds.
func commitChange(t *testing.T, root, rel, body string) {
	t.Helper()
	if rel != "" {
		write(t, root, rel, body)
	}
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "--quiet", "--allow-empty", "-m", "change")
}

// openFile is the Output a command's opener gives a component: a log file under
// root's report directory, named relative to root. It is closed when the test
// ends.
func openFile(t *testing.T, root, name string) Output {
	t.Helper()
	dir := filepath.Join(root, runner.ReportDir, name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "test.log")
	f, err := os.Create(path) // #nosec G304 -- a log under the test's own temporary directory
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	rel, err := filepath.Rel(root, path)
	if err != nil {
		t.Fatal(err)
	}
	return Output{W: f, Rel: rel}
}

// nodeCommandComponent is a JavaScript package driven by a raw command: it
// names no language, and the package.json its directory holds is what says its
// dependencies are lydite's to install.
func nodeCommandComponent() component.Component {
	return component.Component{
		Name: "web", Dir: "web",
		Command: []string{"sh", "-c", "exit 0"},
	}
}

// A JavaScript suite run without its node_modules fails at import, naming the
// tests rather than the absent dependencies.
func TestAComponentWhoseInstallFailsDoesNotRunItsSuite(t *testing.T) {
	root := t.TempDir()
	write(t, root, "web/package.json", `{"name":"web"}`)
	// The install is the typescript.install override, so the row under test
	// is lydite's attribution of a failed install rather than any package
	// manager's behaviour — internal/nodedeps covers the detection.
	cfg := config.Default()
	cfg.TypeScript.Install = "exit 3"
	row, _ := runComponent(context.Background(), root, planFor(t, root, component.Component{
		Name: "web", Dir: "web", Runner: runner.Vitest,
	}), cfg, nil, false, nil)
	if row.Status != contract.StatusFail {
		t.Fatalf("status = %q, want a failure", row.Status)
	}
	if row.Value != "not prepared" {
		t.Errorf("value = %q, want the preparation named rather than the suite", row.Value)
	}
	if !strings.Contains(strings.Join(row.Detail, " "), config.FileName) {
		t.Errorf("detail = %v, want the override named as the way out", row.Detail)
	}
}

// A component that names a raw command over node dependencies fails the same
// way as one that names a runner: the label and detail installNote's silence
// would otherwise leave unreported come from the same Failure call either
// component's install goes through.
func TestACommandComponentWhoseInstallFailsDoesNotRunItsSuite(t *testing.T) {
	root := t.TempDir()
	write(t, root, "web/package.json", `{"name":"web"}`)
	cfg := config.Default()
	cfg.TypeScript.Install = "exit 3"
	row, _ := runComponent(context.Background(), root, planFor(t, root, nodeCommandComponent()), cfg, nil, false, nil)
	if row.Status != contract.StatusFail {
		t.Fatalf("status = %q, want a failure", row.Status)
	}
	if row.Value != "not prepared" {
		t.Errorf("value = %q, want the preparation named rather than the suite", row.Value)
	}
	if !strings.Contains(strings.Join(row.Detail, " "), config.FileName) {
		t.Errorf("detail = %v, want the override named as the way out", row.Detail)
	}
}

// provisionedPnpmVersion is the pnpm release the workspaces below pin, and the
// one pinnedPnpmOnly lays out as already provisioned.
const provisionedPnpmVersion = "12.4.1"

// pinnedPnpmOnly makes a machine with no pnpm of its own: PATH is a directory
// holding a stand-in node and sh and nothing else, and the user cache holds a
// finished pnpm install at the pin, so internal/toolchain provisions it
// without fetching anything. The stand-in pnpm appends one line per install
// to the file whose path is returned.
//
// The cache layout is internal/toolchain's own (its cacheRoot and
// managerCacheKey): a pnpm install is keyed on its version and platform.
func pinnedPnpmOnly(t *testing.T) (installs string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))

	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(sh, filepath.Join(bin, "sh")); err != nil {
		t.Fatal(err)
	}
	executable(t, filepath.Join(bin, "node"), "#!/bin/sh\nif [ \"$1\" = --version ]; then echo v22.0.0; exit 0; fi\nexit 1\n")
	t.Setenv("PATH", bin)

	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	installs = filepath.Join(t.TempDir(), "installs")
	pnpm := filepath.Join(cache, "lydite", "pnpm-exe-"+provisionedPnpmVersion+"-"+runtime.GOOS+"-"+runtime.GOARCH, "bin", "pnpm")
	executable(t, pnpm, "#!/bin/sh\n"+
		"if [ \"$1\" = --version ]; then echo "+provisionedPnpmVersion+"; exit 0; fi\n"+
		"echo \"$PWD $*\" >> '"+installs+"'\n")
	return installs
}

func executable(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	// #nosec G306 -- a stand-in executable, in a temp dir
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
}

// pinnedPnpmWorkspace is a pnpm workspace at root pinning
// provisionedPnpmVersion, whose root sits above every package in it.
func pinnedPnpmWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write(t, root, "package.json", `{"name":"root","private":true,"packageManager":"pnpm@`+provisionedPnpmVersion+`"}`)
	write(t, root, "pnpm-lock.yaml", "lockfileVersion: '9.0'\n")
	return root
}

// componentEnvs is what `lydite test` hands each component's run: the units
// its declarations imply, each provisioned.
func componentEnvs(t *testing.T, root string, cfg config.Config, components ...component.Component) toolchain.Envs {
	t.Helper()
	var log bytes.Buffer
	envs, err := EnsureToolchains(context.Background(), &log, root, cfg, ComponentUnits(root, components))
	if err != nil {
		t.Fatalf("EnsureToolchains: %v; log was %q", err, log.String())
	}
	return envs
}

// installLines is each install the stand-in pnpm recorded.
func installLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path) // #nosec G304 -- a file under the test's own temporary directory
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// A raw command inside a pnpm workspace installs through the pnpm the
// workspace pins, so on a machine with no pnpm of its own that install needs
// the provisioned one on the environment its preparation runs under. Without
// it the component fails "not prepared" before its command runs, naming a pnpm
// nothing on PATH supplies.
func TestACommandComponentInAPnpmWorkspaceInstallsWithTheProvisionedPnpm(t *testing.T) {
	installs := pinnedPnpmOnly(t)
	root := pinnedPnpmWorkspace(t)
	write(t, root, "packages/web/package.json", `{"name":"web"}`)
	c := component.Component{Name: "web", Dir: "packages/web", Command: []string{"sh", "-c", "exit 0"}}
	cfg := config.Default()

	envs := componentEnvs(t, root, cfg, c)
	row, _ := runComponent(context.Background(), root, planFor(t, root, c), cfg, envs.For(c.Name), false, nil)
	if row.Status != contract.StatusPass {
		t.Fatalf("row = %+v, want the command prepared under the provisioned pnpm and passing", row)
	}
	// The install's working directory as the shell reports it, which is the
	// temporary root with any symlink above it resolved.
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	got := installLines(t, installs)
	if len(got) != 1 || (got[0] != root+" install --frozen-lockfile" && got[0] != resolved+" install --frozen-lockfile") {
		t.Errorf("installs = %q, want one frozen install at the workspace root %q", got, root)
	}
}

// A command component and a runner component resolving one workspace root
// share its single install, so they must reach it under one environment: the
// same provisioned Node and pnpm. Differing environments would make whichever
// arrives second fail on the one the first installed under.
func TestACommandAndARunnerComponentShareOneWorkspaceInstall(t *testing.T) {
	installs := pinnedPnpmOnly(t)
	root := pinnedPnpmWorkspace(t)
	write(t, root, "packages/web/package.json", `{"name":"web"}`)
	write(t, root, "packages/ui/package.json", `{"name":"ui"}`)
	command := component.Component{Name: "web", Dir: "packages/web", Command: []string{"sh", "-c", "exit 0"}}
	vitest := component.Component{Name: "ui", Dir: "packages/ui", Runner: runner.Vitest}
	cfg := config.Default()
	envs := componentEnvs(t, root, cfg, command, vitest)

	var wg sync.WaitGroup
	rows := make([]ui.Row, 2)
	oks := make([]bool, 2)
	for i, c := range []component.Component{command, vitest} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			inv, err := invocationFor(c, runner.Plain, nil)
			if err != nil {
				t.Errorf("invocationFor(%s): %v", c.Name, err)
				return
			}
			dir := filepath.Join(root, filepath.FromSlash(c.Dir))
			rows[i], oks[i] = Prepare(context.Background(), inv, dir, root, TestLabel(c.Name), c, cfg, envs.For(c.Name), Output{W: io.Discard})
		}()
	}
	wg.Wait()
	for i, c := range []component.Component{command, vitest} {
		if !oks[i] {
			t.Errorf("%s: row = %+v, want it prepared from the shared install", c.Name, rows[i])
		}
	}
	if got := installLines(t, installs); len(got) != 1 {
		t.Errorf("installs = %q, want the workspace root installed exactly once", got)
	}
}

// The note is about the install, so a component nodedeps never installs takes
// none — including the JavaScript one whose workspace root resolves.
func TestNoInstallRowWhereThereIsNothingToSayAboutOne(t *testing.T) {
	root := t.TempDir()
	write(t, root, "pnpm-lock.yaml", "lockfileVersion: '9.0'\n")
	write(t, root, "packages/ui/package.json", `{"name":"ui"}`)
	if _, ok := installNote(root, component.Component{
		Name: "ui", Dir: "packages/ui", Runner: runner.Vitest,
	}, config.Default()); ok {
		t.Error("a component under a workspace root is installed from it, so there is nothing to report")
	}
	if _, ok := installNote(root, component.Component{
		Name: "fixture", Dir: "mod", Runner: runner.GoTest,
	}, config.Default()); ok {
		t.Error("a Go component installs no node dependencies, so no lockfile is missing from it")
	}
	// A raw command names no language, so the package.json in its own
	// directory is what decides. `mod` sits under the same workspace root and
	// holds none: whatever it builds, it is not one of that workspace's
	// packages, and an install it never asked for is not withheld from it.
	if _, ok := installNote(root, component.Component{
		Name: "fixture", Dir: "mod", Command: []string{"go", "build", "./..."},
	}, config.Default()); ok {
		t.Error("a command component with no package.json installs nothing, so there is no install to report on")
	}
	if _, ok := installNote(root, component.Component{
		Name: "ui", Dir: "packages/ui", Command: []string{"pnpm", "run", "build"},
	}, config.Default()); ok {
		t.Error("a command component under a workspace root is installed from it, so there is nothing to report")
	}
}

// A typescript.install override still runs somewhere, even with no lockfile
// to detect a workspace root from — and where it runs is exactly the fact
// detection would otherwise have reported, so the row stays.
func TestInstallNoteNamesWhereAnOverrideRuns(t *testing.T) {
	t.Run("resolves a workspace root", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "pnpm-lock.yaml", "lockfileVersion: '9.0'\n")
		write(t, root, "packages/ui/package.json", `{"name":"ui"}`)
		cfg := config.Default()
		cfg.TypeScript.Install = "pnpm install"
		row, ok := installNote(root, component.Component{
			Name: "ui", Dir: "packages/ui", Runner: runner.Vitest,
		}, cfg)
		if !ok {
			t.Fatal("an override that resolves a shared root is a fact worth reporting, not silence")
		}
		if row.Status != contract.StatusContext {
			t.Errorf("status = %q, want context: this describes where the install runs, not whether it succeeded", row.Status)
		}
		if !strings.Contains(row.Value, "workspace root") {
			t.Errorf("value = %q, want the resolved root named", row.Value)
		}
		if detail := strings.Join(row.Detail, " "); !strings.Contains(detail, "pnpm install") || !strings.Contains(detail, root) {
			t.Errorf("detail = %v, want the override command and the resolved root named", row.Detail)
		}
	})

	t.Run("resolves no root", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "web/package.json", `{"name":"web"}`)
		cfg := config.Default()
		cfg.TypeScript.Install = "true"
		row, ok := installNote(root, component.Component{
			Name: "web", Dir: "web", Runner: runner.Vitest,
		}, cfg)
		if !ok {
			t.Fatal("an override with no lockfile to resolve a root from still runs somewhere, worth naming")
		}
		if row.Status != contract.StatusContext {
			t.Errorf("status = %q, want context: this describes where the install runs, not whether it succeeded", row.Status)
		}
		if !strings.Contains(row.Value, "web") {
			t.Errorf("value = %q, want the component's own directory named", row.Value)
		}
		if detail := strings.Join(row.Detail, " "); !strings.Contains(detail, "true") || !strings.Contains(detail, filepath.Join(root, "web")) {
			t.Errorf("detail = %v, want the override command and its own directory named", row.Detail)
		}
	})
}

// installsNodeDeps answers for its own input rather than assuming
// component.Load already ran: a component naming neither a runner nor a
// command installs nothing, the same answer a real declaration could never
// produce since validateInvocation requires exactly one of the two.
func TestInstallsNodeDepsAnswersFalseWithNeitherRunnerNorCommand(t *testing.T) {
	if installsNodeDeps(t.TempDir(), component.Component{Name: "empty"}) {
		t.Error("a component naming neither a runner nor a command installs no node dependencies")
	}
}

// Teardown undoes what setup did, so it has to run on the path where setup
// failed halfway — a half-applied migration is exactly what needs undoing.
func TestTeardownRunsWhenSetupFails(t *testing.T) {
	root := goModule(t)
	marker := filepath.Join(root, "torn-down")
	row, _ := runComponent(context.Background(), root, planFor(t, root, component.Component{
		Name: "fixture", Dir: "mod", Runner: runner.GoTest,
		Setup:    []string{"exit 7"},
		Teardown: []string{"touch " + marker},
	}), config.Default(), nil, false, nil)
	if row.Status != contract.StatusFail || row.Value != "setup failed" {
		t.Fatalf("row = %+v, want the setup named as the failure", row)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Error("teardown must run even when setup failed")
	}
}

// Leftover data makes the next run depend on the last one.
func TestTeardownRunsWhenTheSuiteFails(t *testing.T) {
	root := goModule(t)
	write(t, root, "mod/fail_test.go", "package fixture\n\nimport \"testing\"\n\nfunc TestFails(t *testing.T) { t.Fatal(\"no\") }\n")
	marker := filepath.Join(root, "torn-down")
	row, _ := runComponent(context.Background(), root, planFor(t, root, component.Component{
		Name: "fixture", Dir: "mod", Runner: runner.GoTest,
		Teardown: []string{"touch " + marker},
	}), config.Default(), nil, false, nil)
	if row.Status != contract.StatusFail || row.Value != "failed" {
		t.Fatalf("row = %+v, want the suite named as the failure", row)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Error("teardown must run when the suite failed")
	}
}

// A teardown that fails has left state behind for the next run to inherit,
// so it fails a component that otherwise passed.
func TestAFailingTeardownFailsAPassingComponent(t *testing.T) {
	root := goModule(t)
	row, _ := runComponent(context.Background(), root, planFor(t, root, component.Component{
		Name: "fixture", Dir: "mod", Runner: runner.GoTest,
		Teardown: []string{"exit 4"},
	}), config.Default(), nil, false, nil)
	if row.Status != contract.StatusFail || row.Value != "teardown failed" {
		t.Fatalf("row = %+v, want the teardown named", row)
	}
}

// It never masks a failure that already happened: the earlier one is what
// the reader has to act on.
func TestAFailingTeardownDoesNotMaskAFailingSuite(t *testing.T) {
	root := goModule(t)
	write(t, root, "mod/fail_test.go", "package fixture\n\nimport \"testing\"\n\nfunc TestFails(t *testing.T) { t.Fatal(\"no\") }\n")
	row, _ := runComponent(context.Background(), root, planFor(t, root, component.Component{
		Name: "fixture", Dir: "mod", Runner: runner.GoTest,
		Teardown: []string{"exit 4"},
	}), config.Default(), nil, false, nil)
	if row.Value != "failed" {
		t.Errorf("value = %q, want the suite failure to survive", row.Value)
	}
}

// Setup runs before the suite, not alongside it.
func TestSetupRunsBeforeTheSuite(t *testing.T) {
	root := goModule(t)
	row, _ := runComponent(context.Background(), root, planFor(t, root, component.Component{
		Name: "fixture", Dir: "mod", Runner: runner.GoTest,
		// The suite reads what setup wrote, so it can only pass if the
		// ordering holds.
		Setup: []string{"echo 1 > setup-ran"},
		Args:  []string{"-run", "TestFoo", "./..."},
	}), config.Default(), nil, false, nil)
	if row.Status != contract.StatusPass {
		t.Fatalf("row = %+v", row)
	}
	if _, err := os.Stat(filepath.Join(root, "mod", "setup-ran")); err != nil {
		t.Error("setup must run in the component directory, before the suite")
	}
}

// The cause has to be next to the verdict: a reader looking at a red row must
// not have to scroll past another component's container lifecycle to find out
// what happened, which is what a real CI log does to them.
func TestAFailingComponentCarriesTheCauseAndTheLog(t *testing.T) {
	root := goModule(t)
	write(t, root, "mod/fail_test.go", "package fixture\n\nimport \"testing\"\n\nfunc TestFails(t *testing.T) { t.Fatal(\"the cause\") }\n")
	row, _ := runComponent(context.Background(), root, planFor(t, root, component.Component{
		Name: "fixture", Dir: "mod", Runner: runner.GoTest,
	}), config.Default(), nil, false, nil)

	if row.Status != contract.StatusFail {
		t.Fatalf("row = %+v", row)
	}
	detail := strings.Join(row.Detail, "\n")
	if !strings.Contains(detail, "the cause") {
		t.Errorf("detail = %q, want the failing output under the row", detail)
	}
	if row.Log == "" {
		t.Fatal("a failing row must name where the whole output is")
	}
	if !strings.Contains(detail, row.Log) {
		t.Errorf("detail = %q, want it to name the log at %q", detail, row.Log)
	}
	body, err := os.ReadFile(filepath.Join(root, row.Log))
	if err != nil {
		t.Fatalf("reading the log: %v", err)
	}
	if !strings.Contains(string(body), "the cause") {
		t.Errorf("log = %q, want the whole output captured", body)
	}
}

// An argument and a dir are the change author's to declare. The command a
// failing row shows is one line that prints and that bash reads back as the
// argv that ran, and the dir beside it draws no line of its own.
func TestAFailingRowsCommandAndDirAreOnePrintableLine(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on PATH")
	}
	const dir = "x\n\x1b[32m forged"
	oneLine := func(text string) {
		t.Helper()
		if strings.ContainsFunc(text, func(r rune) bool { return !strconv.IsPrint(r) }) {
			t.Errorf("detail %q does not all print", text)
		}
	}
	root := t.TempDir()
	c := gradleComponent(t, filepath.Join(root, dir), `printf '%s\0' "$0" "$@" > argv; exit 1`)
	c.Dir, c.Args = dir, []string{"-Pnote=x; id\n\x1b[32mPASS"}
	row, _ := runComponent(t.Context(), root, planFor(t, root, c), config.Default(), nil, false, nil)
	if row.Status != contract.StatusFail || row.Value != "failed" {
		t.Fatalf("row = %+v, want the suite to fail", row)
	}
	oneLine(row.Detail[0])
	command, shown, _ := strings.Cut(row.Detail[0], " in ")
	if shown != strconv.Quote(dir) {
		t.Errorf("dir shown as %s, want %q", shown, dir)
	}
	ran, err := os.ReadFile(filepath.Join(root, dir, "argv")) // #nosec G304 -- under the test's own temporary directory
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(bash, "-c", `printf '%s\0' `+command).Output() // #nosec G204 -- the quoting under test
	if err != nil || string(out) != string(ran) {
		t.Errorf("bash reads %s as %q (%v), want %q", command, out, err, ran)
	}

	c.Setup = []string{"exit 7\n\x1b[32m forged"}
	row, _ = runComponent(t.Context(), root, planFor(t, root, c), config.Default(), nil, false, nil)
	if row.Value != "setup failed" {
		t.Fatalf("row = %+v, want the setup to fail", row)
	}
	oneLine(row.Detail[0])
}

// Everything is captured, always — under --json the terminal carries a
// document and nothing else, so the log is the only place the output exists.
func TestAPassingComponentStillCapturesItsOutput(t *testing.T) {
	root := goModule(t)
	row, _ := runComponent(context.Background(), root, planFor(t, root, component.Component{
		Name: "fixture", Dir: "mod", Runner: runner.GoTest,
	}), config.Default(), nil, false, nil)
	if row.Status != contract.StatusPass {
		t.Fatalf("row = %+v", row)
	}
	if row.Log == "" {
		t.Fatal("a passing row must still name its log")
	}
	if _, err := os.Stat(filepath.Join(root, row.Log)); err != nil {
		t.Errorf("log not written: %v", err)
	}
	// But it stays out of the prose: a path on every line of a clean run is
	// noise nobody asked for.
	if len(row.Detail) != 0 {
		t.Errorf("detail = %v, want a passing row to carry none", row.Detail)
	}
}

// planFor builds the plan runComponent takes, writing to a log under root the
// way a command's own opener would. Every component in these tests declares no
// services, so nothing is probed and no stack is loaded.
func planFor(t *testing.T, root string, c component.Component) Plan {
	t.Helper()
	return Plan{C: c, Out: openFile(t, root, c.Name), Ready: true}
}

// A report that was asked for and did not arrive says why. A component
// contributing no test counts is indistinguishable, in a history, from one
// that ran no tests — and the commonest cause is a repository whose own runner
// configuration sent the report somewhere lydite does not look, which is a
// thing its author can fix once they are told.
func TestWithTestCountsSaysWhyAReportIsMissing(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "empty.xml", `<?xml version="1.0"?><testsuites tests="0"></testsuites>`)
	write(t, dir, "real.xml", `<testsuites><testsuite><testcase name="a"/><testcase name="b"><failure/></testcase></testsuite></testsuites>`)

	for _, tc := range []struct {
		name   string
		report string
		want   *contract.Counts
		why    string
	}{
		// Silent, not a reason: nothing was expected, so nothing is missing,
		// and a line per such component on every run is how a diagnostic
		// teaches its reader to skim past it.
		{"a runner that writes no report", "", nil, ""},
		{"a report that was never written", "absent.xml", nil, "the test report was not written"},
		// Nought tests is a runner that collected nothing, not a suite that
		// passed everything.
		{"a report holding no test", "empty.xml", nil, "the test report holds no test"},
		{"a report with tests", "real.xml", &contract.Counts{Total: 2, Failed: 1}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := measure.Measurement{Name: "svc"}
			withTestCounts(&m, dir, runner.Invocation{JUnitReport: tc.report})
			if tc.want == nil && m.Tests != nil {
				t.Fatalf("Tests = %+v, want none", m.Tests)
			}
			if tc.want != nil && (m.Tests == nil || *m.Tests != *tc.want) {
				t.Fatalf("Tests = %+v, want %+v", m.Tests, tc.want)
			}
			if tc.why == "" && m.TestsWhy != "" {
				t.Errorf("TestsWhy = %q, want nothing to report", m.TestsWhy)
			}
			if tc.why != "" && !strings.Contains(m.TestsWhy, tc.why) {
				t.Errorf("TestsWhy = %q, want it to say %q", m.TestsWhy, tc.why)
			}
		})
	}
}

// gradleComponent writes a wrapper that runs script in place of Gradle.
func gradleComponent(t *testing.T, root, script string) component.Component {
	t.Helper()
	write(t, root, "gradle/wrapper/gradle-wrapper.properties",
		"distributionUrl=https\\://example.test/gradle-8.14.9-bin.zip\ndistributionSha256Sum=abc\n")
	write(t, root, "gradlew", "#!/bin/sh\n"+script)
	if err := os.Chmod(filepath.Join(root, "gradlew"), 0o700); err != nil { // #nosec G302 -- the wrapper has to be executable
		t.Fatal(err)
	}
	return component.Component{Name: "app", Dir: ".", Runner: runner.GradleKotlin,
		Gradle: runner.Gradle{TestTasks: []string{"testDebugUnitTest"}}}
}

func TestAGradleSuiteIsCountedAcrossItsReportsAndIsUnmeasuredWithNoKoverReport(t *testing.T) {
	const suite = `<testsuite><testcase name="a"/><testcase name="b"><failure/></testcase><testcase name="c"><skipped/></testcase></testsuite>`
	root := t.TempDir()
	write(t, root, "old/build/test-results/test/TEST-Stale.xml", suite)
	c := gradleComponent(t, root, `
case "$*" in *"testDebugUnitTest --rerun koverXmlReport") ;; *) exit 1 ;; esac
for m in app lib; do
  mkdir -p $m/build/test-results/test
  echo '`+suite+`' > $m/build/test-results/test/TEST-$m.xml
done
`)
	row, m := runComponent(t.Context(), root, planFor(t, root, c), config.Default(), nil, true, &FlakyGate{})
	if row.Status != contract.StatusPass {
		t.Fatalf("row = %+v", row)
	}
	if want := (contract.Counts{Total: 6, Failed: 2, Skipped: 2}); m.Tests == nil || *m.Tests != want {
		t.Errorf("Tests = %+v (%s), want %+v", m.Tests, m.TestsWhy, want)
	}
	if m.Why == "" || m.Unmeasurable {
		t.Errorf("coverage Why = %q, Unmeasurable = %v, want unmeasured by this run", m.Why, m.Unmeasurable)
	}
}

func TestAGradleSuiteWritingNoReportCountsNothing(t *testing.T) {
	root := t.TempDir()
	c := gradleComponent(t, root, "exit 0\n")
	write(t, root, "build/test-results/test/TEST-Stale.xml", `<testsuite><testcase name="a"/></testsuite>`)
	_, m := runComponent(t.Context(), root, planFor(t, root, c), config.Default(), nil, false, &FlakyGate{})
	if m.Tests != nil || !strings.Contains(m.TestsWhy, "no report matches") {
		t.Errorf("Tests = %+v, TestsWhy = %q", m.Tests, m.TestsWhy)
	}
}

func TestAGradleSuitesCoverageIsMeasuredAndWhatItLeavesOutTakesRows(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	c := gradleComponent(t, root, `
mkdir -p app/build/reports/kover
echo '<report><package name="p"><sourcefile name="A.kt"><line nr="3" ci="1"/><line nr="4" ci="0"/></sourcefile></package></report>' > app/build/reports/kover/report.xml
`)
	write(t, root, "app/build.gradle.kts", "")
	write(t, root, "app/src/main/kotlin/A.kt", "package p\n\nfun a() = 1\nfun b() = 2\n")
	write(t, root, "lib/build.gradle.kts", "")
	write(t, root, "lib/src/main/kotlin/B.kt", "package p\n\nfun c() = 1\n")

	rows, ms := RunComponents(t.Context(), root, []Plan{planFor(t, root, c)}, nil, nil, config.Default(), nil, 1, true, &FlakyGate{})
	if want := (contract.LineCount{Covered: 1, Total: 2}); ms[0].Lines != want || !ms[0].Measured() {
		t.Errorf("Lines = %+v (%s), want %+v", ms[0].Lines, ms[0].Why, want)
	}
	last := rows[len(rows)-1]
	if last.Label != "coverage-unreported(app)" || last.Status != contract.StatusUnmeasured || !slices.Equal(last.Detail, []string{"lib"}) {
		t.Errorf("last row = %+v, want lib named as unreported", last)
	}
}

func TestAJUnitReportNameCannotDrawItsOwnLine(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "report\nforged.xml", "<")
	m := measure.Measurement{Name: "svc"}
	withTestCounts(&m, dir, runner.Invocation{JUnitReports: []string{"report*.xml"}})
	if strings.Contains(m.TestsWhy, "\n") || !strings.Contains(m.TestsWhy, `report\nforged.xml`) {
		t.Errorf("TestsWhy = %q, want the name quoted", m.TestsWhy)
	}
}

func TestAnUnreadableBuildDirectorysNameCannotDrawItsOwnLine(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every directory")
	}
	root := t.TempDir()
	hidden := filepath.Join(root, "build", "x\nforged")
	if err := os.MkdirAll(hidden, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(hidden, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(hidden, 0o700) }) // #nosec G302 -- the temp directory has to be removable
	c := component.Component{Name: "app", Dir: ".", Runner: runner.GradleKotlin}
	patterns := []string{"**/build/*.xml"}
	m := measure.Measure(t.Context(), root, c, runner.Invocation{CoverageReports: patterns}, config.Default(), nil, true, nil, nil)
	withTestCounts(&m, root, runner.Invocation{JUnitReports: patterns})
	for _, why := range []string{m.Why, m.TestsWhy} {
		if strings.Contains(why, "\n") || !strings.Contains(why, `x\nforged`) {
			t.Errorf("why = %q, want the directory's name quoted", why)
		}
	}
}
