package mutation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"lydite/lydite/internal/annotation"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/runner"
)

// Backend is one language's answer to the two questions the executor cannot
// ask for itself: how a mutant's source reaches the compiler without the
// component's own tree being edited, and what the mutant's own compilation
// unit is.
//
// Mutating the component's tree in place is faster than either answer and is
// rejected: an interrupt leaves mutated source in the tree lydite is
// measuring, which is a repository somebody then commits.
type Backend interface {
	// Worker opens an isolated place to stage mutants in, numbered so a
	// language needing a directory can name one per concurrency slot.
	//
	// It takes the run's context because opening one is real work: a
	// JavaScript worker installs the workspace's dependencies, and an
	// interrupt that could not reach that would leave the run waiting on an
	// `npm ci` for a component it has already stopped mutating.
	//
	// It is called for every slot at once, so it must be safe for concurrent
	// use. The context ends once opening is over, and as soon as any other
	// worker fails to open.
	//
	// One per slot and never one per mutant. A tree copy — and for
	// TypeScript a dependency install — is not affordable per mutant, so a
	// worker is reused with the mutated file restored between them. Go
	// needs no directory at all, since an overlay names the mutated file
	// wherever it is written, and the same interface covers both.
	Worker(ctx context.Context, n int) (Worker, error)
}

// Worker presents one mutant at a time.
type Worker interface {
	// Stage presents a mutant to the toolchain and returns the commands
	// that compile and run against it. It stays presented until Release.
	Stage(m Mutant) (Staged, error)
	// Release withdraws the staged mutant, leaving the worker ready for the
	// next one.
	Release() error
	// Close releases everything the worker holds.
	Close() error
}

// Staged is one presented mutant: where its commands run, and what they are.
type Staged struct {
	// Dir is where each command runs — the component's own directory for a
	// language whose toolchain can be told to read one file from elsewhere,
	// and a worker directory for one that cannot.
	Dir string
	// Build compiles without running a test. It is the only thing that
	// separates an unviable mutant from a killed one, since both exit
	// non-zero, and it is why a runner derives a build-only variant at all.
	Build runner.Invocation
	// Phases are the suite runs, cheapest first, and a kill in any of them
	// is final.
	//
	// Two, for a language with a compilation unit smaller than the
	// component: a mutant its own package's tests kill is killed, and
	// nothing a wider run could say would change that. A mutant that
	// survives them has to be held against every test that could kill it,
	// because a mutant in a library is routinely killed only by its
	// caller's tests. Ordering the two costs a survivor nothing — the
	// second run reads the first's cached result for the package they share
	// — and turns the expensive kill from a whole module into one package.
	//
	// One phase, for a language with no unit cheaper than the component.
	// The executor reads the length rather than a flag, so a backend that
	// narrows nothing needs no branch here.
	Phases []runner.Invocation
	// Inconclusive is asked about a command of this mutant's that failed, and
	// answers why the failure says nothing about the mutant, or nil where it
	// does. Nil for a toolchain whose every failure is the mutant's. A build
	// tool that runs its compiler and its tests in processes of its own exits
	// alike for a failed test and for a process it could not start.
	Inconclusive func(dir string, inv runner.Invocation, res executil.Result) error
	// Unit names the compilation unit the first of two phases is narrowed
	// to, spelled as the backend narrowed it, and is empty when nothing was
	// narrowed. It is what Options.UnitTimeout is asked about: the narrowed
	// phase runs a fraction of the suite the whole-suite budget was measured
	// over, so a mutant that hangs there is held to its own unit's measure
	// rather than to the whole component's.
	Unit string
}

// Options is everything a run of the executor needs that is not the mutants.
type Options struct {
	// Env is the environment every command runs with, already composed by
	// the caller — the component's toolchain, its declared variables, and
	// the pinned directories its runner needs on PATH.
	Env []string
	// Timeout bounds one suite execution.
	//
	// A mutant that hangs is killed, because an infinite loop is a
	// behaviour change something noticed, and this is how that is observed:
	// without a timeout TimedOut is an outcome nothing can produce. It
	// bounds each phase separately rather than the mutant as a whole, since
	// what it is watching for is one suite that stopped making progress.
	Timeout time.Duration
	// UnitTimeout bounds the narrowed phase of a staged mutant whose Unit is
	// set, in place of Timeout, and nil leaves every phase under Timeout.
	// The build and the widest phase stay under Timeout whatever it answers:
	// the build compiles more than the unit, and the widest phase runs the
	// whole suite Timeout was derived from. An answer of zero or less also
	// leaves the phase under Timeout, so a unit nothing measured is never
	// held to less than the component was.
	UnitTimeout func(unit string) time.Duration
	// MaxMemory bounds one suite execution in bytes, and zero asks for no
	// bound at all.
	//
	// A deadline alone is not a bound on a mutant: a removed statement on a
	// loop counter turns a bounded append into an unbounded one, and the
	// machine's memory is exhausted long before a budget derived from the
	// baseline fires — which kills the agent running the job rather than the
	// job, and loses every result the run had. It bounds each execution
	// separately for the reason Timeout does, and the platform decides whether
	// it reaches the child at all.
	MaxMemory int64
	// Workers is how many mutants are staged at once. One, for a component
	// whose suites would share a running service: eight mutants against one
	// database truncate each other's tables, which surfaces as mutants
	// surviving at random and a score that varies run to run.
	Workers int
	// Slots bounds suite executions in flight across the whole run, and is
	// shared by every component in it. Nil is unbounded.
	Slots *Slots
	// Log is where each mutant's line goes, and the compiler output of one
	// that did not build. Nil discards.
	Log io.Writer
	// Known is every verdict a previous run under the same fingerprint
	// decided, keyed by MutantID. A mutant found in it is answered from it,
	// in its own position, and never staged; the rest are dispatched in the
	// order they were given. An acknowledged mutant is answered by its
	// declaration whatever Known holds, since MutantID leaves the reason out
	// and a recorded survivor must not outrank the claim made about it.
	Known map[string]Result
	// Record receives each verdict this run decides, the moment it is
	// decided — never a Known one, an acknowledged one, or one that is
	// CutShort, since none of those is a measurement this run made. It is
	// called from every worker goroutine at once, so it must be safe for
	// concurrent use; the executor serialises nothing around it. Nil records
	// nothing.
	Record func(Result)
}

// Slots bounds how many suite executions are in flight.
//
// One for the whole run and never one per component: --concurrency means
// suite executions in flight, exactly as it does in `lydite test`, and two
// bounds would multiply into components times mutants — the quadratic
// oversubscription defaultConcurrency is a constant rather than NumCPU to
// avoid.
type Slots struct{ ch chan struct{} }

// NewSlots bounds a run at n suite executions. A bound at or above unbounded
// is no bound at all, which is what `--concurrency max` asks for: a channel
// cannot be that large, and a caller that wants no bound is better served by
// nothing to acquire than by a buffer nobody could allocate.
func NewSlots(n int) *Slots {
	if n <= 0 || n >= unbounded {
		return nil
	}
	return &Slots{ch: make(chan struct{}, n)}
}

// unbounded is the bound above which there is no bound. Well past any machine
// that could run that many suites, and small enough to allocate.
const unbounded = 1 << 20

// Run holds a slot for the duration of fn, and reports whether it ran at all —
// false means the run was cancelled while waiting for one.
//
// Exported because a component's *baseline* is a suite execution too, and it
// is run by the command rather than by the executor. Without it the bound
// counts only mutants: three components in their baseline beside one running
// four mutants is seven suites in flight under `--concurrency 4`, which is the
// oversubscription the single bound exists to prevent.
func (s *Slots) Run(ctx context.Context, fn func()) bool {
	if !s.acquire(ctx) {
		return false
	}
	defer s.release()
	fn()
	return true
}

// acquire takes a slot, or reports that the run was cancelled while waiting.
func (s *Slots) acquire(ctx context.Context) bool {
	if s == nil {
		return ctx.Err() == nil
	}
	select {
	case s.ch <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *Slots) release() {
	if s != nil {
		<-s.ch
	}
}

// Execute runs every mutant and reports what became of each, in the order
// they were given.
//
// Input order and never completion order, for the reason `lydite test` orders
// its rows by the declaration: two runs over one tree must produce the same
// document, and ordering by whichever finished first puts this run's timing
// into it.
//
// An acknowledged mutant is never staged, never built and never run. The
// declaration is the answer, and running it would only reproduce the survival
// its author already claimed.
//
// A cancelled run reports every mutant it did not reach as unviable with the
// reason said out loud, rather than dropping it: a truncated run that omitted
// mutants reads as a complete run over fewer of them, and the denominator
// would shrink to whatever the run got through. Each of those is CutShort, as
// is every mutant in flight when the run ended, so a resumed run measures
// exactly them again.
//
// A mutant opts.Known holds a verdict for is answered from it and never
// staged either; see Options.Known.
//
// A failure that says nothing about its mutant ends the run with that error:
// what stopped one command most likely stops the next. Every verdict decided
// before it is recorded and returned beside the error, and every mutant without
// one is CutShort. A worker that cannot be opened returns no results.
func Execute(ctx context.Context, b Backend, mutants []Mutant, opts Options) ([]Result, error) {
	results := make([]Result, len(mutants))
	var pending []int
	for i, m := range mutants {
		if m.Acknowledged() {
			results[i] = Result{Mutant: m, Outcome: Acknowledged, Detail: m.Reason}
			continue
		}
		if known, ok := opts.Known[MutantID(m)]; ok {
			known.Mutant = m
			results[i] = known
			continue
		}
		results[i] = Result{Mutant: m, Outcome: Unviable, Detail: "the run ended before this mutant was built", CutShort: true}
		pending = append(pending, i)
	}
	if len(pending) == 0 {
		return results, nil
	}

	// One worker at least, and never more than there are mutants to stage: a
	// worker is a tree copy in every language but Go. A clamp rather than two
	// conditionals, because a conditional whose boundary assigns the value
	// already held is a branch nothing can be asked about.
	workers := min(max(opts.Workers, 1), len(pending))

	queue := make(chan int)
	var wg sync.WaitGroup
	// Every worker is opened before any of them runs, so a backend that
	// cannot open one — no space for a worker directory, a tree it cannot
	// copy — fails the component rather than reporting the mutants nobody
	// could stage as evidence about its tests.
	opened, err := openWorkers(ctx, b, workers)
	defer func() {
		for _, w := range opened {
			if err := w.Close(); err != nil {
				_, _ = fmt.Fprintf(logOf(opts), "closing the worker: %v\n", err)
			}
		}
	}()
	if err != nil {
		return nil, err
	}

	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var inconclusive error
	var failOnce sync.Once
	for _, w := range opened {
		wg.Add(1)
		go func(w Worker) {
			defer wg.Done()
			for i := range queue {
				r, err := run(ctx, w, mutants[i], opts)
				if err != nil {
					failOnce.Do(func() { inconclusive = err })
					stop()
					continue
				}
				results[i] = r
				if !r.CutShort && opts.Record != nil {
					opts.Record(r)
				}
			}
		}(w)
	}
	for _, i := range pending {
		// A cancelled run stops handing out mutants and waits for what is
		// already staged, which is what leaves each worker able to release
		// what it put in place.
		if ctx.Err() != nil {
			break
		}
		queue <- i
	}
	close(queue)
	wg.Wait()
	return results, inconclusive
}

// openWorkers opens n workers side by side, since opening one can be a whole
// cold build, and returns once every attempt has ended.
//
// The workers that opened are returned beside an error too, for the caller to
// close. The first failure cancels the rest and is the one returned: an error
// from a worker it cancelled names the cancellation and not the cause.
func openWorkers(ctx context.Context, b Backend, n int) ([]Worker, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	slots := make([]Worker, n)
	var failure error
	var failOnce sync.Once
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w, err := b.Worker(ctx, i)
			if err != nil {
				failOnce.Do(func() { failure = err })
				cancel()
				return
			}
			slots[i] = w
		}()
	}
	wg.Wait()
	return slices.DeleteFunc(slots, func(w Worker) bool { return w == nil }), failure
}

// run builds one mutant and, if it built, runs it against each phase in turn.
// An error is a command whose failure says nothing about the mutant.
func run(ctx context.Context, w Worker, m Mutant, opts Options) (Result, error) {
	started := time.Now()
	// Named before it runs, not only when it finishes: a run cancelled or
	// timed out mid-mutant leaves no finish line at all, and this is the
	// only trace in the log of what was in flight when it died.
	_, _ = fmt.Fprintf(logOf(opts), "start %s\n", m)
	// Whether the ceiling this run asked for reached this mutant, as each
	// execution reports it: one execution the platform could not bound is a
	// mutant that was held to nothing, whatever the others managed.
	unbounded := false
	// Whether an execution's own process group was killed at the wait delay
	// because something it started was still holding its output open: a
	// suite that exits zero this way is not evidence its tests ran clean —
	// it is evidence something it started outlived it.
	heldOpen := false
	finish := func(r Result) (Result, error) {
		r.MemoryUnbounded = unbounded
		r.OutputHeldOpen = heldOpen
		return log(opts, m, r, started), nil
	}
	staged, err := w.Stage(m)
	if err != nil {
		// Evidence about the generator rather than about the tests, which is
		// what Unviable already means: a mutant whose source moved under it
		// was never built, so counting it as a kill or as a survivor would
		// put the engine's own defect into the score.
		return finish(Result{Mutant: m, Outcome: Unviable, Detail: err.Error()})
	}
	defer func() {
		if err := w.Release(); err != nil {
			_, _ = fmt.Fprintf(logOf(opts), "%s: releasing the mutant: %v\n", m, err)
		}
	}()

	res, v := execute(ctx, staged.Dir, staged.Build, opts.Timeout, opts)
	unbounded = unbounded || res.MemoryLimit > 0 && !res.MemoryBounded
	heldOpen = heldOpen || res.OutputHeldOpen
	if err := staged.inconclusive(staged.Build, res, v); err != nil {
		return Result{}, abandon(opts, m, res, err)
	}
	switch v {
	case cutShort:
		// An interrupted build is not a mutant that would not compile, and
		// reporting it as one blames the generator for a CI job timeout.
		return finish(Result{Mutant: m, Outcome: Unviable, CutShort: true,
			Detail: "the run was interrupted before this mutant was built"})
	case exceeded:
		// A compilation that outran the budget says nothing about the tests
		// either: nothing was run, so nothing observed the change.
		return finish(Result{Mutant: m, Outcome: Unviable,
			Detail: fmt.Sprintf("the mutant did not compile within %s", opts.Timeout)})
	case starved:
		// A compilation that reached the ceiling says nothing about the tests
		// either, for the same reason: what the bound observed is the
		// compiler's appetite rather than the mutant's behaviour.
		return finish(Result{Mutant: m, Outcome: Unviable,
			Detail: fmt.Sprintf("the mutant did not compile within %d byte(s) of memory", opts.MaxMemory)})
	case failed:
		return finish(Result{Mutant: m, Outcome: Unviable, Detail: lastLines(res.Output)})
	}

	for i, phase := range staged.Phases {
		// A worker is reused, and the reports a failure is read from would
		// otherwise be an earlier mutant's.
		if err := runner.ClearReports(staged.Dir, phase.JUnitReports); err != nil {
			return Result{}, abandon(opts, m, executil.Result{}, errors.New("clearing the reports of an earlier mutant: "+gitdiff.Reportable(err.Error())))
		}
		timeout := phaseTimeout(staged, i, opts)
		res, v := execute(ctx, staged.Dir, phase, timeout, opts)
		unbounded = unbounded || res.MemoryLimit > 0 && !res.MemoryBounded
		heldOpen = heldOpen || res.OutputHeldOpen
		if err := staged.inconclusive(phase, res, v); err != nil {
			return Result{}, abandon(opts, m, res, err)
		}
		switch v {
		case passed:
			continue
		case exceeded:
			// Killed by the clock, and counted as killed: an infinite loop
			// is a behaviour change something noticed. It keeps its own name
			// because a suite full of timeouts is worth seeing even when
			// every one of them scores correctly.
			return finish(Result{Mutant: m, Outcome: TimedOut,
				Detail: fmt.Sprintf("no result within %s", timeout)})
		case starved:
			// Killed by the ceiling, and counted as killed for the reason a
			// hang is: an allocation that does not stop is a behaviour change
			// something noticed. It keeps its own name because a suite full of
			// them is evidence about the bound as much as about the tests.
			return finish(Result{Mutant: m, Outcome: OutOfMemory,
				Detail: fmt.Sprintf("the suite reached its %d byte memory bound, holding %d byte(s)",
					res.MemoryLimit, res.MaxRSS)})
		case cutShort:
			return finish(Result{Mutant: m, Outcome: Unviable, CutShort: true,
				Detail: "the run was interrupted before this mutant finished"})
		default:
			return finish(Result{Mutant: m, Outcome: Killed})
		}
	}
	return finish(Result{Mutant: m, Outcome: Survived})
}

// inconclusive asks Inconclusive about a command that failed on its own. One
// that ran out of time or was cut short was stopped, and its output says only
// that.
func (s Staged) inconclusive(inv runner.Invocation, res executil.Result, v verdict) error {
	if s.Inconclusive == nil || v != failed && v != starved {
		return nil
	}
	return s.Inconclusive(s.Dir, inv, res)
}

// abandon logs what a command that said nothing about m printed, and answers
// err naming the mutant it ran for and the way past a mutant that stops every
// rerun the same way.
func abandon(opts Options, m Mutant, res executil.Result, err error) error {
	_, _ = fmt.Fprintf(logOf(opts), "%s: no verdict: %v\n%s\n", m, err, res.Output)
	return fmt.Errorf("%s:%d: %w (if a rerun stops at this mutant again, exclude the line with %s and a reason)",
		gitdiff.Reportable(m.Path), m.Line, err, annotation.Marker(annotation.Mutation))
}

// phaseTimeout is the budget the i-th phase of a staged mutant runs under:
// the unit's own when the phase is the narrowed first of two and the caller
// measured that unit, the whole suite's otherwise.
func phaseTimeout(staged Staged, i int, opts Options) time.Duration {
	if i != 0 || len(staged.Phases) < 2 || staged.Unit == "" || opts.UnitTimeout == nil {
		return opts.Timeout
	}
	if unit := opts.UnitTimeout(staged.Unit); unit > 0 {
		return unit
	}
	return opts.Timeout
}

// verdict is what running one command established, and it is deliberately not
// read off the command's error.
//
// A process killed for exceeding its budget and one killed because the run was
// interrupted both exit through a signal and report the same thing, and one of
// the two is a killed mutant while the other is a run that established
// nothing. What separates them is which context expired, which the caller of
// the command is the only thing that knows.
type verdict int

const (
	// passed is an exit status of zero.
	passed verdict = iota
	// failed is any non-zero exit the run itself caused.
	failed
	// exceeded is the per-suite budget expiring.
	exceeded
	// starved is the command dying at its memory ceiling.
	starved
	// cutShort is the whole run being cancelled.
	cutShort
)

// execute runs one invocation under the timeout it is given.
//
// The timeout gets a context of its own so that a suite that hangs is the only
// thing it cancels: derived from the run's, so an interrupt still reaches the
// child, and separate from it, so a mutant that exceeded its budget stays
// distinguishable from a run that was cut short.
func execute(ctx context.Context, dir string, inv runner.Invocation, timeout time.Duration, opts Options) (executil.Result, verdict) {
	// Held around the command and never around the staging, so a worker
	// waiting for a slot is not also holding one: the bound is on suite
	// executions in flight, which is what a machine actually runs out of.
	if !opts.Slots.acquire(ctx) {
		return executil.Result{Err: ctx.Err()}, cutShort
	}
	defer opts.Slots.release()

	within := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		within, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	// Bounded in memory as well as in time, since a mutant that allocates
	// without stopping exhausts the machine long before the budget fires — and
	// what dies then is the agent running the job rather than the job.
	//
	// A writing variant and not RunQuiet, because the words that matter are on
	// stderr: a compiler writes its errors there, and an unviable mutant's
	// detail is the only place they reach a reader. It merges the two
	// streams for that reason, and discards them as they arrive — a mutant's
	// output is worth keeping only when it turns out not to have compiled,
	// and forty copies of a passing suite is what buries the one that did
	// not.
	res := executil.RunOutputBounded(within, dir, opts.Env, io.Discard, opts.MaxMemory, inv.Name, inv.Args...)
	switch {
	case ctx.Err() != nil:
		// The run's own context, asked first: a cancellation that lands
		// inside the budget expires both, and the wider one is the truth
		// about what happened.
		return res, cutShort
	case within.Err() != nil:
		return res, exceeded
	case res.HitMemoryLimit():
		// Asked before Ok, and of the peak rather than of the exit status: a
		// command killed at the ceiling exits non-zero exactly as a failing
		// suite does, and every language dies differently there.
		return res, starved
	case res.Ok():
		return res, passed
	default:
		return res, failed
	}
}

// log records one mutant's outcome, and the compiler's own words for one that
// would not build.
//
// A line per mutant rather than a suite's output per mutant: a component's log
// is read by somebody looking for the mutant that survived, and forty copies
// of a passing suite is what buries it. The exception is a mutant that did not
// compile, which is the one outcome whose cause is nowhere else — a survivor
// is named in its row, and a kill needs no explanation.
func log(opts Options, m Mutant, r Result, started time.Time) Result {
	out := logOf(opts)
	took := time.Since(started).Round(time.Millisecond)
	if r.CutShort {
		// Not its outcome: a mutant the run ended under has none, and its
		// Unviable is only a placeholder nothing records. Logged as one it
		// reads as a mutant that would not compile — after however long it had
		// been running when the deadline or an interrupt arrived.
		_, _ = fmt.Fprintf(out, "%s: cut short after %s\n", m, took)
	} else {
		_, _ = fmt.Fprintf(out, "%s: %s in %s\n", m, r.Outcome, took)
	}
	if r.Outcome == Unviable && r.Detail != "" {
		_, _ = fmt.Fprintln(out, r.Detail)
	}
	return r
}

func logOf(opts Options) io.Writer {
	if opts.Log == nil {
		return io.Discard
	}
	return opts.Log
}

// detailLines is how much of a failed compilation goes under a row.
//
// A mutant that does not compile fails on one line and the compiler says so in
// a handful; a mutant that broke a whole package's build says so in hundreds,
// and a report carrying all of them for each of forty mutants is one nobody
// reads. The whole of it is in the component's log.
const detailLines = 20

// lastLines keeps the end of a command's output, which is where a compiler
// puts the error rather than the invocation that led to it.
func lastLines(output string) string {
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	return strings.Join(lines[max(0, len(lines)-detailLines):], "\n")
}
