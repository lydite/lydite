package scanstages

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"path"
	"strings"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/finding"
	"lydite/lydite/internal/golang"
	"lydite/lydite/internal/kotlin"
	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/rust"
	"lydite/lydite/internal/shell"
	"lydite/lydite/internal/typescript"
)

// RunChecksIn is the plan whose Scan entries get their language checks, and
// what each check's claims and warnings need.
type RunChecksIn struct {
	Plan []Planned
	// Changed is, per path from the scan root, the lines the change touched,
	// which decides each claim's anchor. Empty for a scan with no diff base.
	Changed     map[string][]int
	Environment Environment
	// DependenciesOnly runs each language's advisory check and none of the
	// checks that read the component's own code.
	DependenciesOnly bool
	// Diagnostics is where the declared-environment warning is written, at
	// the moment it arises — before that component's checks stream their own
	// output, never returned for a caller to print later.
	Diagnostics io.Writer
}

// Checked is what one component's language checks answered.
type Checked struct {
	// Results is each check's outcome, labelled for the component: its name
	// carries the component's (`gosec(cli)`), and each of its findings names
	// the component and a path from the scan root.
	Results []executil.Result
	// Findings is every located claim Results made, each naming the row that
	// made it and anchored against the lines the change touched.
	Findings []contract.Finding
	// Crashes is each check whose findings are not a complete answer, as the
	// bare gate and the component.
	Crashes []contract.Crash
}

// RunChecksOut is one entry per entry of the plan it was given, at the same
// index. An entry that is not Scan is the zero Checked, so one component's
// checks can never be read as another's.
type RunChecksOut struct {
	Checks []Checked
}

// RunChecks runs each Scan entry's language checks under the environment and
// toolchain key the plan resolved for it.
//
// Every component whose setup does not run is answered before the first setup
// starts. A setup is the change's own code, so ahead of those checks it could
// change the tree they read or the cached tools they run. One that needs what
// another component's setup makes therefore declares its own.
//
// Within each of the two, plan order, one component at a time and every
// language together: scanners stream their output live, and a reader follows
// that stream by the declaration.
//
// The Kotlin checks of one call share one OSV session, so what a slow OSV costs
// the scan does not grow with the number of components, and an advisory against
// several of them is asked for once.
//
// A check's outcome is data in the Out, never this stage's error. The one
// error is a plan entry naming a language no check here handles, which is
// refused before any check runs.
func RunChecks(ctx context.Context, in RunChecksIn) (RunChecksOut, error) {
	osv := kotlin.NewSession()
	checksFor := checksFor
	if in.DependenciesOnly {
		checksFor = advisoriesFor
	}
	for _, p := range in.Plan {
		if p.Disposition != Scan {
			continue
		}
		if _, err := checksFor(p.Lang, osv); err != nil {
			return RunChecksOut{}, fmt.Errorf("component %s: %w", p.Component.Name, err)
		}
	}
	out := make([]Checked, len(in.Plan))
	for _, afterSetup := range []bool{false, true} {
		for i, p := range in.Plan {
			if p.Disposition != Scan || in.runsSetup(p) != afterSetup {
				continue
			}
			dirs, vars := in.Environment.Declared(p.Component)
			warnDeclaredEnv(in.Diagnostics, p.Component.Name, dirs, vars, p.Env.Check)

			check, _ := checksFor(p.Lang, osv)
			out[i] = checkComponent(ctx, in, p, check)
		}
	}
	return RunChecksOut{Checks: out}, nil
}

// runsSetup reports whether this scan runs p's setup before its checks and its
// teardown after them.
//
// Never under DependenciesOnly. That scan is the evidence a change is exempted
// on, so it runs no command the change controls: a dependency's install script
// reached through setup could write the evidence itself.
func (in RunChecksIn) runsSetup(p Planned) bool {
	return p.Component.SetupBeforeScan && !in.DependenciesOnly
}

// runCommands runs a component's setup or teardown list in order, stopping at
// the first failure. It answers that failure and nothing when every command
// succeeded: a passing row would read as a check that looked at the code.
//
// The commands run the change's own code, so env is the child's whole
// environment: an inherited one hands that code every credential the scan holds.
//
// A failed setup does not stop the component's checks. What they find is still
// worth reading, the ones that cannot compile say so themselves, and the
// setup's own failing row keeps the scan from passing.
func runCommands(ctx context.Context, w io.Writer, p Planned, env []string, kind string, cmds []string) []executil.Result {
	for _, cmd := range cmds {
		_, _ = fmt.Fprintf(w, "%s: running %s for its checks: %s\n", p.Component.Name, kind, cmd)
		// Through a shell, because these are free-form and repository-authored:
		// the same lines `lydite test` hands to one.
		r := executil.RunForegroundIsolatedEnv(ctx, p.Dir, env, w, "sh", "-c", cmd)
		if r.OutputHeldOpen {
			_, _ = fmt.Fprintf(w, "warning: %s: a %s command left a process holding its output, which is now closed to it; redirect that process's output, to a file or /dev/null: %s\n", p.Component.Name, kind, cmd)
		}
		if !r.Ok() {
			r.Name = kind
			r.Detail = strings.Join(append([]string{fmt.Sprintf("%s failed in %s: %v", cmd, p.Component.Dir, r.Err)}, executil.Tail(r.Output)...), "\n")
			return []executil.Result{r}
		}
	}
	return nil
}

// checkComponent runs check over one component, between its setup and its
// teardown where runsSetup says they run.
//
// Neither runs for a component reached after ctx is cancelled: its setup
// never starts, so its teardown has nothing of the scan's to undo.
func checkComponent(ctx context.Context, in RunChecksIn, p Planned, check languageChecks) Checked {
	prepares := in.runsSetup(p) && ctx.Err() == nil
	var lifecycle []executil.Result
	var env []string
	if prepares {
		env = in.Environment.Isolated(p.Env.Check)
		lifecycle = runCommands(ctx, in.Diagnostics, p, env, "setup", p.Component.Setup)
	}
	results := check(ctx, p)
	// A tool can run cleanly over a tree its setup did not finish, having never
	// seen the code setup generates. Taken as a whole answer, its missing claims
	// would resolve findings that are still open.
	if len(lifecycle) > 0 {
		for i := range results {
			results[i].Crashed = true
		}
	}
	if prepares {
		// The run's own context may already be cancelled, and a cancelled
		// teardown leaves behind what setup made.
		lifecycle = append(lifecycle, runCommands(context.WithoutCancel(ctx), in.Diagnostics, p, env, "teardown", p.Component.Teardown)...)
	}
	labelledResults := labelled(append(lifecycle, results...), p.Component.Name, p.Component.Dir)
	return Checked{
		Results: labelledResults,
		// Read before labelled's suffix makes the gate prose: this is the one
		// place the bare gate and the component are both still structured. The
		// checks alone, since setup and teardown make no claims for a bucket to
		// hold.
		Crashes:  crashesOf(results, p.Component.Name),
		Findings: anchoredFindings(labelledResults, in.Changed),
	}
}

// languageChecks runs one language's checks over one planned component.
type languageChecks func(ctx context.Context, p Planned) []executil.Result

// checksFor is the checks a language runs. Every language with checks is
// named, and any other is refused rather than handed another language's
// checks: those read none of this language's source, and would report
// finding nothing in it.
func checksFor(lang runner.Lang, osv *kotlin.Session) (languageChecks, error) {
	switch lang {
	case runner.Go:
		return func(ctx context.Context, p Planned) []executil.Result {
			if p.CoveredBy != "" {
				return []executil.Result{golang.Lint(ctx, p.Dir, p.Root, p.Env, p.ToolchainKey, p.Tags)}
			}
			return golang.Check(ctx, p.Dir, p.Root, p.Env, p.ToolchainKey, p.Tags)
		}, nil
	case runner.Rust:
		return func(ctx context.Context, p Planned) []executil.Result {
			return rust.Check(ctx, p.Dir, p.Env)
		}, nil
	case runner.TypeScript:
		return func(ctx context.Context, p Planned) []executil.Result {
			return typescript.Check(ctx, p.Dir, p.Env)
		}, nil
	case runner.Kotlin:
		return kotlinAdvisories(osv), nil
	case runner.Shell:
		return func(ctx context.Context, p Planned) []executil.Result {
			return shell.Check(ctx, p.Dir, p.Env)
		}, nil
	default:
		return nil, fmt.Errorf("%q is planned for scanning and has no language checks", lang)
	}
}

// advisoriesFor is the advisory check a language runs, and no check at all for
// a language that has none. Every language with checks is named, as in
// checksFor: a language with an advisory check this did not name would report
// its dependencies as read with nothing having read them.
func advisoriesFor(lang runner.Lang, osv *kotlin.Session) (languageChecks, error) {
	switch lang {
	case runner.Go:
		return func(ctx context.Context, p Planned) []executil.Result {
			return golang.CheckAdvisories(ctx, p.Dir, p.Env, p.ToolchainKey)
		}, nil
	case runner.Rust:
		return func(ctx context.Context, p Planned) []executil.Result {
			return rust.CheckAdvisories(ctx, p.Dir, p.Env)
		}, nil
	case runner.Kotlin:
		return kotlinAdvisories(osv), nil
	case runner.TypeScript, runner.Shell:
		return func(context.Context, Planned) []executil.Result { return nil }, nil
	default:
		return nil, fmt.Errorf("%q is planned for scanning and has no advisory check stated for it", lang)
	}
}

// kotlinAdvisories is Kotlin's one check, which reads lockfiles and runs
// nothing of the component's, so a full scan and a dependencies-only one run
// the same. Its OSV requests are made in the session osv.
func kotlinAdvisories(osv *kotlin.Session) languageChecks {
	return func(ctx context.Context, p Planned) []executil.Result {
		return []executil.Result{kotlin.Advisories(ctx, osv, cmp.Or(p.OSVBaseURL, kotlin.DefaultBaseURL), p.Dir, p.Ignore)}
	}
}

// warnDeclaredEnv names the environment a component's checks are composed
// with, on the writer reserved for what the scan ran under. A component that
// composed nothing says nothing.
//
// A warning and not a row: a declaration is the repository's own configuration
// of its own scan, which ADR 0020 records as legitimate influence, and no
// status fits it — a `pass` asserts something nobody measured, a `fail` turns a
// declaration the repository is entitled to make into a gate, and an
// `unmeasured` spends the tag that exists to be noticed on a component that
// scanned perfectly well. Naming it is the whole of what lydite owes here, and
// editing the file is already a referral disqualifier.
func warnDeclaredEnv(w io.Writer, name string, dirs, vars, composed []string) {
	names := declaredEnvNames(dirs, vars, composed)
	if len(names) == 0 {
		return
	}
	_, _ = fmt.Fprintf(w, "warning: %s's checks are composed with the environment %s declares: %s — names only, because a declared value can carry a credential\n",
		name, component.FileName, strings.Join(names, ", "))
}

// steeringEnv is the variables lydite knows change what a check does — which
// files it compiles, which vulnerability database it consults, which registry
// or dependency it resolves against — rather than an ordinary variable a suite
// merely happens to read. declaredEnvNames marks a declared name found here so
// a reader scanning a long list finds the two or three worth a second look.
//
// This list is best-effort and is not a security boundary. It may rot as
// scanners gain new variables, and rotting is harmless: a name that falls off
// it is still reported, just without the mark. Nothing reads this set to
// decide whether to fail, refuse or gate anything — the mark exists only to
// help a reader's eye, never to filter.
var steeringEnv = map[string]bool{
	"GOFLAGS":            true,
	"GOVULNDB":           true,
	"GOPRIVATE":          true,
	"RUSTFLAGS":          true,
	"RUSTC_WRAPPER":      true,
	"CARGO_BUILD_TARGET": true,
	"NODE_OPTIONS":       true,
}

// declaredEnvNames is the names of what a component's declaration contributed
// to composed — dirs and vars being that declaration as Environment.Declared
// splits it — in the order Declared lists them, with a folded PATH last.
//
// Names, never values, and no future refinement of this prints a value. A
// declared value is arbitrary text the repository controls, and the places a
// repository puts a token are exactly the places that look like configuration:
// a registry URL with credentials in it, a `*_TOKEN` a suite needs, a DSN. This
// line reaches a CI log, which on a public repository is world-readable.
// Redacting rather than omitting is the same object as an allowlist — a pattern
// list that has to be complete to be safe, which publishes the secret it did
// not recognise while reading as though it had checked. What a reader needs is
// that the name was set for this component, and the value is in the file under
// review.
//
// It reads the composed environment and not the declaration alone, because the
// two differ in ways that matter. A declared PATH is not a variable of the
// child at all — composition folds it into the single composed PATH entry,
// behind the inherited one — so it is named as the path extension it is. A
// declared key the resolved toolchain also sets is cancelled, since the
// toolchain's variables compose last; naming it plainly would report a
// steering variable that never reached the check.
//
// Every declared name is reported unconditionally; a name also found in
// steeringEnv carries an additional mark, and the two annotations compose
// into one parenthetical rather than one clobbering the other.
func declaredEnvNames(dirs, vars, composed []string) []string {
	if len(dirs) == 0 && len(vars) == 0 {
		return nil
	}
	// The last occurrence of a key is the one the child reads, which is how
	// the toolchain's variables win.
	effective := map[string]string{}
	for _, kv := range composed {
		if k, v, ok := strings.Cut(kv, "="); ok {
			effective[k] = v
		}
	}
	var names []string
	for _, kv := range vars {
		k, v, _ := strings.Cut(kv, "=")
		mark := ""
		if steeringEnv[k] {
			mark = "steers a check"
		}
		if effective[k] != v {
			if mark != "" {
				mark += ", overridden by the resolved toolchain"
			} else {
				mark = "overridden by the resolved toolchain"
			}
		}
		if mark != "" {
			names = append(names, k+" ("+mark+")")
			continue
		}
		names = append(names, k)
	}
	if len(dirs) > 0 {
		names = append(names, "PATH (appended after lydite's own)")
	}
	return names
}

// crashesOf is each result whose findings are not a complete answer, as the
// bucket they would have been recorded in: the bare gate, and the component it
// scanned or none for a root-scoped gate.
//
// Read before labelled, whose suffix makes the gate prose; a crash is data a
// consumer buckets by, never a label it parses.
func crashesOf(results []executil.Result, component string) []contract.Crash {
	var out []contract.Crash
	for _, r := range results {
		// A check that left part of its input unread has claims for the rest
		// alone, whether or not it crashed.
		if r.Crashed || r.Unmeasured != "" {
			out = append(out, contract.Crash{Gate: r.Name, Component: component})
		}
	}
	return out
}

// labelled attributes each of a component's results to the component that
// produced them — `gosec(cli)`, `cargo clippy(api)` — in the row's name and in
// every located claim beneath it.
//
// The name and never the directory: component.validate enforces unique names
// and not unique directories, so the name is the only one of the two unique
// by construction. It also matches how `lydite test` labels its own rows, so
// a scan row and a test row about one component carry the same token.
//
// A finding's path is rebased onto the scan root at the same time, because a
// check runs inside its component and reports paths relative to there, while
// every other producer names a file from the root. One file named from two
// roots is two claims, and only one of them can be anchored.
func labelled(results []executil.Result, component, dir string) []executil.Result {
	out := make([]executil.Result, 0, len(results))
	for _, r := range results {
		r.Name += "(" + component + ")"
		findings := make([]contract.Finding, len(r.Findings))
		for i, f := range r.Findings {
			f.Component = component
			f.Path = path.Join(dir, f.Path)
			findings[i] = f
		}
		r.Findings = findings
		out = append(out, r)
	}
	return out
}

// findingsOf is every check's located claims, each naming the row that made
// it.
//
// The label is the check's own name, taken from the same field a row's label
// is rendered from rather than rebuilt beside it. A finding whose row label
// does not match the row's is one the standing comment cannot partition: it
// would be rendered there as well as on the line a thread anchors it to, or
// dropped from both.
func findingsOf(results []executil.Result) []contract.Finding {
	var out []contract.Finding
	for _, r := range results {
		for _, f := range r.Findings {
			f.Row = r.Name
			out = append(out, f)
		}
	}
	return out
}

// anchoredFindings is findingsOf's claims, each anchored against the lines the
// change touched.
//
// Given results labelled already: changed is keyed by path from the scan root,
// and a claim still named from inside its component would match nothing in it.
func anchoredFindings(results []executil.Result, changed map[string][]int) []contract.Finding {
	found := findingsOf(results)
	finding.Anchored(found, changed)
	return found
}
