package executil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Run captures stdout and stderr into one combined buffer, and os/exec copies
// each stream on its own goroutine — so a child writing to both concurrently
// used to race on that shared buffer (caught by -race the first time a test
// exercised a chatty-on-both-streams command, git push). The writes must be
// synchronized; this test is only meaningful under -race.
func TestRunCapturesConcurrentStdoutAndStderrWithoutRacing(t *testing.T) {
	r := Run(context.Background(), t.TempDir(), "sh", "-c",
		"for i in $(seq 1 200); do echo out$i; echo err$i >&2; done")
	if !r.Ok() {
		t.Fatalf("Run: %v", r.Err)
	}
	if !strings.Contains(r.Output, "out200") || !strings.Contains(r.Output, "err200") {
		t.Errorf("combined output missing a stream's tail: %q", r.Output[max(0, len(r.Output)-80):])
	}
}

// Under --json stdout carries a document and nothing else, so a tool's live
// output has to move rather than corrupt it. It moves to stderr rather than
// being discarded: losing the findings would be a worse trade than losing
// their placement.
func TestStreamToRedirectsLiveOutput(t *testing.T) {
	var buf bytes.Buffer
	StreamTo(&buf)
	t.Cleanup(func() { StreamTo(os.Stdout) })

	r := Run(context.Background(), t.TempDir(), "echo", "a finding")
	if !r.Ok() {
		t.Fatalf("echo: %v", r.Err)
	}
	if !strings.Contains(buf.String(), "a finding") {
		t.Errorf("live output did not reach the redirected target, got %q", buf.String())
	}
	// Still captured, so a caller that reads Result.Output is unaffected by
	// where the stream went.
	if !strings.Contains(r.Output, "a finding") {
		t.Errorf("Result.Output lost the output, got %q", r.Output)
	}
}

// RunQuiet is for plumbing whose output is data the caller parses. It must
// not reach the terminal at all: `git rev-parse` printing two SHAs into the
// middle of a report is what this exists to prevent.
func TestRunQuietStreamsNothing(t *testing.T) {
	var buf bytes.Buffer
	StreamTo(&buf)
	t.Cleanup(func() { StreamTo(os.Stdout) })

	r := RunQuiet(context.Background(), t.TempDir(), "echo", "plumbing")
	if !r.Ok() {
		t.Fatalf("echo: %v", r.Err)
	}
	if buf.Len() != 0 {
		t.Errorf("RunQuiet streamed %q", buf.String())
	}
	if !strings.Contains(r.Output, "plumbing") {
		t.Errorf("RunQuiet lost the output, got %q", r.Output)
	}
}

// RunQuiet's callers parse Output as data — a YAML document, a patch — so
// stderr has to stay out of it. Git warns about an unreadable gitconfig on
// stderr, and prepended to an exemptions file that turns a valid config into
// a parse error.
func TestRunQuietKeepsStderrOutOfOutput(t *testing.T) {
	r := RunQuiet(context.Background(), t.TempDir(), "sh", "-c", "echo data; echo noise >&2")
	if !r.Ok() {
		t.Fatalf("sh: %v", r.Err)
	}
	if strings.TrimSpace(r.Output) != "data" {
		t.Errorf("Output = %q, want just the stdout data", r.Output)
	}
	if strings.TrimSpace(r.Stderr) != "noise" {
		t.Errorf("Stderr = %q, want the stderr text kept separately", r.Stderr)
	}
}

// Every other Run* layers its extra environment onto this process's own.
// RunQuietIsolatedEnv is the one call that replaces it instead, for a
// subprocess that runs code the tree under scan controls and must not
// inherit whatever this process's own environment happens to carry.
func TestRunQuietIsolatedEnvCarriesNothingButWhatItIsGiven(t *testing.T) {
	t.Setenv("A_SECRET_THIS_PROCESS_HOLDS", "leaked-if-this-test-fails")

	r := RunQuietIsolatedEnv(context.Background(), t.TempDir(), []string{"PATH=" + os.Getenv("PATH")}, "sh", "-c", "env")
	if !r.Ok() {
		t.Fatalf("sh: %v", r.Err)
	}
	if strings.Contains(r.Output, "A_SECRET_THIS_PROCESS_HOLDS") {
		t.Errorf("the child's environment carried this process's own variable:\n%s", r.Output)
	}
	if r.MaxRSS <= 0 {
		t.Error("MaxRSS = 0, want the peak of a run that happened")
	}
}

// A nil environment must not fall back to os/exec's own default of inheriting
// this process's environment — that is exactly the leak this function exists
// to close, and the one case a caller forgetting to build an environment
// would otherwise trip into silently.
func TestRunQuietIsolatedEnvWithNilCarriesNothing(t *testing.T) {
	t.Setenv("A_SECRET_THIS_PROCESS_HOLDS", "leaked-if-this-test-fails")

	r := RunQuietIsolatedEnv(context.Background(), t.TempDir(), nil, "sh", "-c", "env")
	if strings.Contains(r.Output, "A_SECRET_THIS_PROCESS_HOLDS") {
		t.Errorf("a nil environment inherited this process's own:\n%s", r.Output)
	}
}

// An isolated environment is check and the ambient variables it is given that
// are set and that check does not declare, with PATH always among them. A key
// carried twice leaves which value a child reads to its libc.
func TestIsolatedEnvIsCheckAndTheNamedAmbientVariablesItDoesNotDeclare(t *testing.T) {
	t.Setenv("PATH", "/ambient/bin")
	t.Setenv("HOME", "/ambient/home")
	t.Setenv("TMPDIR", "/ambient/tmp")
	t.Setenv("A_SECRET_THIS_PROCESS_HOLDS", "leaked-if-this-test-fails")
	ambient := []string{"HOME", "TMPDIR", "LYDITE_UNSET_VARIABLE"}

	for _, tc := range []struct{ check, want []string }{
		{nil, []string{"PATH=/ambient/bin", "HOME=/ambient/home", "TMPDIR=/ambient/tmp"}},
		{[]string{"SQLX_OFFLINE=true", "HOME=/declared/home"},
			[]string{"SQLX_OFFLINE=true", "HOME=/declared/home", "PATH=/ambient/bin", "TMPDIR=/ambient/tmp"}},
		{[]string{"PATH=/declared/bin"}, []string{"PATH=/declared/bin", "HOME=/ambient/home", "TMPDIR=/ambient/tmp"}},
	} {
		if got := IsolatedEnv(tc.check, ambient); !slices.Equal(got, tc.want) {
			t.Errorf("IsolatedEnv(%q) = %q, want %q", tc.check, got, tc.want)
		}
	}
}

// withTerminal answers for this process's controlling terminal.
func withTerminal(t *testing.T, terminal bool) {
	t.Helper()
	prev := hasTerminal
	hasTerminal = func() bool { return terminal }
	t.Cleanup(func() { hasTerminal = prev })
}

// A command that prompts on the terminal is stopped by the kernel outside the
// foreground group, so with one this stays in the caller's, and without one it
// leads its own. Either way it holds only what it is given.
func TestRunForegroundIsolatedEnvSharesTheCallersProcessGroupOnlyWithATerminal(t *testing.T) {
	t.Setenv("LYDITE_SECRET_TOKEN", "leaked-if-this-test-fails")
	for _, terminal := range []bool{true, false} {
		withTerminal(t, terminal)
		var out bytes.Buffer
		r := RunForegroundIsolatedEnv(context.Background(), t.TempDir(), []string{"PATH=" + os.Getenv("PATH")}, &out,
			"sh", "-c", "echo $$; ps -o pgid= -p $$; echo token=$LYDITE_SECRET_TOKEN")
		got := strings.Fields(out.String())
		if !r.Ok() || len(got) != 3 || got[2] != "token=" {
			t.Fatalf("terminal %v: output = %q, err = %v", terminal, out.String(), r.Err)
		}
		want := got[0]
		if terminal {
			want = strconv.Itoa(syscall.Getpgrp())
		}
		if got[1] != want {
			t.Errorf("terminal %v: process group %s, want %s", terminal, got[1], want)
		}
	}
}

// The grouped runner's isolated variant replaces the environment as
// RunQuietIsolatedEnv does, a nil one included, and still captures output.
func TestRunOutputIsolatedEnvCarriesNothingButWhatItIsGiven(t *testing.T) {
	t.Setenv("A_SECRET_THIS_PROCESS_HOLDS", "leaked-if-this-test-fails")

	for _, env := range [][]string{{"PATH=" + os.Getenv("PATH"), "GIVEN=yes"}, nil} {
		r := RunOutputIsolatedEnv(context.Background(), t.TempDir(), env, io.Discard, "/bin/sh", "-c", "env")
		if !r.Ok() {
			t.Fatalf("sh: %v", r.Err)
		}
		if strings.Contains(r.Output, "A_SECRET_THIS_PROCESS_HOLDS") {
			t.Errorf("the child's environment carried this process's own variable:\n%s", r.Output)
		}
		if env != nil && !strings.Contains(r.Output, "GIVEN=yes") {
			t.Errorf("the child's environment lacked what it was given:\n%s", r.Output)
		}
	}
}

// os/exec resolves a bare program name against *this* process's PATH when the
// command is constructed; cmd.Env is applied afterwards and has no say in it.
// Without resolving here, a toolchain lydite provisioned and put on the
// child's PATH is one the child could use and the lookup cannot find — `npm
// ci: executable file not found in $PATH`, moments after lydite reported
// installing the Node that holds it.
func TestRunFindsABinaryOnlyOnTheChildsPath(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "lydite-only-here")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho found\n"), 0o700); err != nil { //nolint:gosec // a test fixture that has to be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", "/nonexistent")

	res := RunQuietEnv(context.Background(), "", []string{"PATH=" + dir}, "lydite-only-here")
	if !res.Ok() {
		t.Fatalf("a binary on the child's PATH was not found: %v", res.Err)
	}
	if !strings.Contains(res.Output, "found") {
		t.Errorf("output = %q, want the child's own", res.Output)
	}
}

// A name no PATH entry holds is handed to os/exec untouched, so the failure
// stays its own message naming the program the caller asked for rather than a
// path lydite invented.
func TestResolveLeavesAnUnfoundNameAlone(t *testing.T) {
	if got := resolve("", "definitely-not-a-program", []string{"PATH=/nonexistent"}); got != "definitely-not-a-program" {
		t.Errorf("resolve = %q, want the name unchanged", got)
	}
}

// An absolute path is what every pinned scanner is invoked by, and rewriting
// one against PATH could only find a different binary of the same name.
func TestResolveLeavesAPathAlone(t *testing.T) {
	want := filepath.Join(string(os.PathSeparator), "usr", "bin", "env")
	if got := resolve("", want, []string{"PATH=/nonexistent"}); got != want {
		t.Errorf("resolve = %q, want %q", got, want)
	}
}

// A relative PATH entry is relative to the child's working directory, not to
// lydite's. A JavaScript component declaring `PATH: node_modules/.bin` means
// its own node_modules, and resolving from here would find the wrong binary in
// a monorepo — or none, and then hand os/exec a bare name it looks up on a
// PATH the entry was never part of.
func TestResolveReadsARelativePathEntryFromTheChildsDirectory(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "tools", "lydite-relative")
	if err := os.MkdirAll(filepath.Dir(bin), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho found\n"), 0o700); err != nil { //nolint:gosec // a test fixture that has to be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", "/nonexistent")

	if got := resolve(dir, "lydite-relative", []string{"PATH=tools"}); got != bin {
		t.Errorf("resolve = %q, want %q", got, bin)
	}
	// Absolute, and this is the half an absolute `dir` cannot show: exec.Cmd
	// evaluates a relative Path against Dir, so returning the joined relative
	// path would apply dir twice and look for `web/web/tools/x`.
	if !filepath.IsAbs(resolve(dir, "lydite-relative", []string{"PATH=tools"})) {
		t.Error("resolve returned a relative path, which exec would resolve against Dir a second time")
	}
	// From anywhere else the same entry names nothing, and the bare name is
	// what os/exec should report on.
	if got := resolve(t.TempDir(), "lydite-relative", []string{"PATH=tools"}); got != "lydite-relative" {
		t.Errorf("resolve = %q, want the name unchanged where the entry holds nothing", got)
	}
}

// The failure a test passing an absolute directory cannot see: with a relative
// `dir` — which is what `--dir .` and the documented `--dir ..` give — a
// relative PATH entry has to be joined once, not applied twice by exec.
func TestARelativeWorkingDirectoryResolvesARelativePathEntryOnce(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "web", "tools"), 0o750); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(base, "web", "tools", "lydite-rel-run")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho found\n"), 0o700); err != nil { //nolint:gosec // a test fixture that has to be executable
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	if err := os.Chdir(base); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/nonexistent")

	res := RunQuietEnv(context.Background(), "web", []string{"PATH=tools"}, "lydite-rel-run")
	if !res.Ok() {
		t.Fatalf("a binary on the child's relative PATH was not found: %v", res.Err)
	}
	if !strings.Contains(res.Output, "found") {
		t.Errorf("output = %q, want the child's own", res.Output)
	}
}

// helperAllocEnv carries the size, in MiB, the helper child below allocates.
// Its presence is also what tells that child apart from an ordinary run of
// the same test binary.
const helperAllocEnv = "LYDITE_EXECUTIL_ALLOC_MIB"

// TestExecutilAllocatingChild is the child a memory bound is measured
// against, re-executed out of this test binary so the measurement needs no
// toolchain to build one.
func TestExecutilAllocatingChild(t *testing.T) {
	mib, err := strconv.Atoi(os.Getenv(helperAllocEnv))
	if err != nil {
		t.Skip("not the allocating child")
	}
	// Every byte is written, because a page is counted against RLIMIT_DATA
	// when it is mapped and against ru_maxrss only when it is touched — a
	// child that allocates without touching dies at a peak nothing recognises
	// as the bound. The writes go through copy so the race detector
	// instruments a chunk rather than a byte.
	chunk := make([]byte, 1<<20)
	for i := range chunk {
		chunk[i] = 1
	}
	held := make([][]byte, 0, mib)
	for range mib {
		b := make([]byte, len(chunk))
		copy(b, chunk)
		held = append(held, b)
	}
	fmt.Printf("allocated %d MiB\n", len(held))
}

// allocateBounded runs the child above under maxMemory bytes, asking it for
// mib MiB.
func allocateBounded(t *testing.T, maxMemory int64, mib int) Result {
	t.Helper()
	return RunOutputBounded(context.Background(), t.TempDir(),
		[]string{helperAllocEnv + "=" + strconv.Itoa(mib)}, io.Discard, maxMemory,
		os.Args[0], "-test.run=^TestExecutilAllocatingChild$")
}

// A bound that is reached kills the run, and says so as a bound rather than
// as an ordinary failure: every runtime dies differently at the ceiling and
// all of them exit non-zero, so the exit status alone would make a mutant
// that allocated without stopping indistinguishable from one whose tests
// failed.
func TestRunOutputBoundedKillsAChildThatReachesTheLimit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("RLIMIT_DATA is settable only on linux — darwin's setrlimit refuses it with EINVAL at any value — so this is proven by the linux CI job")
	}
	const limit = 1 << 30
	r := allocateBounded(t, limit, 1536)

	if r.Ok() {
		t.Fatalf("a child allocating 1.5GiB survived a %d byte bound, peak %d", limit, r.MaxRSS)
	}
	if !r.MemoryBounded {
		t.Fatal("MemoryBounded is false, so the bound never reached the child")
	}
	if !r.HitMemoryLimit() {
		t.Errorf("HitMemoryLimit is false: peak %d against limit %d", r.MaxRSS, r.MemoryLimit)
	}
	if r.MemoryLimit != limit {
		t.Errorf("MemoryLimit = %d, want %d", r.MemoryLimit, limit)
	}
}

// A run that stays under its bound is untouched by it, and reports a peak the
// bound is compared against — without which a failure for an unrelated reason
// would read as a failure at the ceiling.
func TestRunOutputBoundedLeavesAChildUnderTheLimitAlone(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("RLIMIT_DATA is settable only on linux — darwin's setrlimit refuses it with EINVAL at any value — so this is proven by the linux CI job")
	}
	const limit = 1 << 30
	r := allocateBounded(t, limit, 16)

	if !r.Ok() {
		t.Fatalf("a child allocating 16MiB died under a 1GiB bound: %v\n%s", r.Err, r.Output)
	}
	if !r.MemoryBounded {
		t.Error("MemoryBounded is false, so the bound never reached the child")
	}
	if r.HitMemoryLimit() {
		t.Errorf("HitMemoryLimit on a run that succeeded, peak %d against limit %d", r.MaxRSS, r.MemoryLimit)
	}
	if r.MaxRSS < 8<<20 {
		t.Errorf("MaxRSS = %d, want the bytes a 16MiB child touched — ru_maxrss is kilobytes on linux and reading it raw is a factor of 1024", r.MaxRSS)
	}
}

// Three states have to be told apart, and a bound requested on a platform
// that cannot set one is the state that matters: reported as enforced it
// would render the green of a bound that held.
func TestRunOutputBoundedReportsWhetherTheBoundReachedTheChild(t *testing.T) {
	r := RunOutputBounded(context.Background(), t.TempDir(), nil, io.Discard, 1<<30, "echo", "bounded")

	if !r.Ok() {
		t.Fatalf("echo: %v", r.Err)
	}
	if r.MemoryLimit != 1<<30 {
		t.Errorf("MemoryLimit = %d, want the bound the caller asked for", r.MemoryLimit)
	}
	if want := runtime.GOOS == "linux"; r.MemoryBounded != want {
		t.Errorf("MemoryBounded = %v on %s, want %v", r.MemoryBounded, runtime.GOOS, want)
	}
}

// Every other lydite command runs through this package and asks for no
// bound. Nothing about such a run is limited, and the absence of a request is
// distinct from a request nothing applied.
func TestRunOutputWithoutABoundIsUnbounded(t *testing.T) {
	var buf bytes.Buffer
	r := RunOutput(context.Background(), t.TempDir(), nil, &buf, "sh", "-c", "echo out; echo err >&2")

	if !r.Ok() {
		t.Fatalf("sh: %v", r.Err)
	}
	if r.MemoryLimit != 0 || r.MemoryBounded {
		t.Errorf("MemoryLimit = %d, MemoryBounded = %v, want no bound requested", r.MemoryLimit, r.MemoryBounded)
	}
	if r.HitMemoryLimit() {
		t.Error("HitMemoryLimit on a run nothing bounded")
	}
	if r.MaxRSS <= 0 {
		t.Error("MaxRSS = 0, want the peak of a run that happened")
	}
	if !strings.Contains(buf.String(), "out") || !strings.Contains(buf.String(), "err") {
		t.Errorf("both streams should reach the writer, got %q", buf.String())
	}
	if !strings.Contains(r.Output, "out") || !strings.Contains(r.Output, "err") {
		t.Errorf("both streams should be captured, got %q", r.Output)
	}
}

// The peak against the limit is the whole discriminator, so its boundary is
// part of the meaning: a run whose peak reaches the fraction has hit the
// bound, and one a byte under it has not.
func TestHitMemoryLimitReadsThePeakAgainstTheLimit(t *testing.T) {
	const limit = 3 << 30
	for _, tc := range []struct {
		name string
		r    Result
		want bool
	}{
		{"at the threshold", Result{Err: os.ErrClosed, MemoryBounded: true, MemoryLimit: limit, MaxRSS: limit / 3}, true},
		{"a byte under it", Result{Err: os.ErrClosed, MemoryBounded: true, MemoryLimit: limit, MaxRSS: limit/3 - 1}, false},
		{"well over it", Result{Err: os.ErrClosed, MemoryBounded: true, MemoryLimit: limit, MaxRSS: limit - 1}, true},
		{"a failure that never approached the bound", Result{Err: os.ErrClosed, MemoryBounded: true, MemoryLimit: limit, MaxRSS: 12 << 20}, false},
		{"a bound the platform could not apply", Result{Err: os.ErrClosed, MemoryLimit: limit, MaxRSS: limit}, false},
		{"no bound asked for", Result{Err: os.ErrClosed, MaxRSS: limit}, false},
		{"a run that succeeded", Result{MemoryBounded: true, MemoryLimit: limit, MaxRSS: limit}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.r.HitMemoryLimit(); got != tc.want {
				t.Errorf("HitMemoryLimit = %v, want %v (peak %d, limit %d)", got, tc.want, tc.r.MaxRSS, tc.r.MemoryLimit)
			}
		})
	}
}

// A scanner's documented "found something" status is compared against this,
// so a command that never ran must not answer with a status it did not exit
// with.
func TestExitStatusIsTheCommandsOwnOrNone(t *testing.T) {
	if status, exited := RunQuiet(context.Background(), "", "sh", "-c", "exit 3").ExitStatus(); !exited || status != 3 {
		t.Errorf("status = %d, exited %v; want 3, true", status, exited)
	}
	if status, exited := (Result{}).ExitStatus(); !exited || status != 0 {
		t.Errorf("a clean run's status = %d, exited %v; want 0, true", status, exited)
	}
	if _, exited := RunQuiet(context.Background(), "", "lydite-no-such-binary").ExitStatus(); exited {
		t.Error("a command that never started answered with a status")
	}
	if _, exited := (Result{Err: errors.New("exit status 1")}).ExitStatus(); exited {
		t.Error("an error carrying no process state answered with a status")
	}
}

// holdsStdout is a child that starts a grandchild sleeping on the same
// stdout, prints the grandchild's pid, and then waits for it — the shape of
// `npx vitest`, whose workers inherit the pipes npx was given.
const holdsStdout = "sleep 300 & echo $!; wait"

// pidOnFirstLine is a writer that hands the first line it is given to pid,
// parsed, the moment it arrives.
type pidOnFirstLine struct {
	mu   sync.Mutex
	line []byte
	sent bool
	pid  chan int
}

func newPidOnFirstLine() *pidOnFirstLine { return &pidOnFirstLine{pid: make(chan int, 1)} }

func (w *pidOnFirstLine) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.sent {
		return len(p), nil
	}
	w.line = append(w.line, p...)
	if i := bytes.IndexByte(w.line, '\n'); i >= 0 {
		w.sent = true
		n, err := strconv.Atoi(strings.TrimSpace(string(w.line[:i])))
		if err != nil {
			n = 0
		}
		w.pid <- n
	}
	return len(p), nil
}

// awaitPid is the pid the child printed, failing the test if it printed none.
func (w *pidOnFirstLine) awaitPid(t *testing.T) int {
	t.Helper()
	select {
	case pid := <-w.pid:
		if pid <= 0 {
			t.Fatal("the child printed no grandchild pid")
		}
		return pid
	default:
		t.Fatal("the child printed no grandchild pid")
		return 0
	}
}

// processGone reports whether pid no longer names a running process. A
// zombie counts as gone: it has been killed, and whether anything reaps it is
// up to whichever init it was reparented to.
func processGone(pid int) bool {
	if stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		// The state is the field after the parenthesised command name.
		i := bytes.LastIndexByte(stat, ')')
		return i >= 0 && i+2 < len(stat) && stat[i+2] == 'Z'
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return true
	}
	return p.Signal(syscall.Signal(0)) != nil
}

// requireGone fails the test unless pid is gone within a few seconds, and
// kills it either way so a failing run leaves nothing behind.
func requireGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !processGone(pid) {
		if time.Now().After(deadline) {
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
			}
			t.Fatalf("grandchild %d outlived the run", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// shortWaitDelay bounds a grouped run's wait for held pipes at a second, so a
// test proving the bound does not spend five.
func shortWaitDelay(t *testing.T) time.Duration {
	t.Helper()
	prev := groupWaitDelay
	groupWaitDelay = time.Second
	t.Cleanup(func() { groupWaitDelay = prev })
	return groupWaitDelay
}

// A deadline kills the whole tree a bounded run started, not only its root:
// a grandchild left alive holds the output pipe open and Wait never returns,
// which is a mutant's suite hanging a worker forever with no CPU spent.
func TestRunOutputBoundedKillsTheWholeTreeAtTheDeadline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process groups are a unix notion")
	}
	delay := shortWaitDelay(t)
	const timeout = 500 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out := newPidOnFirstLine()

	start := time.Now()
	r := RunOutputBounded(ctx, t.TempDir(), nil, out, 0, "sh", "-c", holdsStdout)
	elapsed := time.Since(start)

	pid := out.awaitPid(t)
	if r.Ok() {
		t.Fatal("a run killed at its deadline reported success")
	}
	if limit := timeout + delay + 2*time.Second; elapsed > limit {
		t.Errorf("the run took %s, past its deadline plus the wait delay (%s)", elapsed, limit)
	}
	requireGone(t, pid)
}

// A cancelled run — the interrupt a Ctrl-C delivers through the command's
// signal context — reaches the whole group the child leads.
func TestRunOutputBoundedKillsTheWholeTreeOnCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process groups are a unix notion")
	}
	shortWaitDelay(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := newPidOnFirstLine()

	done := make(chan Result, 1)
	go func() {
		done <- RunOutputBounded(ctx, t.TempDir(), nil, out, 0, "sh", "-c", holdsStdout)
	}()
	var pid int
	select {
	case pid = <-out.pid:
	case <-time.After(10 * time.Second):
		t.Fatal("the child never printed its grandchild's pid")
	}
	cancel()

	select {
	case r := <-done:
		if r.Ok() {
			t.Fatal("a cancelled run reported success")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run did not return after its context was cancelled")
	}
	requireGone(t, pid)
}

// A child that exits zero while a grandchild still holds its stdout is a
// success, not a failure: the wait delay cuts the output copy short, and
// that is recorded beside the exit status rather than replacing it. The
// grandchild is killed with the group, since nothing else would stop it.
func TestRunOutputBoundedKeepsAZeroExitWhenAGrandchildHoldsTheOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process groups are a unix notion")
	}
	delay := shortWaitDelay(t)
	out := newPidOnFirstLine()

	start := time.Now()
	r := RunOutputBounded(context.Background(), t.TempDir(), nil, out, 0, "sh", "-c", "sleep 300 & echo $!")
	elapsed := time.Since(start)

	pid := out.awaitPid(t)
	if !r.Ok() {
		t.Errorf("a child that exited zero reported %v", r.Err)
	}
	if !r.OutputHeldOpen {
		t.Error("OutputHeldOpen is false, though the grandchild held stdout past the wait delay")
	}
	if limit := delay + 2*time.Second; elapsed > limit {
		t.Errorf("the run took %s, past the wait delay (%s)", elapsed, limit)
	}
	requireGone(t, pid)
}

// killOnCleanup stops a process a test deliberately leaves running.
func killOnCleanup(t *testing.T, pid int) {
	t.Helper()
	t.Cleanup(func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	})
}

// A setup may leave a server running for the checks, and one that kept the
// command's output is not waited on past the wait delay nor killed at it, in
// whichever group it runs.
func TestRunForegroundIsolatedEnvReturnsAndLeavesABackgroundProcessRunning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the background process is a unix shell's")
	}
	delay := shortWaitDelay(t)
	for _, terminal := range []bool{true, false} {
		withTerminal(t, terminal)
		out := newPidOnFirstLine()

		start := time.Now()
		r := RunForegroundIsolatedEnv(context.Background(), t.TempDir(), []string{"PATH=" + os.Getenv("PATH")}, out, "sh", "-c", "sleep 30 & echo $!")
		elapsed := time.Since(start)

		pid := out.awaitPid(t)
		killOnCleanup(t, pid)
		if !r.Ok() || !r.OutputHeldOpen {
			t.Errorf("terminal %v: err = %v, OutputHeldOpen = %v, want a success whose output was held open", terminal, r.Err, r.OutputHeldOpen)
		}
		if limit := delay + 2*time.Second; elapsed > limit {
			t.Errorf("terminal %v: the run took %s, past the wait delay (%s)", terminal, elapsed, limit)
		}
		// A kill sent as the run returned has taken effect by then.
		time.Sleep(100 * time.Millisecond)
		if processGone(pid) {
			t.Errorf("terminal %v: the background process was stopped with the command that started it", terminal)
		}
	}
}

// Cancelling ends the wait whoever holds the pipe. With no terminal it reaches
// what the command started too, so nothing of it runs beside the next command.
func TestRunForegroundIsolatedEnvReturnsOnCancelAndWithNoTerminalKillsTheWholeTree(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the grandchild is a unix shell's")
	}
	shortWaitDelay(t)
	for _, terminal := range []bool{true, false} {
		withTerminal(t, terminal)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		out := newPidOnFirstLine()

		done := make(chan Result, 1)
		go func() {
			done <- RunForegroundIsolatedEnv(ctx, t.TempDir(), []string{"PATH=" + os.Getenv("PATH")}, out, "sh", "-c", holdsStdout)
		}()
		var pid int
		select {
		case pid = <-out.pid:
			killOnCleanup(t, pid)
		case <-time.After(10 * time.Second):
			t.Fatal("the child never printed its grandchild's pid")
		}
		cancel()

		select {
		case r := <-done:
			if r.Ok() {
				t.Errorf("terminal %v: a cancelled run reported success", terminal)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("terminal %v: the run did not return after its context was cancelled", terminal)
		}
		if !terminal {
			requireGone(t, pid)
		}
	}
}

// A group with no members left when the kill lands — the child exited on its
// own between the deadline and the signal — answers os.ErrProcessDone, which
// os/exec reads as a cancellation that found nothing to kill rather than as a
// failure of its own.
func TestKillGroupOfAnAlreadyExitedGroupReportsProcessDone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process groups are a unix notion")
	}
	cmd := exec.Command("true")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Run(); err != nil {
		t.Fatalf("running the throwaway child: %v", err)
	}

	if err := killGroup(cmd.Process.Pid); !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("killGroup(%d) of an already-exited group = %v, want os.ErrProcessDone", cmd.Process.Pid, err)
	}
}

func TestRunQuietInputFeedsTheCommandItsStdin(t *testing.T) {
	r := RunQuietInput(context.Background(), t.TempDir(), strings.NewReader("a\nb\n"), "cat")
	if !r.Ok() || r.Output != "a\nb\n" {
		t.Fatalf("Output = %q, Err = %v", r.Output, r.Err)
	}
}
