// Package component parses and validates .lydite/components.yml, the
// declaration of what a repository builds, tests, measures and gates.
//
// A component is the unit that language's own build tool treats as a whole:
// a Cargo workspace, a Go module, a JavaScript workspace. It is not a
// deployable, and the two come apart constantly — eleven crates behind one
// `cargo --workspace` invocation are one component, because declaring them
// as three services' worth of components compiles the workspace three times
// and provisions three copies of everything the suite needs. Nothing here
// enforces that rule; it cannot be read off a manifest. It is stated because
// it is the rule most likely to be got wrong by someone declaring the
// architecture they hold in their head. See
// docs/adr/0016-components-and-lydite-run-tests.md.
//
// Components are declared rather than discovered. lydite's other
// configuration goes the other way — config.FileName exists to opt out of a
// zero-config default that scans everything detected — and the departure is
// deliberate: the declaration is the reviewable statement of what gets
// tested, and its history is the record of every change to that. Detection
// produces no such artefact, and cannot tell a buildable unit from a
// manifest that exists for another purpose — lydite's own
// internal/golang/go-pin/go.mod is a real module and is not a component.
//
// A component's language is stated at most once. A runner states it — a
// component naming cargo-nextest can only be Rust — and `lang:` states it
// everywhere a runner does not: beside a raw `command:`, or alone, where the
// component declares no suite and is scanned but not tested. See
// docs/adr/0056-a-component-states-its-language-only-where-no-runner-implies-one.md.
package component

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"lydite/lydite/internal/config"
	"lydite/lydite/internal/pathmatch"
	"lydite/lydite/internal/runner"
)

// FileName is the component declaration, relative to the scan root.
const FileName = config.Dir + "/components.yml"

// Wait says how far a component's compose services must come up before its
// tests are allowed to start.
type Wait string

const (
	// WaitHealthy requires every started service to report healthy, which
	// requires the compose service to declare a healthcheck. lydite refuses
	// a component asking for it whose services declare none, rather than
	// degrading to WaitStarted: a suite racing a database that is not yet
	// listening is the flakiest thing a pipeline can contain, and the
	// failure is attributed to the test rather than to the wait.
	WaitHealthy Wait = "healthy"
	// WaitStarted waits only for the container to be running.
	WaitStarted Wait = "started"
	// WaitNone starts the services and moves on.
	WaitNone Wait = "none"
)

// Compose points at the compose file describing a component's services.
//
// lydite owns no service schema. Images, ports, environment and healthchecks
// are already compose's job, and a second description of them here could only
// agree redundantly or drift.
type Compose struct {
	// File is the compose file, relative to the component's Dir. Empty means
	// the conventional file in the component root.
	File string `yaml:"file,omitempty"`
	// Up names which of the file's services to bring up. Empty means all of
	// them.
	Up []string `yaml:"up,omitempty"`
	// Wait is how far those services must come up. Empty means WaitHealthy.
	Wait Wait `yaml:"wait,omitempty"`
}

// Declared reports whether the component declares any services at all.
func (c Compose) Declared() bool {
	return c.File != "" || len(c.Up) > 0 || c.Wait != ""
}

// Component is one declared unit of work.
type Component struct {
	// Name is unique across the file. It names the matrix job and every
	// report row the component produces, so it is the identifier a person
	// reads in CI and passes to --component.
	Name string `yaml:"name"`
	// Dir is the component root, relative to the scan root. Every path the
	// component declares is relative to this, and the runner is invoked
	// here.
	Dir string `yaml:"dir"`
	// Runner names how the suite is invoked, and thereby the language. A
	// component with a runner never also declares lang: cargo-nextest can only
	// be Rust, and a second statement of it could only disagree.
	Runner runner.Name `yaml:"runner"`
	// DeclaredLang is the language a component without a runner is scanned
	// as: beside a command, or alone, where the component declares no suite.
	// It names a language only; a command component stating it gains the
	// language's scanners and nothing on the test side — no toolchain, no
	// derived variant — which is why Lang does not read it and ScanLang does.
	DeclaredLang runner.Lang `yaml:"lang,omitempty"`
	// Args are passed through to the runner. Every repository's test
	// invocation is bespoke at the edges — tagged builds, workspace filters,
	// custom profiles — and this is where that belongs. lydite decides
	// where, when, how many at once and what the result means; it does not
	// learn to run anyone's tests.
	//
	// Placement relative to what a variant adds is not uniform, and a
	// declared arg can win or lose depending on which. Go's instrumented
	// variant places its own -coverpkg=./... default before these args, so
	// a declared -coverpkg overrides it — go test honours the last
	// occurrence of a repeated flag, and the component is the side that
	// knows its own package tree. GoRerun does the opposite: it appends its
	// -run and -count=1 after these args, so a declared duplicate cannot
	// overrule the filter that rerun exists to apply. See buildGoTest and
	// GoRerun in internal/runner for the reasoning behind each.
	Args []string `yaml:"args,omitempty"`
	// Command is the escape hatch: a whole invocation, run instead of a
	// runner. A component using it opts out of the derived variants, so it
	// gets no instrumented or build-only form and must declare whatever it
	// needs itself.
	Command []string `yaml:"command,omitempty"`
	// Gradle overrides the tasks and report patterns of the gradle-kotlin
	// runner.
	Gradle runner.Gradle `yaml:"gradle,omitempty"`
	// Watch are paths outside Dir that invalidate this component — a
	// Makefile, a VERSION file, a generated client's source schema. They
	// exist because real repositories have them and no tool can see the
	// edge.
	Watch []string `yaml:"watch,omitempty"`
	// Occupies are further directories, relative to the scan root, that the
	// component writes into while it runs — a sibling package its setup
	// builds, a generated tree two components share. The scheduler holds
	// each one while the component runs, so two components occupying one
	// path never run at once.
	//
	// It is declared because nothing lydite reads can see it: a setup
	// command is opaque shell, and two components running the identical line
	// are two writes to one tree lydite cannot recognise as the same work.
	//
	// It is not Watch. A watch pattern says "a change here invalidates me",
	// which is an invalidation edge internal/affected reads; this says "this
	// subtree is mine while I run". It orders nothing either: two components
	// sharing a path run in sequence, in no declared order.
	Occupies []string `yaml:"occupies,omitempty"`
	// DependsOn names components this one is invalidated by. Declared for
	// the same reason components are, and because the edge is not always
	// derivable at all: a Go client generated from an OpenAPI document has
	// no edge any tool reads.
	DependsOn []string `yaml:"depends_on,omitempty"`
	// Env is added to the runner's environment and to the scan's checks, so a
	// component declaring no suite may still declare it.
	Env map[string]string `yaml:"env,omitempty"`
	// Compose declares the services the suite needs.
	Compose Compose `yaml:"compose,omitempty"`
	// Setup runs before the suite — migrations, fixtures, whatever is not a
	// container. It also carries an extra install step beyond an otherwise
	// normal install, such as `npx playwright install --with-deps chromium`:
	// it runs after the coalesced node install, not instead of it. Two
	// components sharing such a step point its cache at a directory under
	// the scan root through their own env: (PLAYWRIGHT_BROWSERS_PATH, say)
	// and declare that directory in Occupies, so the two writes collide the
	// way Occupies already handles.
	Setup []string `yaml:"setup,omitempty"`
	// SetupBeforeScan runs Setup before the scan's checks too, for a
	// component whose code does not compile without what Setup provides, and
	// Teardown after them. A dependencies-only scan runs neither.
	SetupBeforeScan bool `yaml:"setup_before_scan,omitempty"`
	// Teardown runs after the suite, including after a failure: leaked
	// containers and leftover data poison the next local run.
	Teardown []string `yaml:"teardown,omitempty"`
	// Mutation opts the component out of mutation testing. It is a pointer
	// so an omitted key is distinguishable from an explicit false, and
	// defaults to true — mutation is opt-out.
	Mutation *bool `yaml:"mutation,omitempty"`
	// APISurface opts the component into a public-API diff against the
	// merge-base. Nil means not measured — most components here are binaries
	// and services nobody imports, and an API diff over one is pure noise.
	APISurface *APISurfaceConfig `yaml:"api_surface,omitempty"`
}

// APISurfaceConfig is the api_surface value. It carries no field: Go's own
// internal/ convention is already the public/private boundary, a Rust
// component's public root is already named by its own Cargo.toml's [lib],
// and a TypeScript package's entry points are already named by its own
// package.json — every comparison resolves the boundary from what the
// language's own manifest or toolchain reads, not from anything api_surface
// would have to restate. It is
// a struct rather than a bool so that a language whose boundary genuinely
// needs a field named here is additive rather than a breaking change to
// this shape.
type APISurfaceConfig struct{}

// MutationEnabled reports whether mutation testing runs for this component.
func (c Component) MutationEnabled() bool { return c.Mutation == nil || *c.Mutation }

// Lang is the language the component's runner implies, and empty without a
// runner. It is the language the suite runs in — the toolchain provisioned,
// the coverage report read, whether CRAP and mutation can walk the source —
// so a declared lang never reaches it: a command component stating `lang: go`
// has no Go suite for any of those to act on.
func (c Component) Lang() runner.Lang {
	if r, ok := runner.Lookup(c.Runner); ok {
		return r.Lang
	}
	return ""
}

// ScanLang is the language the component's source is scanned as: the runner's
// when it has one, and the declared lang otherwise. Empty means the component
// states no language and its source is not scanned.
func (c Component) ScanLang() runner.Lang {
	if c.Runner != "" {
		return c.Lang()
	}
	return c.DeclaredLang
}

// hasInvocation reports whether the component declares a suite at all.
func (c Component) hasInvocation() bool { return c.Runner != "" || len(c.Command) > 0 }

// File is the parsed component declaration.
type File struct {
	Components []Component `yaml:"components"`
	// Excludes are paths the orphan gate does not require a component for.
	// A source file under no component's Dir and matching none of these is
	// an orphan, and the author clears it by declaring a component or
	// writing the exclude.
	//
	// They live here rather than in config.FileName because an exclude is a
	// statement about what gets tested, which is the one thing this file
	// exists to record. Its history is then the complete account of every
	// widening — both the components that were added and the code that was
	// declared untestable — where splitting the two across files would
	// leave each half readable and neither answering the question.
	Excludes []string `yaml:"excludes,omitempty"`
}

// LoadHistorical reads the declaration of a tree lydite is *measuring* rather
// than one it is being configured by: the base tree a coverage baseline is
// computed at.
//
// It differs from Load in one respect — an unknown key is ignored rather than
// rejected — and keeps every other check, because they are what makes the
// declaration runnable at all: unique names, a dir that exists and does not
// escape, a runner that exists, dependencies that resolve, no cycles.
//
// The rejection exists to tell an author that what they wrote is not read, and
// the author of a historical tree is not being addressed and cannot act. Worse,
// it is guaranteed to fire on the one tree it must not: the base tree of the
// pull request that retires a key still carries it, so validating it would fail
// that migration and every branch cut before it landed. That is not
// hypothetical — the configuration half of this argument is live in this
// version, where `coverage.source` went.
//
// The cost is real and bounded: a component in a historical tree may run
// without a setting expressed under a key this version stopped reading, so its
// baseline is measured slightly differently from how that tree once ran.
// Measuring it slightly differently is better than refusing to measure it,
// which leaves the change gating against nothing at all. The tree being gated
// stays strict, and that is where a stale key is the author's to fix.
func LoadHistorical(root string) (File, error) {
	return load(root, false)
}

// Load reads the component declaration from root, validating it against the
// tree it describes and rejecting a key lydite does not read.
func Load(root string) (File, error) { return load(root, true) }

// load is both, and carries the one sentence they share: a missing file is not
// an error and yields no components. A repository that declares none is one
// lydite runs no tests for, which is what it should report rather than refusing
// to run at all.
func load(root string, strict bool) (File, error) {
	p := filepath.Join(root, filepath.FromSlash(FileName))
	data, err := os.ReadFile(p) // #nosec G304 -- root is the CLI's own --dir flag, supplied by whoever runs lydite, not untrusted remote input
	if errors.Is(err, os.ErrNotExist) {
		return File{}, nil
	}
	if err != nil {
		return File{}, err
	}
	f, err := parse(data, FileName, strict)
	if err != nil {
		return File{}, err
	}
	if err := f.validateTree(root); err != nil {
		return File{}, err
	}
	return f, nil
}

// Parse decodes the declaration and validates everything that can be checked
// without the tree.
//
// Unknown keys are rejected rather than ignored, the same stance
// referral.Parse and config.validateLinter take. A silently dropped key means
// a component configured differently from what its author wrote — a suite
// running without the environment it declared, or a service that was never
// started — and every run still reports a result.
func Parse(data []byte, source string) (File, error) { return parse(data, source, true) }

func parse(data []byte, source string, strict bool) (File, error) {
	var f File
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(strict)
	// An empty file decodes to io.EOF and means no components, which is a
	// state a repository can legitimately be in.
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return File{}, fmt.Errorf("parsing %s: %w", source, err)
	}
	if err := f.validate(source, strict); err != nil {
		return File{}, err
	}
	return f, nil
}

// strict says the declaration is one lydite is being configured by rather than
// one it is measuring. It gates the name charset alone: every other check here
// is what makes a declaration runnable at all, and a historical tree that fails
// one of those cannot be measured whatever leniency it is read with.
func (f File) validate(source string, strict bool) error {
	seen := map[string]bool{}
	for i, c := range f.Components {
		where := fmt.Sprintf("%s: components[%d]", source, i)
		if c.Name == "" {
			return fmt.Errorf("%s: name is required — it names the matrix job and every report row", where)
		}
		if seen[c.Name] {
			return fmt.Errorf("%s: duplicate name %q", where, c.Name)
		}
		// Only when this tree is the one being configured. The name charset
		// is a rule about what a *later* run can carry through a flag, a job
		// name and an artifact name; a base tree is being measured rather than
		// distributed, and holding it to a rule its author cannot act on is
		// exactly what LoadHistorical exists to refuse. The migration proves
		// it: the base tree of the pull request that renames an offending
		// component still carries the old name, so validating it there would
		// fail the one change that fixes it.
		if strict {
			if err := validateName(c.Name); err != nil {
				return fmt.Errorf("%s: %w", where, err)
			}
		}
		seen[c.Name] = true
		where = fmt.Sprintf("%s (%s)", where, c.Name)
		if c.Dir == "" {
			return fmt.Errorf("%s: dir is required", where)
		}
		if err := validateDir(c.Dir); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		if err := validateInvocation(where, c); err != nil {
			return err
		}
		if err := validateGradle(where, c, strict); err != nil {
			return err
		}
		if err := validateSetupBeforeScan(where, c, strict); err != nil {
			return err
		}
		if err := validateSuiteKeys(where, c, strict); err != nil {
			return err
		}
		if err := validateCompose(where, c.Compose); err != nil {
			return err
		}
		if err := validateWatch(where, c.Watch); err != nil {
			return err
		}
		if err := validateOccupies(where, c.Occupies); err != nil {
			return err
		}
		if err := validateAPISurface(where, c, strict); err != nil {
			return err
		}
	}
	if err := f.validateExcludes(source); err != nil {
		return err
	}
	return f.validateDeps(source)
}

// nameChars is what a component name may be spelled with.
//
// A name is not only a label. It is a `--component` value in a comma-separated
// list, the name of a CI matrix job, and the suffix of the artifact that job
// uploads — so it has to survive all three round trips, and the ones it cannot
// survive fail late and confusingly. A comma splits the flag, so a component
// called `a,b` declared beside `a` and `b` makes those two run twice and itself
// never run, surfacing only at the fold as duplicated rows. A slash or a
// colon is refused by the artifact upload, which fails a job the composite
// action promises never to fail.
//
// It is a path segment too: a component's log is written to a directory named
// after it, so a name of "." or ".." resolves outside the report directory
// entirely.
//
// Refused at parse time, where the author is the person who can act on it. The
// set is deliberately narrower than what any one of these accepts: a floor
// stated once is worth more than four rules that agree until one of them
// changes.
const nameChars = "letters, digits, '.', '_' and '-'"

func validateName(name string) error {
	// A name is also the directory a component's log is written into, under
	// the report directory. "." and ".." are path segments before they are
	// names: filepath.Join cleans them away, so a component called ".." writes
	// its log at the scan root instead — outside the directory that disowns
	// itself, and into the tree lydite is measuring.
	if strings.Trim(name, ".") == "" {
		return fmt.Errorf("name %q is a path segment as well as a name, and resolves outside the report directory", name)
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '_', r == '-':
		default:
			return fmt.Errorf("name %q contains %q — a name is a --component value, a CI matrix job name and an artifact name, so it may hold only %s",
				name, string(r), nameChars)
		}
	}
	return nil
}

// validateExcludes rejects an exclude that is malformed or that names
// something outside the scan root.
//
// A malformed pattern is rejected rather than treated as matching nothing,
// the same stance pathmatch.ValidatePattern takes for the exemption set: an
// exclude that silently covers nothing leaves the file it was written for
// orphaned, and the author has already said what they meant.
func (f File) validateExcludes(source string) error {
	for i, e := range f.Excludes {
		where := fmt.Sprintf("%s: excludes[%d]", source, i)
		if e == "" {
			return fmt.Errorf("%s: is empty", where)
		}
		if path.IsAbs(e) || filepath.IsAbs(e) || strings.HasPrefix(e, "~") {
			return fmt.Errorf("%s: %q must be relative to the scan root", where, e)
		}
		if e == ".." || strings.HasPrefix(e, "../") {
			return fmt.Errorf("%s: %q escapes the scan root", where, e)
		}
		if err := pathmatch.ValidatePattern(e); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
	}
	return nil
}

// validateWatch rejects a watch pattern that cannot fire.
//
// A watch entry is what makes a component run when a file outside its
// directory changes, so a malformed one folded into "matches nothing" is a
// component that silently stops being invalidated by its own declared input,
// while every run still reports a pass. That is the opposite of an exclude
// covering nothing, which is fail-safe — the orphan gate merely stays stricter
// — and the asymmetry is why both are checked here but only one of them is
// also held against the tree.
func validateWatch(where string, watch []string) error {
	for i, w := range watch {
		at := fmt.Sprintf("%s: watch[%d]", where, i)
		if w == "" {
			return fmt.Errorf("%s: is empty", at)
		}
		if path.IsAbs(w) || filepath.IsAbs(w) || strings.HasPrefix(w, "~") {
			return fmt.Errorf("%s: %q must be relative to the scan root", at, w)
		}
		if w == ".." || strings.HasPrefix(w, "../") {
			return fmt.Errorf("%s: %q escapes the scan root", at, w)
		}
		if err := pathmatch.ValidatePattern(w); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
	}
	return nil
}

// validateOccupies rejects an occupied path that is not a plain relative path
// inside the scan root, and rewrites each one to its cleaned form so the
// scheduler compares directories rather than spellings: `./tokens`, `tokens/`
// and `tokens` are one directory, and a lock keyed on the text as written
// would hold three.
//
// An occupied path is not required to exist in the tree, unlike dir. The
// directory a setup step builds is absent on a cold checkout — which is the
// state the collision this key prevents actually happens in — so holding the
// declaration to an existing path would refuse it on precisely the run that
// needs it. What each failure costs is the rest of the asymmetry: a dir that
// is not there is a component nothing runs, with the build still green, while
// a path nothing is at costs one pair of components their concurrency and
// nothing else.
//
// A path declared twice is refused rather than folded away. It locks nothing
// more than once, so the second entry is either a mistake or two spellings of
// one directory read as two statements, and neither is something to accept
// silently.
func validateOccupies(where string, occupies []string) error {
	seen := map[string]bool{}
	for i, o := range occupies {
		at := fmt.Sprintf("%s: occupies[%d]", where, i)
		if o == "" {
			return fmt.Errorf("%s: is empty", at)
		}
		if path.IsAbs(o) || filepath.IsAbs(o) || strings.HasPrefix(o, "~") {
			return fmt.Errorf("%s: %q must be relative to the scan root", at, o)
		}
		clean := path.Clean(o)
		if clean == ".." || strings.HasPrefix(clean, "../") {
			return fmt.Errorf("%s: %q escapes the scan root", at, o)
		}
		if seen[clean] {
			return fmt.Errorf("%s: %q is already occupied by this component", at, o)
		}
		seen[clean] = true
		occupies[i] = clean
	}
	return nil
}

// validateInvocation requires at most one of runner and command, and at least
// one of runner, command and lang.
//
// None of the three names nothing to run and nothing to scan. Runner and
// command together is worse: one of the two would silently win, and which one
// is a coin-flip a reader cannot resolve from the file — while the component
// still reports a result either way. Lang beside a runner is refused for the
// same reason: the runner already states the language, and a second statement
// could only disagree with it.
func validateInvocation(where string, c Component) error {
	if c.DeclaredLang != "" {
		if err := validateLang(where, c.DeclaredLang); err != nil {
			return err
		}
	}
	switch {
	case c.Runner == "" && len(c.Command) == 0 && c.DeclaredLang == "":
		return fmt.Errorf("%s: one of runner, command or lang is required (runners: %s; languages: %s)",
			where, strings.Join(runner.Names(), ", "), strings.Join(langNames(), ", "))
	case c.Runner != "" && len(c.Command) > 0:
		return fmt.Errorf("%s: runner and command are mutually exclusive — command opts out of the derived variants a runner supplies", where)
	case c.Runner != "" && c.DeclaredLang != "":
		return fmt.Errorf("%s: lang and runner are mutually exclusive — runner %q already implies the language, and a second statement could only disagree with it", where, c.Runner)
	case c.Runner != "":
		if _, ok := runner.Lookup(c.Runner); !ok {
			return fmt.Errorf("%s: unknown runner %q (runners: %s)", where, c.Runner, strings.Join(runner.Names(), ", "))
		}
	case len(c.Command) > 0 && len(c.Args) > 0:
		return fmt.Errorf("%s: args applies to a runner; a command carries its own arguments", where)
	}
	return nil
}

// validateLang refuses a lang that names no language lydite recognises as
// source. A language lydite recognises and has no scanner for is not refused
// here: the component is still declared, and the scan says what it could not
// do.
func validateLang(where string, l runner.Lang) error {
	if len(runner.SourceExtsFor(l)) == 0 {
		return fmt.Errorf("%s: unknown lang %q (languages: %s)", where, l, strings.Join(langNames(), ", "))
	}
	return nil
}

// langNames returns every language lang may name, sorted: the languages
// runner's source-extension table recognises, read off that table rather than
// restated, so a language gaining extensions there is declarable here at once.
func langNames() []string {
	seen := map[runner.Lang]bool{}
	var out []string
	for _, ext := range runner.SourceExts() {
		if l, ok := runner.LangForExt(ext); ok && !seen[l] {
			seen[l] = true
			out = append(out, string(l))
		}
	}
	sort.Strings(out)
	return out
}

// validateGradle refuses gradle keys no runner reads, a task that Gradle would
// read as something else, and a report pattern reaching outside the component
// or outside a build directory.
func validateGradle(where string, c Component, strict bool) error {
	g := c.Gradle
	if strict && !g.IsZero() && c.Runner != runner.GradleKotlin {
		return fmt.Errorf("%s: gradle configures the %s runner, and this component does not declare it", where, runner.GradleKotlin)
	}
	for _, k := range []struct {
		name  string
		tasks []string
	}{{"test_tasks", g.TestTasks}, {"coverage_tasks", g.CoverageTasks}, {"build_tasks", g.BuildTasks}} {
		for i, t := range k.tasks {
			if t == "" || strings.HasPrefix(t, "-") {
				return fmt.Errorf("%s: gradle.%s[%d]: %q is not a task name", where, k.name, i, t)
			}
		}
	}
	for _, k := range []struct {
		name     string
		patterns []string
	}{{"junit_reports", g.JUnitReports}, {"coverage_reports", g.CoverageReports}} {
		for i, p := range k.patterns {
			at := fmt.Sprintf("%s: gradle.%s[%d]", where, k.name, i)
			if p == "" || path.IsAbs(p) || filepath.IsAbs(p) || strings.HasPrefix(p, "~") || slices.Contains(strings.Split(p, "/"), "..") {
				return fmt.Errorf("%s: %q must be a path inside the component", at, p)
			}
			if err := pathmatch.ValidatePattern(p); err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
			// Without a literal build directory, a pattern such as **/*.xml
			// deletes source files.
			segments := strings.Split(p, "/")
			if !slices.Contains(segments[:len(segments)-1], "build") {
				return fmt.Errorf("%s: %q must name a file under a build directory, Gradle's output: lydite deletes what the pattern matches before a run", at, p)
			}
		}
	}
	return nil
}

// validateSuiteKeys refuses, on a component declaring no suite, every key that
// configures one. Each is a declaration nothing reads — args with nothing to
// pass them to, services with no suite to start them for, and watch and
// depends_on, which exist to decide when a suite reruns — so it is refused on
// the same grounds as an unknown key: a component configured differently from
// what its author wrote, with every run still reporting a result. Env is not
// among them, because a component's declared environment reaches its scan's
// checks too. Another component naming this one in its own depends_on is
// unaffected: a change to what a suite invokes is an invalidation edge whether
// or not the target has a suite of its own. Setup and teardown are not among
// them under setup_before_scan either, because the scan runs both.
//
// Only when this tree is the one being configured, the same leniency unknown
// keys receive: a historical tree carrying one of these still describes a
// declaration that can be measured, and its author cannot act on the refusal.
func validateSuiteKeys(where string, c Component, strict bool) error {
	if !strict || c.hasInvocation() {
		return nil
	}
	var keys []string
	for _, k := range []struct {
		name     string
		declared bool
	}{
		{"args", len(c.Args) > 0},
		{"watch", len(c.Watch) > 0},
		{"occupies", len(c.Occupies) > 0},
		{"depends_on", len(c.DependsOn) > 0},
		{"compose", c.Compose.Declared()},
		{"setup", len(c.Setup) > 0 && !c.SetupBeforeScan},
		{"teardown", len(c.Teardown) > 0 && !c.SetupBeforeScan},
		{"mutation", c.Mutation != nil},
		{"api_surface", c.APISurface != nil},
	} {
		if k.declared {
			keys = append(keys, k.name)
		}
	}
	if len(keys) > 0 {
		return fmt.Errorf("%s: %s configures a suite, and this component declares none — declare a runner or command, or remove it",
			where, strings.Join(keys, ", "))
	}
	return nil
}

// validateSetupBeforeScan refuses setup_before_scan on a component with no setup
// to run, or with no language for a check to be in. A language lydite has no
// scanner for is accepted: the scan reports that component as unscanned.
//
// Only when this tree is the one being configured, for validateSuiteKeys'
// reason.
func validateSetupBeforeScan(where string, c Component, strict bool) error {
	switch {
	case !strict || !c.SetupBeforeScan:
		return nil
	case len(c.Setup) == 0:
		return fmt.Errorf("%s: setup_before_scan runs the component's setup before its scan, and this component declares no setup", where)
	case c.ScanLang() == "":
		return fmt.Errorf("%s: setup_before_scan runs the component's setup before its scan, and this component declares no language to scan", where)
	}
	return nil
}

// validateAPISurface rejects api_surface on a component that declares no
// language, checked defensively against c.Lang() rather than assumed from
// validateInvocation having already run: a command-invoked component
// declares no language, and Lang() answers "" for it the same way it does
// for an unknown runner.
//
// Only when this tree is the one being configured, the same reason
// validateName is gated the same way: a historical tree is being measured
// rather than distributed, and LoadHistorical's only caller — the coverage
// baseline — never reads api_surface. Enforcing it there would abort a
// baseline measurement over a key that tree's author cannot act on, which is
// exactly the migration failure LoadHistorical exists to refuse.
func validateAPISurface(where string, c Component, strict bool) error {
	if !strict || c.APISurface == nil {
		return nil
	}
	switch c.Lang() {
	case runner.Go, runner.Rust, runner.TypeScript:
		return nil
	default:
		return fmt.Errorf("%s: api_surface compares the public API a language declares, and this component declares no language", where)
	}
}

func validateCompose(where string, c Compose) error {
	switch c.Wait {
	case "", WaitHealthy, WaitStarted, WaitNone:
		return nil
	default:
		return fmt.Errorf("%s: compose.wait must be %q, %q or %q, got %q", where, WaitHealthy, WaitStarted, WaitNone, c.Wait)
	}
}

// validateDir rejects a dir that escapes the repository or is not a plain
// relative path.
//
// An absolute path or one climbing out with ".." names a directory the
// repository does not contain, so nothing about it is reviewable from the
// declaration and nothing in CI would check it out.
func validateDir(dir string) error {
	if path.IsAbs(dir) || filepath.IsAbs(dir) || strings.HasPrefix(dir, "~") {
		return fmt.Errorf("dir %q must be relative to the scan root", dir)
	}
	clean := path.Clean(dir)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("dir %q escapes the scan root", dir)
	}
	return nil
}

// validateDeps resolves depends_on and rejects cycles.
//
// A dangling edge is rejected rather than dropped because the edge exists to
// make a dependent run on a change to its dependency; an edge naming nothing
// silently stops doing that, and the component it should have run keeps
// passing. A cycle has no order to run in, and discovering that mid-schedule
// is a deadlock rather than a message.
func (f File) validateDeps(source string) error {
	byName := map[string]Component{}
	for _, c := range f.Components {
		byName[c.Name] = c
	}
	for _, c := range f.Components {
		for _, d := range c.DependsOn {
			if d == c.Name {
				return fmt.Errorf("%s (%s): depends_on names itself", source, c.Name)
			}
			if _, ok := byName[d]; !ok {
				return fmt.Errorf("%s (%s): depends_on names %q, which is not a declared component", source, c.Name, d)
			}
		}
	}
	// Depth-first, with the recursion stack carried as a path so the error
	// can name the cycle rather than only report that one exists.
	const (
		unvisited = 0
		active    = 1
		done      = 2
	)
	state := map[string]int{}
	var walk func(name string, stack []string) error
	walk = func(name string, stack []string) error {
		switch state[name] {
		case active:
			at := 0
			for i, s := range stack {
				if s == name {
					at = i
					break
				}
			}
			return fmt.Errorf("%s: depends_on cycle: %s", source, strings.Join(append(append([]string{}, stack[at:]...), name), " -> "))
		case done:
			return nil
		}
		state[name] = active
		for _, d := range byName[name].DependsOn {
			if err := walk(d, append(stack, name)); err != nil {
				return err
			}
		}
		state[name] = done
		return nil
	}
	for _, c := range f.Components {
		if err := walk(c.Name, nil); err != nil {
			return err
		}
	}
	return nil
}

// validateTree checks each component's dir against the tree it describes.
//
// A dir that does not exist is a declaration nothing runs: the component is
// skipped, the code it names is tested by nobody, and the build stays green.
// That is the failure mode a declared list has and a discovered one does not,
// so it is checked where the declaration is read.
//
// A dir that resolves outside the scan root through a symlink is refused,
// because lydite writes inside a component's directory. os.Root enforces that,
// and it also refuses an absolute symlink even when it points back inside the
// root. The path checked is the cleaned one, which is what filepath.Join hands
// every consumer of dir.
func (f File) validateTree(root string) error {
	tree, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { _ = tree.Close() }()
	for _, c := range f.Components {
		info, err := tree.Stat(filepath.FromSlash(path.Clean(c.Dir)))
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s (%s): dir %q does not exist", FileName, c.Name, c.Dir)
		}
		if err != nil {
			return fmt.Errorf("%s (%s): dir %q: %w", FileName, c.Name, c.Dir, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("%s (%s): dir %q is not a directory", FileName, c.Name, c.Dir)
		}
	}
	return nil
}

// Select returns the named components in declaration order, or all of them
// when names is empty.
//
// Declaration order rather than the order the names were given, so a report
// reads the same however the flags were typed.
func (f File) Select(names []string) ([]Component, error) {
	if len(names) == 0 {
		return f.Components, nil
	}
	wanted := map[string]bool{}
	for _, n := range names {
		wanted[n] = true
	}
	var out []Component
	for _, c := range f.Components {
		if wanted[c.Name] {
			out = append(out, c)
			delete(wanted, c.Name)
		}
	}
	for _, n := range names {
		if wanted[n] {
			return nil, fmt.Errorf("no component named %q is declared in %s", n, FileName)
		}
	}
	return out, nil
}
