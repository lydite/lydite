package mutationstages

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/coverage"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/mutation"
	"lydite/lydite/internal/orphan"
	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/scheduler"
	"lydite/lydite/internal/toolchain"
)

// OutcomeKind is what became of one component: the step it stopped at, or
// that its mutants ran to a summary.
//
// One kind per distinct account a report could give of a component, so which
// row an outcome becomes is decided by its kind and its facts alone.
type OutcomeKind int

const (
	// KindNotRun is a component the scheduler never started: the run ended
	// before it.
	KindNotRun OutcomeKind = iota + 1
	// KindBlocked is a component whose lifecycle stopped it — a plan that
	// could not be made, or a preparation, a service or a setup command that
	// failed. Err is the Lifecycle's own error, and the account of it is the
	// one the Lifecycle already decided.
	KindBlocked
	// KindMutationOff is a component whose declaration turns mutation off.
	KindMutationOff
	// KindRawCommand is a component declaring a raw command, from which no
	// build-only or plain variant can be derived.
	KindRawCommand
	// KindInvocationFailed is a component one of whose three variants could
	// not be derived. Err says which and why.
	KindInvocationFailed
	// KindNoBackend is a component whose language has no way to isolate a
	// mutant, or no files to isolate one in. Err says which.
	KindNoBackend
	// KindUntouched is a component the change touches no source of.
	KindUntouched
	// KindNoCoverageReport is a component whose instrumented variant names
	// no coverage report, so there are no executed lines to mutate.
	KindNoCoverageReport
	// KindClearReportFailed is a component whose previous coverage report
	// could not be cleared. Err says why.
	KindClearReportFailed
	// KindBaselineInterrupted is a component the run was interrupted before
	// its baseline suite ran.
	KindBaselineInterrupted
	// KindBaselineFailed is a component whose baseline suite did not pass.
	// Output is what it printed.
	KindBaselineFailed
	// KindBaselineTooLarge is a component whose baseline suite held Peak
	// bytes, which leaves no room under the Bound its mutants would run at.
	KindBaselineTooLarge
	// KindMeasureFailed is a component whose coverage report could not be
	// read. Err says why.
	KindMeasureFailed
	// KindGenerateFailed is a component whose mutants could not be
	// generated. Err says why.
	KindGenerateFailed
	// KindNothingToMutate is a component with no line the change touched
	// that is both mutable and reported as executed.
	KindNothingToMutate
	// KindExecuteFailed is a component none of whose mutants has a verdict,
	// because a worker could not be opened or prepared. Err says why.
	KindExecuteFailed
	// KindCompleted is a component whose mutants ran to a summary.
	KindCompleted
	// KindIncomplete is a component whose mutants were generated and that
	// stopped before every one of them had a verdict. Measured of Wanted have
	// one; Summary and Results are theirs alone. Err is what stopped it — a
	// command whose failure said nothing about its mutant, or a worker that
	// could not be opened — and nil where the run reached its deadline.
	KindIncomplete
)

func (k OutcomeKind) String() string {
	switch k {
	case KindNotRun:
		return "not-run"
	case KindBlocked:
		return "blocked"
	case KindMutationOff:
		return "mutation-off"
	case KindRawCommand:
		return "raw-command"
	case KindInvocationFailed:
		return "invocation-failed"
	case KindNoBackend:
		return "no-backend"
	case KindUntouched:
		return "untouched"
	case KindNoCoverageReport:
		return "no-coverage-report"
	case KindClearReportFailed:
		return "clear-report-failed"
	case KindBaselineInterrupted:
		return "baseline-interrupted"
	case KindBaselineFailed:
		return "baseline-failed"
	case KindBaselineTooLarge:
		return "baseline-too-large"
	case KindMeasureFailed:
		return "measure-failed"
	case KindGenerateFailed:
		return "generate-failed"
	case KindNothingToMutate:
		return "nothing-to-mutate"
	case KindExecuteFailed:
		return "execute-failed"
	case KindCompleted:
		return "completed"
	case KindIncomplete:
		return "incomplete"
	default:
		return fmt.Sprintf("OutcomeKind(%d)", int(k))
	}
}

// ComponentOutcome is what became of one component, and the facts its kind
// carries. A fact a kind does not name is zero.
type ComponentOutcome struct {
	Component component.Component
	// LogRel is the component's log relative to the scan root, as its plan
	// named it.
	LogRel string
	Kind   OutcomeKind
	// Err is why the component stopped, for every kind that names one.
	Err error
	// Output is what a failing baseline suite printed.
	Output string
	// Peak and Bound are a baseline's own peak memory and the bound its
	// mutants would have run at, in bytes.
	Peak, Bound int64
	// Summary, Results, Scoped and Elapsed are a completed component's: the
	// counts, what became of each mutant in generation order, the changed
	// lines its mutants came from, and how long the baseline and the mutants
	// took together. A KindNothingToMutate outcome carries Summary too, whose
	// only fact is Unmatched. A KindIncomplete outcome carries all four,
	// over the mutants that have a verdict: a mutant cut short is in neither
	// its Summary nor its Results.
	Summary mutation.Summary
	Results []mutation.Result
	Scoped  map[string][]int
	Elapsed time.Duration
	// Reused is how many of Results were answered from verdicts a previous run
	// recorded. An acknowledged mutant is answered by its declaration and is
	// never one of them.
	Reused int
	// Measured and Wanted are a KindIncomplete outcome's: how many mutants
	// have a verdict — decided by this run, reused, acknowledged or unviable —
	// of every mutant the run generated for the component.
	Measured, Wanted int
	// TeardownErr is the Lifecycle's error from the component's teardown
	// commands, which run whatever became of it once its services started.
	TeardownErr error
	// Unread is each changed file that could not be read or parsed, relative to
	// the scan root, with why, and that has a changed line that ran, or lines a
	// gap in the coverage reports hides. No mutant came from one, whatever the
	// kind says of the rest of the component.
	Unread []string
	// Unreported is each changed file, relative to the scan root, whose lines
	// a gap in the coverage reports leaves unknown. No mutant came from one,
	// and none of them is in Unread.
	Unreported []string
	// Ungenerated is each changed file, relative to the scan root, that the
	// language's generator does not read and that has a changed line that ran,
	// or lines a gap in the coverage reports hides. No mutant came from one.
	Ungenerated []string
	// Scheduled reports that the component was handed to the scheduler, which
	// is every component whose plan was ready, whether or not the scheduler
	// started it. When the run is Interrupted these are the outcomes a failing
	// account of is in doubt — under cancellation a suite that failed cannot be
	// told from one that was killed — and an outcome that is not Scheduled was
	// final before the run began.
	Scheduled bool
}

// Ran reports whether the component's mutants were generated and executed to
// a summary.
func (o ComponentOutcome) Ran() bool { return o.Kind == KindCompleted }

// RunMutantsIn is everything the run decided before any component started.
type RunMutantsIn struct {
	Shape     Shape
	Lifecycle Lifecycle
	// Dir is the scan root.
	Dir      string
	Selected []component.Component
	// File is the whole declaration, not only the Selected components: a
	// coverage report can name a file of any component nested in one of them.
	File   component.File
	Config config.Config
	Envs   toolchain.Envs
	// Changed is every line the diff added, keyed by a path relative to the
	// scan root, and Files every path a worker directory is copied from.
	Changed map[string][]int
	Files   []string
	// Limit bounds suite executions in flight across the whole run.
	Limit int
	// Timeout and Memory override the budget and the memory bound derived
	// from each component's own baseline; zero asks for the derivation.
	Timeout time.Duration
	Memory  int64
	// Deadline is when the run stops dispatching and cancels what is in
	// flight, and zero for a run with none.
	Deadline time.Time
	// Stream mirrors each component's log as it is written.
	Stream bool
	// Diagnostics is where a declaration that matched no mutant is named.
	Diagnostics io.Writer
	// StateDir is the resume state root, and empty when resume is off. Fresh
	// asks for what it holds to be ignored, LyditeVersion is the lydite that
	// wrote what is recorded, and TreeDigest is the digest of the tree the
	// run mutates.
	StateDir      string
	Fresh         bool
	LyditeVersion string
	TreeDigest    string
}

// RunMutantsOut is what became of every selected component, and of the run.
type RunMutantsOut struct {
	// Components is one outcome per selected component, in plan order.
	Components []ComponentOutcome
	// Schedule is what the scheduler did.
	Schedule scheduler.Outcome
	// Suites counts the selected components that declare a suite, which is
	// every component the scheduler could have been given.
	Suites int
	// Interrupted reports that the run was cancelled. Every outcome keeps its
	// facts either way: which of the Scheduled ones still stand is the
	// caller's to decide, since it is the caller that decides which account of
	// an outcome fails.
	Interrupted bool
	// DeadlineReached reports that the run's Deadline passed before the
	// scheduler was done with every component, and before any interrupt. It
	// is not an interrupt: a verdict decided before the deadline was decided
	// by a suite nothing killed, and stands.
	DeadlineReached bool
}

// ErrDeadline is the cause a run's context carries once its Deadline has
// passed. It is what tells the deadline apart from an interrupt, which
// cancels the same context with a cause of its own.
var ErrDeadline = errors.New("the mutation run reached its deadline")

// deadlineReached reports whether ctx ended because the run's deadline passed.
func deadlineReached(ctx context.Context) bool {
	return errors.Is(context.Cause(ctx), ErrDeadline)
}

// RunMutants plans every selected component, runs its mutants, and reports
// what became of each.
//
// The components go through the scheduler `lydite test` uses, under the same
// bound: a component is one item, so its services are started and torn down
// inside that item, and two components publishing one host port are
// serialised there rather than here. Inside each item its mutants dispatch
// against slots shared by the whole run, so Limit means suite executions in
// flight exactly as it does in `lydite test` — two independent bounds would
// multiply into components times mutants.
//
// A component the scheduler was given and never started is KindNotRun, never
// absent: a run cut short that dropped it would read as a complete run over
// fewer components.
func RunMutants(ctx context.Context, in RunMutantsIn) (RunMutantsOut, error) {
	if in.Diagnostics == nil {
		in.Diagnostics = io.Discard
	}
	plans := in.Lifecycle.Plan(ctx, in.Dir, in.Selected, in.Stream)

	out := RunMutantsOut{Components: make([]ComponentOutcome, len(plans))}
	var items []scheduler.Item
	var index []int
	for i, p := range plans {
		if !in.Shape.NoSuite(p.Component) {
			out.Suites++
		}
		o := ComponentOutcome{Component: p.Component, LogRel: p.LogRel}
		if !p.Ready {
			o.Kind, o.Err = KindBlocked, p.NotReady
			out.Components[i] = o
			continue
		}
		o.Kind = KindNotRun
		out.Components[i] = o
		items = append(items, p.Item)
		index = append(index, i)
	}

	// The deadline narrows the run's context and never the caller's, so
	// Interrupted still answers only for an interrupt, and the cause is what a
	// step that ended early asks to tell the two apart.
	run := ctx
	if !in.Deadline.IsZero() {
		var cancel context.CancelFunc
		run, cancel = context.WithDeadlineCause(ctx, in.Deadline, ErrDeadline)
		defer cancel()
	}

	slots := mutation.NewSlots(in.Limit)
	out.Schedule = scheduler.Run(run, items, in.Limit, func(ctx context.Context, k int) {
		i := index[k]
		out.Components[i] = mutateComponent(ctx, in, plans[i], in.Envs.For(plans[i].Component.Name), slots)
	})
	out.DeadlineReached = deadlineReached(run)
	in.Lifecycle.Close()

	// After the run rather than before it, since a component the scheduler
	// started has its outcome replaced whole by what mutateComponent returned.
	for _, i := range index {
		out.Components[i].Scheduled = true
	}
	out.Interrupted = ctx.Err() != nil
	return out, nil
}

// target is everything a component needs before its first suite runs: the
// three invocations of its own declaration, the isolation strategy its mutants
// execute under, and the changed lines they may come from.
type target struct {
	lang    runner.Lang
	inv     runner.Invocation
	build   runner.Invocation
	suite   runner.Invocation
	backend mutation.Backend
	scoped  map[string][]int
	dir     string
}

// prepareTarget answers whether this component can be mutated at all, and
// with what.
//
// Every way it cannot is an outcome rather than an error, and every one of
// them is settled from the declaration and the diff before anything is
// prepared, started or run. Half of what bounds a mutant is knowable that way,
// and a component the change does not touch has no mutant whatever its
// coverage says — so the baseline suite, the services and the setup commands
// are all pure cost there. On the default branch, where HEAD is its own
// merge-base, that is every component.
func prepareTarget(in RunMutantsIn, p Planned, tc *toolchain.Env, slots *mutation.Slots) (target, ComponentOutcome, bool) {
	c := p.Component
	stopped := func(kind OutcomeKind, err error) (target, ComponentOutcome, bool) {
		return target{}, ComponentOutcome{Component: c, LogRel: p.LogRel, Kind: kind, Err: err}, false
	}
	var t target

	if !c.MutationEnabled() {
		return stopped(KindMutationOff, nil)
	}
	t.lang = in.Shape.Lang(c)
	if len(c.Command) > 0 || t.lang == "" {
		return stopped(KindRawCommand, nil)
	}
	// All three variants of one declaration, derived together: mutation needs
	// every one of them, and a component that cannot produce one can produce
	// no mutant at all.
	for _, want := range []struct {
		variant runner.Variant
		into    *runner.Invocation
	}{
		{runner.Instrumented, &t.inv},
		{runner.BuildOnly, &t.build},
		{runner.Plain, &t.suite},
	} {
		inv, err := in.Shape.Invocation(c, want.variant)
		if err != nil {
			return stopped(KindInvocationFailed, err)
		}
		*want.into = inv
	}
	// Before the backend and the state's fingerprint read them, so the
	// mutants run, and a resumed run's verdicts are keyed by, the commands
	// actually executed.
	if t.lang == runner.Go {
		t.inv = runner.GoMutationBaseline(t.inv)
		t.suite, t.build = runner.GoMutationSuite(t.suite), runner.GoMutationBuild(t.build)
	}

	lang, build, suite := t.lang, t.build, t.suite
	var preparing sync.Mutex
	backend, err := backendFor(t.lang, in.Dir, c.Dir, t.build, suite, in.Files,
		func(ctx context.Context, dir string) error {
			// The runner's own preparation, in the worker rather than in the
			// component: a JavaScript workspace copied without its
			// node_modules fails at import, naming the tests rather than the
			// absent dependencies. Once per worker and never once per mutant,
			// which is the bound that makes a tree copy affordable.
			//
			// No root of its own: dir is inside a copy of the scan root, not
			// the scan root itself, so the bound has to come from the copy's
			// own tree rather than from the repository it was copied from.
			//
			// The Lifecycle's error is returned as it is, so what the worker
			// reports is the Lifecycle's own account of the failure.
			//
			// Workers open side by side. Only Kotlin's warm build takes one of
			// the run's slots, so every other language prepares one worker at a
			// time: installs run outside --concurrency and share a package
			// manager's cache.
			if lang != runner.Kotlin {
				preparing.Lock()
				defer preparing.Unlock()
				return in.Lifecycle.Prepare(ctx, c.Name, suite, dir, "", in.Config, tc)
			}
			if err := in.Lifecycle.Prepare(ctx, c.Name, suite, dir, "", in.Config, tc); err != nil {
				return err
			}
			return warmGradle(ctx, dir, in.Shape.Env(tc, c, suite), build, slots, p.Log)
		})
	if err != nil {
		return stopped(KindNoBackend, err)
	}
	t.backend = backend

	t.scoped = in.Shape.Scope(in.Changed, c)
	if len(t.scoped) == 0 {
		return stopped(KindUntouched, nil)
	}
	// A runner whose instrumented variant names no report can supply no
	// executed lines, and mutation needs those as much as it needs a passing
	// baseline. Refused rather than attempted: clearing the report joins its
	// path onto the component's directory, so an empty one names the
	// directory itself, and asking to clear that is asking to remove the
	// component.
	if !t.inv.WritesCoverage() {
		return stopped(KindNoCoverageReport, nil)
	}
	t.dir = filepath.Join(in.Dir, filepath.FromSlash(c.Dir))
	return t, ComponentOutcome{}, true
}

// clearCoverage removes the coverage reports the baseline is about to write.
func clearCoverage(in RunMutantsIn, t target) error {
	if t.inv.CoverageReport != "" {
		return in.Lifecycle.ClearReport(t.dir, t.inv.CoverageReport)
	}
	if err := runner.ClearReports(t.dir, t.inv.CoverageReports); err != nil {
		return errors.New("clearing the coverage reports of an earlier run: " + gitdiff.Reportable(err.Error()))
	}
	return nil
}

// measureCoverage reads the one report the baseline names, or every report its
// patterns match.
func measureCoverage(ctx context.Context, in RunMutantsIn, c component.Component, t target, tc *toolchain.Env) (coverage.Report, error) {
	if t.inv.CoverageReport != "" {
		return coverage.Measure(ctx, in.Dir, c.Dir, t.inv.CoverageReport, t.lang, in.Shape.Env(tc, c, runner.Invocation{}))
	}
	reports, err := runner.FindReports(t.dir, t.inv.CoverageReports)
	if err != nil {
		return coverage.Report{}, errors.New("finding the coverage reports: " + gitdiff.Reportable(err.Error()))
	}
	return coverage.MeasureKover(ctx, in.Dir, c.Dir, reports, orphan.Elsewhere(in.File, c))
}

// clearTimingReport clears the JUnit report a Go baseline's per-package times
// are read from, and answers its path, or "" when no times are to be read.
//
// Only a baseline about to be measured clears it, because only that baseline
// rewrites it: a resumed run reads its times back from the state and leaves
// the report a previous run wrote alone. Under --timeout, which replaces
// every budget the times would derive, it is cleared all the same — the
// baseline still writes it, and a path cleared first is one nothing left
// behind there redirects — but never read. The times
// only shorten a budget, so a report that cannot be cleared costs the run
// nothing but them: it is said in the log and never read, since what is left
// there is a previous run's.
func clearTimingReport(in RunMutantsIn, t target, log io.Writer) string {
	if t.lang != runner.Go || t.inv.JUnitReport == "" {
		return ""
	}
	if err := in.Lifecycle.ClearReport(t.dir, t.inv.JUnitReport); err != nil {
		_, _ = fmt.Fprintf(log, "per-package budgets unavailable, every phase is held to the whole suite's: %v\n", err)
		return ""
	}
	if in.Timeout > 0 {
		return ""
	}
	return t.inv.JUnitReport
}

// unitTimeouts is the budget each narrowed phase runs under, from the
// per-package times a baseline recorded: unitBudget over the unit's own time,
// which answers zero for a unit with none and so leaves it on the whole
// budget.
func unitTimeouts(packages map[string]time.Duration, whole, override time.Duration) func(string) time.Duration {
	return func(unit string) time.Duration {
		return unitBudget(packages[unit], whole, override)
	}
}

// mutateComponent runs one component's baseline, generates its mutants and
// reports what became of them.
//
// The baseline is the instrumented variant, which is both halves of what this
// needs: a suite that passes, and the lines coverage says were executed. A
// component whose baseline fails is KindBaselineFailed rather than a verdict —
// nothing can be concluded about tests that were not passing before the
// mutation.
//
// With resume on, a baseline and every verdict recorded under the component's
// fingerprint are reused rather than measured again, and each verdict this run
// decides is recorded the moment it is decided; see stateFingerprint for what
// that fingerprint covers.
func mutateComponent(ctx context.Context, in RunMutantsIn, p Planned, tc *toolchain.Env, slots *mutation.Slots) (out ComponentOutcome) {
	c := p.Component
	out = ComponentOutcome{Component: c, LogRel: p.LogRel}
	t, stopped, ok := prepareTarget(in, p, tc, slots)
	if !ok {
		return stopped
	}
	finish := func(kind OutcomeKind, err error) ComponentOutcome {
		out.Kind, out.Err = kind, err
		return out
	}
	// A step before the mutants are known that fails once the deadline has
	// passed was most likely killed by it, and the failure says nothing about
	// the component. It is reported as the baseline not reached, whose
	// mutants nobody can count yet, rather than as a failure of its own.
	beforeMutants := func(kind OutcomeKind, err error) ComponentOutcome {
		if deadlineReached(ctx) {
			return finish(KindBaselineInterrupted, nil)
		}
		return finish(kind, err)
	}

	if err := clearCoverage(in, t); err != nil {
		return finish(KindClearReportFailed, err)
	}
	if err := in.Lifecycle.Prepare(ctx, c.Name, t.inv, t.dir, in.Dir, in.Config, tc); err != nil {
		return beforeMutants(KindBlocked, err)
	}
	down, err := in.Lifecycle.StartServices(ctx, c.Name)
	if err != nil {
		return beforeMutants(KindBlocked, err)
	}
	defer down()
	// Out from under the run's cancellation, because a cancelled teardown is
	// the leak it exists to prevent. Whatever became of the component, its
	// teardown's own failure is carried beside it rather than in place of it.
	defer func() {
		out.TeardownErr = in.Lifecycle.RunCommands(context.WithoutCancel(ctx), c.Name, t.dir, "teardown", c.Teardown, tc)
	}()
	if err := in.Lifecycle.RunCommands(ctx, c.Name, t.dir, "setup", c.Setup, tc); err != nil {
		return beforeMutants(KindBlocked, err)
	}

	env := in.Shape.Env(tc, c, t.inv)
	suiteEnv := in.Shape.Env(tc, c, t.suite)
	// Opened only once the component's preparation, services and setup have
	// run, so a recorded baseline saves the suite and nothing around it: a
	// mutant's suite needs its services up and its setup done whether or not
	// the baseline is measured again.
	st := openComponentState(ctx, in, c, t, tc, env, suiteEnv)
	defer st.close()

	baselineStarted := time.Now()
	recorded, hit := st.baseline()
	junitReport := ""
	if !hit {
		junitReport = clearTimingReport(in, t, p.Log)
		// Under the run's slots, because a baseline is a suite execution
		// exactly as a mutant is. Counting only mutants would let three
		// components in their baseline run beside a fourth executing four
		// mutants — seven suites in flight under a limit of four, which is
		// what one bound exists to prevent.
		var res executil.Result
		if !slots.Run(ctx, func() {
			res = t.inv.Run(ctx, t.dir, env, p.Log)
		}) {
			return finish(KindBaselineInterrupted, nil)
		}
		if !res.Ok() {
			// Either end of the run kills the suite, and a suite killed by
			// either says nothing about the tests: an interrupt is no more a
			// failure of the baseline than the deadline is.
			if ctx.Err() != nil {
				return finish(KindBaselineInterrupted, nil)
			}
			out.Output = res.Output
			return finish(KindBaselineFailed, nil)
		}
		// Both halves of what bounds a mutant come off the same run: the
		// elapsed time and the peak the kernel reported for it. The baseline
		// itself runs under no ceiling, because deriving one needs the
		// measurement first.
		recorded = mutation.Baseline{Passed: true, Elapsed: time.Since(baselineStarted), MaxRSS: res.MaxRSS}
	}
	maxMemory := memoryBudget(t.lang, recorded.MaxRSS, in.Memory)
	if !memoryFits(recorded.MaxRSS, maxMemory) {
		// Gating nothing rather than reporting a component whose suite kills
		// everything: under a ceiling the baseline alone already fills, every
		// mutant dies of the bound rather than of a test.
		out.Peak, out.Bound = recorded.MaxRSS, maxMemory
		return finish(KindBaselineTooLarge, nil)
	}
	if !hit {
		report, err := measureCoverage(ctx, in, c, t, tc)
		if err != nil {
			return beforeMutants(KindMeasureFailed, err)
		}
		recorded.Executed, recorded.Gaps = report.Executed, report.Gaps
		// Before the baseline is saved, and never re-read on a hit: a resumed
		// run must judge its mutants under the budgets the recorded verdicts
		// were decided under, and a report file on disk is whatever the last
		// run of anything left there.
		if junitReport != "" {
			times, err := packageTimes(ctx, t.dir, env, runner.GoListFlags(t.inv), junitReport)
			// A lookup the run's end cut short is a baseline not finished:
			// saved without its times, every resume of it would hold every
			// phase to the whole budget for good.
			if ctx.Err() != nil {
				return finish(KindBaselineInterrupted, nil)
			}
			if err != nil {
				_, _ = fmt.Fprintf(p.Log, "per-package budgets unavailable, every phase is held to the whole suite's: %v\n", err)
			}
			recorded.Packages = times
		}
		// Only once the executed lines are read: a recorded baseline is
		// everything a resumed run derives its mutants and their budget
		// from, and one missing its lines would generate none.
		st.saveBaseline(recorded)
	}

	mutants, unread, unreported, ungenerated, unmatched, err := generate(in.Dir, c, t.lang, recorded, t.scoped, orphan.Elsewhere(in.File, c), in.Diagnostics)
	if err != nil {
		// It can name a file, which is the change's author's to write.
		return finish(KindGenerateFailed, errors.New(gitdiff.Reportable(err.Error())))
	}
	// Before the empty case, because a declaration covering no mutant is most
	// likely exactly where nothing was generated at all.
	out.Summary.Unmatched, out.Unread, out.Unreported, out.Ungenerated = unmatched, unread, unreported, ungenerated
	if len(mutants) == 0 {
		// Nothing to mutate is its own outcome and never a pass: a gate that
		// examined nothing must not read as one that examined everything.
		return finish(KindNothingToMutate, nil)
	}

	timeout, workers := budget(recorded.Elapsed, in.Timeout), workersFor(p.Ports, in.Limit)
	// Into the live stream, where the per-mutant lines go: a run too large to
	// finish is killed by its job timeout and writes no document at all, so a
	// projection only a document carried is one the reader who needs it never
	// sees. The line is a projection and caps nothing; a --deadline is what
	// stops a run.
	_, _ = fmt.Fprintln(p.Log, costProjection(len(mutants), workers, timeout))

	known := st.verdicts()
	results, err := mutation.Execute(ctx, t.backend, mutants, mutation.Options{
		Env:         suiteEnv,
		Timeout:     timeout,
		UnitTimeout: unitTimeouts(recorded.Packages, timeout, in.Timeout),
		MaxMemory:   maxMemory,
		Workers:     workers,
		Slots:       slots,
		Log:         p.Log,
		Known:       known,
		Record:      st.recorder(),
	})
	kind := KindCompleted
	switch {
	case err != nil:
		// What was decided before the failure stands, so a survivor among it
		// still counts. A worker that could not be opened dispatched nothing,
		// and what the run has a verdict for is what was answered without one.
		if results == nil {
			results = answeredWithoutRunning(mutants, known)
			if len(results) == 0 && !deadlineReached(ctx) {
				return finish(KindExecuteFailed, err)
			}
		}
		results, kind = withVerdicts(results), KindIncomplete
		if deadlineReached(ctx) {
			err = nil
		}
	case deadlineReached(ctx):
		// Only a deadline takes the cut-short mutants out: an interrupt keeps
		// them, as unviable, for the caller to withdraw the run by.
		if decided := withVerdicts(results); len(decided) < len(results) {
			results, kind = decided, KindIncomplete
		}
	}
	s := mutation.Summary{Unmatched: unmatched}
	for _, r := range results {
		s.Add(r)
	}
	out.Summary, out.Results, out.Scoped = s, results, t.scoped
	out.Reused = reusedCount(mutants, known)
	out.Elapsed = time.Since(baselineStarted)
	if kind == KindIncomplete {
		out.Measured, out.Wanted = len(results), len(mutants)
	}
	return finish(kind, err)
}

// withVerdicts is results less every one the run was cut short before
// deciding, in the order given.
func withVerdicts(results []mutation.Result) []mutation.Result {
	decided := make([]mutation.Result, 0, len(results))
	for _, r := range results {
		if !r.CutShort {
			decided = append(decided, r)
		}
	}
	return decided
}

// answeredWithoutRunning is what Execute answers for mutants before it runs
// any: an acknowledged mutant by its declaration, and one known holds a
// verdict for by that verdict. Every other mutant has none, and is left out.
func answeredWithoutRunning(mutants []mutation.Mutant, known map[string]mutation.Result) []mutation.Result {
	var answered []mutation.Result
	for _, m := range mutants {
		if m.Acknowledged() {
			answered = append(answered, mutation.Result{Mutant: m, Outcome: mutation.Acknowledged, Detail: m.Reason})
			continue
		}
		if r, ok := known[mutation.MutantID(m)]; ok {
			r.Mutant = m
			answered = append(answered, r)
		}
	}
	return answered
}

// reusedCount is how many of mutants Execute answers from known: those it holds
// a verdict for, less the acknowledged ones, which Execute answers by their
// declaration whatever known holds.
func reusedCount(mutants []mutation.Mutant, known map[string]mutation.Result) int {
	n := 0
	for _, m := range mutants {
		if m.Acknowledged() {
			continue
		}
		if _, ok := known[mutation.MutantID(m)]; ok {
			n++
		}
	}
	return n
}

// platform is the operating system and architecture verdicts are measured on.
// Whether a mutant's memory can be bounded at all depends on it, so a verdict
// recorded on one is never reused on another.
var platform = runtime.GOOS + "/" + runtime.GOARCH

// stateFingerprint is what one component's recorded baseline and verdicts are
// valid under: everything a verdict depends on — the source mutated, the suite
// judging it, and the budget it is judged against.
//
// The tree's digest, the component, all three of its variants, its toolchain,
// what machine names of a toolchain lydite does not provision,
// lydite itself, the --timeout and --memory overrides, the platform, and the
// environment the baseline and the mutants run under. The environment is
// hashed before it joins the rest and never written anywhere on its own: a
// component's declared variables are where a repository keeps a token. The
// base the change is diffed against is left out, because it decides which
// mutants are wanted and never what any one of them answers.
//
// Every field is framed by its length, so no two different inputs concatenate
// to the same bytes.
func stateFingerprint(in RunMutantsIn, c component.Component, t target, tc *toolchain.Env, baselineEnv, suiteEnv []string, machine string) string {
	h := sha256.New()
	field := func(v string) { _, _ = fmt.Fprintf(h, "%d:%s", len(v), v) } // a hash.Hash's Write never fails
	invocation := func(inv runner.Invocation) {
		field(inv.Name)
		field(inv.CoverageReport)
		field(strconv.Itoa(len(inv.Args)))
		for _, a := range inv.Args {
			field(a)
		}
		for _, patterns := range [][]string{inv.CoverageReports, inv.JUnitReports} {
			field(strconv.Itoa(len(patterns)))
			for _, p := range patterns {
				field(p)
			}
		}
	}
	field("lydite-mutation-state-v1")
	field(in.TreeDigest)
	field(c.Name)
	field(c.Dir)
	invocation(t.inv)
	invocation(t.build)
	invocation(t.suite)
	field(tc.Key())
	field(machine)
	field(in.LyditeVersion)
	field(strconv.FormatInt(int64(in.Timeout), 10))
	field(strconv.FormatInt(in.Memory, 10))
	field(platform)
	field(envDigest(baselineEnv))
	field(envDigest(suiteEnv))
	return hex.EncodeToString(h.Sum(nil))
}

// envDigest is a hash of the environment a command runs under, as the child
// reads it: where a key occurs twice the last occurrence wins, so the entries
// are reduced to that before they are sorted, and two lists a child would read
// identically hash identically.
func envDigest(env []string) string {
	last := map[string]string{}
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		last[k] = kv
	}
	entries := make([]string, 0, len(last))
	for _, kv := range last {
		entries = append(entries, kv)
	}
	sort.Strings(entries)
	h := sha256.New()
	for _, kv := range entries {
		_, _ = fmt.Fprintf(h, "%d:%s", len(kv), kv)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// componentState is one component's resume state as a run uses it. Nil is a
// run with resume off, or with a state that could not be opened, and every
// method on it answers as though nothing were recorded.
//
// The state is a cache: every failure to read or write it is one line on the
// run's diagnostics, written as it arises, and the component is measured as
// it would be without one. None of them fails the run or reaches its outcome.
type componentState struct {
	state       *mutation.State
	name        string
	diagnostics io.Writer
	// recordFailed reports that a verdict could not be recorded. Only the
	// first failure is written: a state that refuses one write most likely
	// refuses every one after it, and a line per mutant buries the log.
	recordFailed sync.Once
}

// openComponentState opens c's state under its fingerprint, discarding it first
// when the run asks for a fresh one.
func openComponentState(ctx context.Context, in RunMutantsIn, c component.Component, t target, tc *toolchain.Env, baselineEnv, suiteEnv []string) *componentState {
	if in.StateDir == "" || in.TreeDigest == "" {
		return nil
	}
	dir := mutation.StateDir(in.StateDir, c.Name)
	if in.Fresh {
		if err := os.RemoveAll(dir); err != nil {
			warnState(in.Diagnostics, c.Name, fmt.Errorf("discarding the mutation state %s: %w", dir, err))
			return nil
		}
	}
	machine := ""
	if t.lang == runner.Kotlin {
		var err error
		if machine, err = gradleMachine(ctx, t.dir, suiteEnv, t.suite); err != nil {
			warnState(in.Diagnostics, c.Name, err)
			return nil
		}
	}
	fingerprint := stateFingerprint(in, c, t, tc, baselineEnv, suiteEnv, machine)
	s, err := mutation.OpenState(dir, fingerprint)
	if err != nil {
		warnState(in.Diagnostics, c.Name, err)
		return nil
	}
	return &componentState{state: s, name: c.Name, diagnostics: in.Diagnostics}
}

// warnState writes one line naming a failure of c's state and what the run
// does instead.
func warnState(w io.Writer, name string, err error) {
	_, _ = fmt.Fprintf(w, "warning: %s's mutation state: %v; what it would have held is measured instead\n", name, err)
}

// baseline is the recorded baseline, and false where there is none to reuse.
// A baseline that did not pass is never reused: its failing output is what a
// report shows, and only the suite itself can print it again.
func (s *componentState) baseline() (mutation.Baseline, bool) {
	if s == nil {
		return mutation.Baseline{}, false
	}
	b, ok, err := s.state.Baseline()
	if err != nil {
		warnState(s.diagnostics, s.name, err)
		return mutation.Baseline{}, false
	}
	return b, ok && b.Passed
}

func (s *componentState) saveBaseline(b mutation.Baseline) {
	if s == nil {
		return
	}
	if err := s.state.SaveBaseline(b); err != nil {
		warnState(s.diagnostics, s.name, err)
	}
}

// verdicts is every verdict recorded under the state's fingerprint, and nil
// where none can be read.
func (s *componentState) verdicts() map[string]mutation.Result {
	if s == nil {
		return nil
	}
	known, err := s.state.Verdicts()
	if err != nil {
		warnState(s.diagnostics, s.name, err)
		return nil
	}
	return known
}

// recorder is the executor's Record: each verdict appended as it is decided,
// from every worker at once.
func (s *componentState) recorder() func(mutation.Result) {
	if s == nil {
		return nil
	}
	return func(r mutation.Result) {
		if err := s.state.Record(r); err != nil {
			s.recordFailed.Do(func() { warnState(s.diagnostics, s.name, err) })
		}
	}
}

func (s *componentState) close() {
	if s == nil {
		return
	}
	if err := s.state.Close(); err != nil {
		warnState(s.diagnostics, s.name, err)
	}
}
