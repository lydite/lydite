package scanflow

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/gotool"
	"lydite/lydite/internal/secrets"
	"lydite/lydite/internal/semgrep"
	"lydite/lydite/internal/toolchain"
)

// Every binding in the declaration is checked by Build, so a flow that builds
// is one whose stages can only fail at run time for their own reasons.
func TestTheFlowBuilds(t *testing.T) {
	f, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if f.Name() != Name {
		t.Errorf("Name() = %q, want %q", f.Name(), Name)
	}
}

// Params.Inputs supplies exactly the inputs the flow reads, each assignable to
// the type the flow reads it as. A key the flow reads and Params leaves out
// is a run refused before its first stage; a key Params supplies and nothing
// reads is a value the caller believes reaches a stage and does not.
func TestParamsSupplyExactlyTheInputsTheFlowReads(t *testing.T) {
	f, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	want := f.Inputs()
	got := (Params{}).Inputs()
	if w, g := slices.Sorted(maps.Keys(want)), slices.Sorted(maps.Keys(got)); !slices.Equal(w, g) {
		t.Fatalf("the flow reads %v, and Params supplies %v", w, g)
	}
}

// fakeToolchains provisions nothing, for a repository whose one component
// declares no language a toolchain is needed for.
type fakeToolchains struct{}

func (fakeToolchains) Ensure(context.Context, string, config.Config, []toolchain.Unit) (toolchain.Envs, error) {
	return toolchain.Envs{}, nil
}

// fakeEnvironment composes and declares nothing, for a component with no env:
// of its own.
type fakeEnvironment struct{}

func (fakeEnvironment) Compose(*toolchain.Env, component.Component) []string { return nil }
func (fakeEnvironment) Isolated([]string) []string                           { return nil }
func (fakeEnvironment) Declared(component.Component) (dirs, vars []string)   { return nil, nil }

// Semgrep and secrets each condition on load-config's own SemgrepEnabled and
// SecretsEnabled, so a repository that switches both off never reaches
// either scanner.
func TestSemgrepAndSecretsAreSkippedWhenDisabled(t *testing.T) {
	dir := t.TempDir()
	lyditeDir := filepath.Join(dir, ".lydite")
	if err := os.MkdirAll(lyditeDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	componentsYAML := "components:\n  - name: raw\n    dir: .\n    command: [\"true\"]\n"
	if err := os.WriteFile(filepath.Join(lyditeDir, "components.yml"), []byte(componentsYAML), 0o644); err != nil {
		t.Fatalf("WriteFile components.yml: %v", err)
	}
	configYAML := "semgrep:\n  enabled: false\nsecrets:\n  enabled: false\n"
	if err := os.WriteFile(filepath.Join(lyditeDir, "config.yml"), []byte(configYAML), 0o644); err != nil {
		t.Fatalf("WriteFile config.yml: %v", err)
	}

	f, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	params := Params{
		Dir:         dir,
		Toolchains:  fakeToolchains{},
		Environment: fakeEnvironment{},
		Diagnostics: io.Discard,
	}
	r, err := f.Run(context.Background(), params.Inputs())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !r.Skipped(StageSemgrep) {
		t.Errorf("semgrep status = %v, want skipped", r.Status(StageSemgrep))
	}
	if !r.Skipped(StageSecrets) {
		t.Errorf("secrets status = %v, want skipped", r.Status(StageSecrets))
	}
}

// A component's setup is the change's own code, so the two root-scoped scanners
// answer before it runs. PATH holds no go, so the component's own checks fail
// at once and nothing is downloaded.
func TestSemgrepAndSecretsReadTheTreeBeforeAnySetupChangesIt(t *testing.T) {
	dir, bin, saw := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(path, text string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sh, filepath.Join(bin, "sh")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("SEMGREP_APP_TOKEN", "")

	// Each fake scanner records what the tree it was started in holds. Semgrep
	// is asked its version first, and one that is not the pin is installed over.
	_, semgrepVersion, _ := strings.Cut(slices.Collect(maps.Values(semgrep.PinnedInputs()))[0], "\nsemgrep==")
	gitleaksDir, err := gotool.BinDir("gitleaks", slices.Collect(maps.Values(secrets.PinnedInputs()))[0], "")
	if err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"semgrep": filepath.Join(bin, "semgrep"), "gitleaks": filepath.Join(gitleaksDir, "gitleaks")} {
		write(path, fmt.Sprintf(`#!%s
if [ "$1" = --version ]; then echo %s; exit; fi
read -r source < source.txt
[ -e marker ] && source="$source, after setup"
echo "$source" > %s
`, sh, strings.TrimSpace(semgrepVersion), filepath.Join(saw, name)), 0o700)
	}

	write(filepath.Join(dir, "source.txt"), "original\n", 0o600)
	write(filepath.Join(dir, ".lydite", "config.yml"), "toolchain:\n  enabled: false\n", 0o600)
	write(filepath.Join(dir, ".lydite", "components.yml"), `components:
  - name: cli
    dir: .
    runner: go-test
    setup_before_scan: true
    setup: ["echo made > marker", "echo rewritten > source.txt"]
`, 0o600)

	f, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := f.Run(context.Background(), Params{
		Dir: dir, Toolchains: fakeToolchains{}, Environment: fakeEnvironment{}, Diagnostics: io.Discard,
	}.Inputs()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	for path, want := range map[string]string{
		filepath.Join(saw, "semgrep"):    "original\n",
		filepath.Join(saw, "gitleaks"):   "original\n",
		filepath.Join(dir, "source.txt"): "rewritten\n",
		filepath.Join(dir, "marker"):     "made\n",
	} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want { // #nosec G304 -- a file this test's own scripts wrote
			t.Errorf("%s = %q, %v, want %q", path, got, err, want)
		}
	}
}
