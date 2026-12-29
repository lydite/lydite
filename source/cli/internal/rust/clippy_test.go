package rust

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/fixture"
)

// crateUnderClippy is the crate the captured report names, materialised.
func crateUnderClippy(t *testing.T) string {
	t.Helper()
	return fixture.Tree(t, "testdata/clippyprobe")
}

// clippyFixture is cargo's real NDJSON from `cargo clippy --all-targets
// --message-format json` over a crate with a lib and a test target, captured
// from the pinned toolchain rather than written by hand.
func clippyFixture(t *testing.T) []clippyMessage {
	t.Helper()
	data, err := os.ReadFile("testdata/clippy.ndjson")
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	return decodeClippy(strings.NewReader(string(data)))
}

func TestClippyReportsEachLintOnceWhenCargoEmitsItPerTarget(t *testing.T) {
	messages := clippyFixture(t)
	var diagnostics int
	for _, m := range messages {
		if m.Reason == "compiler-message" {
			diagnostics++
		}
	}
	if diagnostics != 4 {
		t.Fatalf("fixture holds %d diagnostics, want the 4 cargo emits for 2 lints", diagnostics)
	}

	got := clippyFindings(crateUnderClippy(t), messages)
	if len(got) != 2 {
		t.Fatalf("clippyFindings gave %d claims, want 2 — cargo compiles the crate as a library and as its own test harness and reports every lint under both", len(got))
	}
	for _, f := range got {
		if f.Ordinal != 0 {
			t.Errorf("%s got ordinal %d: the copies must be collapsed before numbering, or two real claims of one rule on one line become indistinguishable from a double-emit", f.Rule, f.Ordinal)
		}
	}
}

func TestClippyDistinguishesTwoLintsOfOneRule(t *testing.T) {
	// Two genuinely distinct claims: one rule, one file, different lines. The
	// collapse keys on the span as well as the rule, so neither is lost.
	messages := []clippyMessage{
		clippyMessageOf("clippy::ptr_arg", "src/lib.rs", 1, 13),
		clippyMessageOf("clippy::ptr_arg", "src/lib.rs", 9, 13),
	}
	got := clippyFindings(t.TempDir(), messages)
	if len(got) != 2 {
		t.Fatalf("clippyFindings gave %d claims, want 2 — a rule firing twice in one file is two claims", len(got))
	}
	// Their site is the rule with the source text it fired on, which is the
	// same text for both here. The ordinal is the whole of what keeps them
	// apart; without it they hash alike and finding.Set drops one.
	if got[0].Fingerprint() == got[1].Fingerprint() {
		t.Error("the two claims share a fingerprint, so the second is dropped as a duplicate")
	}
}

func TestClippyReadsTheRealReport(t *testing.T) {
	got := clippyFindings(crateUnderClippy(t), clippyFixture(t))
	if len(got) != 2 {
		t.Fatalf("got %d claims, want 2", len(got))
	}
	first := got[0]
	if first.Gate != "cargo clippy" {
		t.Errorf("gate = %q, want cargo clippy", first.Gate)
	}
	if first.Rule != "clippy::ptr_arg" {
		t.Errorf("rule = %q, want clippy::ptr_arg", first.Rule)
	}
	if first.Path != "src/lib.rs" {
		t.Errorf("path = %q, want src/lib.rs — cargo names files from the workspace root", first.Path)
	}
	if first.Line != 1 {
		t.Errorf("line = %d, want 1", first.Line)
	}
	if first.Severity != "error" {
		t.Errorf("severity = %q, want error — clippy's own word, carried unchanged", first.Severity)
	}
	if !strings.Contains(first.Message, "&Vec") {
		t.Errorf("message = %q, want clippy's own wording", first.Message)
	}
	if len(first.Detail) == 0 || !strings.Contains(strings.Join(first.Detail, "\n"), "--> src/lib.rs:1:13") {
		t.Errorf("detail = %q, want the diagnostic cargo renders", first.Detail)
	}
}

func TestClippyLocatesAClaimAtItsPrimarySpan(t *testing.T) {
	// A secondary span points at context the author is not being asked to
	// change — the definition a call violates — so a claim located there
	// would put a review thread on innocent code.
	m := clippyMessageOf("clippy::needless_range_loop", "src/lib.rs", 3, 14)
	m.Message.Spans = append([]clippySpan{{FileName: "src/other.rs", LineStart: 99, IsPrimary: false}}, m.Message.Spans...)
	got := clippyFindings(t.TempDir(), []clippyMessage{m})
	if len(got) != 1 {
		t.Fatalf("got %d claims, want 1", len(got))
	}
	if got[0].Path != "src/lib.rs" || got[0].Line != 3 {
		t.Errorf("located at %s:%d, want src/lib.rs:3 — the primary span", got[0].Path, got[0].Line)
	}
}

func TestClippyKeepsADiagnosticWhoseRuleItDoesNotRecognise(t *testing.T) {
	// A rustc diagnostic with no clippy lint name, and a lint lydite has
	// never heard of. Both are reported: a parser that drops what it does not
	// recognise is how a gate stops gating.
	unnamed := clippyMessageOf("", "src/lib.rs", 4, 1)
	unnamed.Message.Code = nil
	got := clippyFindings(t.TempDir(), []clippyMessage{
		unnamed,
		clippyMessageOf("clippy::a_lint_from_a_later_toolchain", "src/lib.rs", 5, 1),
	})
	if len(got) != 2 {
		t.Fatalf("got %d claims, want 2 — neither an unnamed diagnostic nor an unknown lint may be dropped", len(got))
	}
}

func TestClippySkipsADiagnosticThatLocatesNothing(t *testing.T) {
	// cargo's build summary ("could not compile") carries no span. It is the
	// reason the row fails, and cargo's exit status is what reports it; a
	// claim on line zero of the crate root is one nothing can anchor.
	spanless := clippyMessageOf("", "", 0, 0)
	spanless.Message.Spans = nil
	if got := clippyFindings(t.TempDir(), []clippyMessage{spanless}); len(got) != 0 {
		t.Fatalf("got %d claims, want none", len(got))
	}
}

func TestDecodeClippySkipsOnlyTheMalformedLine(t *testing.T) {
	// A build script printing to stdout puts its own text into this stream.
	// A decoder that stopped there would cost the run every finding after it,
	// which is how a gate stops gating.
	msg := func(name string) string {
		return `{"reason":"compiler-message","message":{"message":"` + name +
			`","spans":[{"file_name":"a.rs","line_start":1,"is_primary":true}]}}`
	}
	stream := msg("first") + "\n" +
		"a build script wrote this\n" +
		msg("second") + "\n"
	got := decodeClippy(strings.NewReader(stream))
	if len(got) != 2 {
		t.Fatalf("got %d messages, want the 2 that parsed either side of the bad line", len(got))
	}
	if got[1].Message.Message != "second" {
		t.Errorf("second message = %q, want the one after the malformed line", got[1].Message.Message)
	}
}

func TestDecodeClippySkipsALineOverTheCap(t *testing.T) {
	// A line too long to buffer is skipped like any other unreadable one, and
	// the stream is still read to the end.
	huge := `{"reason":"compiler-message","message":{"message":"` + strings.Repeat("x", maxNDJSONLine) + `"}}`
	stream := huge + "\n" +
		`{"reason":"compiler-message","message":{"message":"after","spans":[{"file_name":"a.rs","line_start":1,"is_primary":true}]}}` + "\n"
	got := decodeClippy(strings.NewReader(stream))
	if len(got) != 1 || got[0].Message.Message != "after" {
		t.Fatalf("got %d messages, want the one after the oversized line", len(got))
	}
}

// clippyMessageOf is a diagnostic with one primary span, for the cases a
// captured report does not contain.
func clippyMessageOf(rule, file string, line, col int) clippyMessage {
	m := clippyMessage{Reason: "compiler-message", Message: &clippyDiagnostic{}}
	if rule != "" {
		m.Message.Code = &struct {
			Code string `json:"code"`
		}{Code: rule}
	}
	m.Message.Level = "error"
	m.Message.Message = "a lint"
	m.Message.Spans = []clippySpan{{FileName: file, LineStart: line, ColumnStart: col, IsPrimary: true}}
	return m
}

func TestClippyArgvIsOneJSONRunOverTheLints(t *testing.T) {
	// One run decides the row and carries the data, so the format flag and the
	// `-D warnings` that makes a lint fatal are on the same invocation: a
	// verdict read off a run without `-D warnings` passes a crate full of
	// lints, and findings read off a run without --message-format do not exist.
	got := strings.Join(clippyArgv(), " ")
	if got != "clippy --all-targets --message-format json --color never -- -D warnings" {
		t.Errorf("argv = %q", got)
	}
	// --all-targets is what compiles the crate as its own test harness, which
	// is where the double emission clippyFindings collapses comes from.
	if !slices.Contains(clippyArgv(), "--all-targets") {
		t.Errorf("argv = %q, want --all-targets", clippyArgv())
	}
}

func TestClippyPassesOnACleanReport(t *testing.T) {
	// A crate with no lints: cargo exits zero and its stream holds artefacts
	// and a build summary. Nothing is claimed and nothing is printed under the
	// row.
	r := clippyResult(crateUnderClippy(t), stdoutRun(t, "clippy-clean.ndjson"))
	if !r.Ok() {
		t.Errorf("row failed on a clean report: %v", r.Err)
	}
	if len(r.Findings) != 0 {
		t.Errorf("findings = %+v, want none", r.Findings)
	}
	if r.Detail != "" {
		t.Errorf("detail = %q, want none — report() prints it under a failing row", r.Detail)
	}
}

func TestClippyDetailIsEveryLintWithCargosOwnDiagnosticUnderIt(t *testing.T) {
	// The JSON run is the only run, so nothing cargo rendered reaches the
	// terminal on its own: what a developer reads is this Detail, and it has to
	// carry as much as the annotated source cargo would have printed.
	r := clippyResult(crateUnderClippy(t), stdoutRun(t, "clippy.ndjson"))
	if r.Ok() {
		t.Fatal("row passed a report cargo exited 101 over")
	}
	if len(r.Findings) != 2 {
		t.Fatalf("got %d claims, want 2", len(r.Findings))
	}
	if !strings.HasPrefix(r.Detail, "src/lib.rs:1  clippy::ptr_arg  ") {
		t.Errorf("detail =\n%s\nwant a claim line locating and naming the first lint", r.Detail)
	}
	if !strings.Contains(r.Detail, "\n   --> src/lib.rs:1:13") {
		t.Errorf("detail =\n%s\nwant cargo's own rendered diagnostic indented under the claim", r.Detail)
	}
}

func TestClippyDetailNamesACompileFailureRatherThanQuotingJSON(t *testing.T) {
	// A crate that will not type-check fails the row on cargo's status, and the
	// reader needs the error, not the stream it arrived in.
	r := clippyResult(fixture.Tree(t, "testdata/brokenprobe"), stdoutRun(t, "clippy-nocompile.ndjson"))
	if r.Ok() {
		t.Fatal("row passed a crate that does not compile")
	}
	if !strings.Contains(r.Detail, "cannot add `&str` to `i32`") {
		t.Errorf("detail =\n%s\nwant the compiler's own account of the error", r.Detail)
	}
	if strings.Contains(r.Detail, `{"reason"`) {
		t.Errorf("detail =\n%s\nwant the diagnostic rather than cargo's JSON", r.Detail)
	}
}

func TestClippyFailingWithNothingLocatedSaysWhatCargoSaid(t *testing.T) {
	// cargo closes a failed build with a note carrying no span, which locates
	// nothing and is therefore no claim. A row failing with empty Detail tells
	// the reader only that something went wrong.
	note := `{"reason":"compiler-message","message":{"level":"failure-note","message":"could not compile ` +
		"`probe`" + `","spans":[],"rendered":"error: could not compile ` + "`probe`" + `"}}`
	r := clippyResult(t.TempDir(), executil.Result{
		Output: note + "\n" + note + "\n",
		Err:    fmt.Errorf("exit status 101"),
	})
	if len(r.Findings) != 0 {
		t.Fatalf("got %d claims, want none — a diagnostic with no span locates nothing", len(r.Findings))
	}
	// Emitted once per target, and one failure is one line.
	if r.Detail != "error: could not compile `probe`\n" {
		t.Errorf("detail = %q, want cargo's spanless note, stated once", r.Detail)
	}
}

func TestClippyFailingWithAnUnreadableReportNamesTheExitStatus(t *testing.T) {
	// cargo can fail before it writes a diagnostic at all — an unresolvable
	// manifest, a toolchain it could not launch. The status is then the whole
	// of what is known, and saying it beats a bare failing row.
	r := clippyResult(t.TempDir(), executil.Result{
		Output: "not json at all\n",
		Err:    fmt.Errorf("exit status 101"),
	})
	if !strings.Contains(r.Detail, "exit status 101") {
		t.Errorf("detail = %q, want the status cargo exited with", r.Detail)
	}
}

// A build script that dies leaves the JSON stream without a diagnostic: the
// library it could not find is named on cargo's stderr alone.
func TestClippyNamesTheSystemLibraryABuildScriptCouldNotFind(t *testing.T) {
	stderr, err := os.ReadFile("testdata/clippy-nolibrary.stderr")
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	run := stdoutRun(t, "clippy-nolibrary.ndjson")
	run.Stderr = string(stderr)
	r := clippyResult(t.TempDir(), run)
	if !strings.HasPrefix(r.Detail, "error: failed to run custom build command for `glib-sys") {
		t.Errorf("detail =\n%s\nwant it to begin at cargo's error", r.Detail)
	}
	if !strings.Contains(r.Detail, "The system library `glib-2.0` required by crate `glib-sys` was not found.") {
		t.Errorf("detail =\n%s\nwant the missing library named", r.Detail)
	}
	if !r.Crashed {
		t.Error("a build that did not finish is reported as a whole answer")
	}
}

// What stopped a build script stands wherever the script printed it: in a
// directive to cargo, above a backtrace or below one. The row names the crate and
// that line when the line stands within executil.TailLines of either end.
func TestClippyDetailNamesTheCrateAndWhatStoppedItsBuildScript(t *testing.T) {
	const died = "error: failed to run custom build command for `probe v0.1.0`"
	frames := strings.Repeat("     0: std::panicking::begin_panic\n", 3*executil.TailLines)
	for name, tc := range map[string]struct{ report, cause string }{
		"a compiler's message in a warning directive": {
			"  --- stdout\n" + strings.Repeat("  cargo:rerun-if-env-changed=CC\n", 3*executil.TailLines) +
				"  cargo:warning=src/probe.c:1:10: fatal error: zlib.h: No such file or directory\n" +
				"  --- stderr\n  error occurred in cc-rs: command did not execute successfully\n",
			"src/probe.c:1:10: fatal error: zlib.h: No such file or directory",
		},
		"a panic above its backtrace": {
			"  --- stdout\n  TARGET = Some(x86_64)\n  --- stderr\n" +
				"  thread 'main' panicked at build.rs:3:5:\n  probe needs PROBE_DIR set\n  stack backtrace:\n" + frames,
			"probe needs PROBE_DIR set",
		},
		"an error above anyhow's backtrace": {
			"  --- stderr\n  Error: missing dist/index.html\n\n  Stack backtrace:\n" + frames,
			"Error: missing dist/index.html",
		},
		"an error below a backtrace": {
			"  --- stderr\n  thread '<unnamed>' panicked at build.rs:9:9:\n  stack backtrace:\n" + frames +
				"  error: missing dist/index.html, run make web\n",
			"error: missing dist/index.html, run make web",
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := clippyResult(t.TempDir(), executil.Result{
				Stderr: "   Compiling probe v0.1.0\n" + died + "\n" + tc.report,
				Err:    fmt.Errorf("exit status 101"),
			})
			if !strings.HasPrefix(r.Detail, died+"\n") || !strings.Contains(r.Detail, tc.cause) {
				t.Errorf("detail =\n%s\nwant the crate first, and %q", r.Detail, tc.cause)
			}
		})
	}
}

// The row's log is written from Output, so whatever the Detail leaves out, a cause
// in the middle of a long report included, has to be there after the JSON.
func TestClippyKeepsTheWholeOfStderrForTheRowsLog(t *testing.T) {
	stderr := "   Compiling probe v0.1.0\n" +
		"warning: probe@0.1.0: a warning above the error\n" +
		"error: failed to run custom build command for `probe v0.1.0`\n" +
		strings.Repeat("  looking for probe\n", executil.TailLines) +
		"  probe needs PROBE_DIR set\n" +
		strings.Repeat("     0: std::panicking::begin_panic\n", executil.TailLines)
	run := stdoutRun(t, "clippy.ndjson")
	want := run.Output + stderr
	run.Stderr = stderr
	r := clippyResult(crateUnderClippy(t), run)
	if r.Output != want {
		t.Errorf("output =\n%s\nwant the JSON, then the whole of stderr", r.Output)
	}
	if strings.Contains(r.Detail, "PROBE_DIR") || !strings.Contains(r.Detail, "… 2 line(s) left out; the check's log") {
		t.Errorf("detail =\n%s\nwant the middle left out, and the log named for it", r.Detail)
	}
}

func TestAPassingClippyRunKeepsStderrOutOfItsLog(t *testing.T) {
	run := stdoutRun(t, "clippy.ndjson")
	run.Err, run.Stderr = nil, "warning: probe@0.1.0: using https://user:token@host\n"
	want := run.Output
	if r := clippyResult(crateUnderClippy(t), run); r.Output != want || r.Crashed {
		t.Errorf("output =\n%s\ncrashed = %t, want the JSON alone and a whole answer", r.Output, r.Crashed)
	}
}

func TestCargoReportElidesTheMiddleOfWhatDoesNotFit(t *testing.T) {
	const head, tail = executil.TailLines, executil.TailLines
	first := "error: head\n" + strings.Repeat("early\n", head-1)
	last := strings.Repeat("late\n", tail-1) + "end"
	if got := cargoReport(first+last+"\n", "error"); got != first+last {
		t.Errorf("cargoReport =\n%s\nwant the whole report", got)
	}
	want := first + "… 1 line(s) left out; the check's log holds all of them.\n" + last
	if got := cargoReport(first+"dropped\n"+last+"\n", "error"); got != want {
		t.Errorf("cargoReport =\n%s\nwant\n%s", got, want)
	}
}

// A failing run's stderr reaches the terminal whole, and the JSON reaches it
// nowhere: under --json, stdout is lydite's own document.
func TestRunClippyPrintsTheStderrOfAFailingRunAlone(t *testing.T) {
	for name, tc := range map[string]struct{ exit, want string }{
		"a failing run": {"101", "   Compiling probe\nerror: no such command\n"},
		"a passing run": {"0", ""},
	} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			script := "#!/bin/sh\necho '{}'\nprintf '   Compiling probe\\nerror: no such command\\n' >&2\nexit " + tc.exit + "\n"
			if err := os.WriteFile(filepath.Join(bin, "cargo"), []byte(script), 0o755); err != nil { // #nosec G306 -- a program the test runs
				t.Fatal(err)
			}
			stdout, stderr := captureFile(t, &os.Stdout), captureFile(t, &os.Stderr)
			r := runClippy(context.Background(), t.TempDir(), []string{"PATH=" + bin})
			if got := stderr(); got != tc.want {
				t.Errorf("stderr = %q, want %q", got, tc.want)
			}
			if got := stdout(); got != "" {
				t.Errorf("stdout = %q, want nothing", got)
			}
			if r.Name != GateClippy || r.Ok() != (tc.exit == "0") {
				t.Errorf("result = %+v, want %s with cargo's own status", r, GateClippy)
			}
		})
	}
}

// A progress bar leaves cargo's error in the middle of a line, so a component
// that forces it on must not bring it into the report.
func TestRunClippyTurnsCargosProgressBarOff(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\necho \"error: progress is $CARGO_TERM_PROGRESS_WHEN\" >&2\nexit 101\n"
	if err := os.WriteFile(filepath.Join(bin, "cargo"), []byte(script), 0o755); err != nil { // #nosec G306 -- a program the test runs
		t.Fatal(err)
	}
	captureFile(t, &os.Stderr)
	r := runClippy(context.Background(), t.TempDir(), []string{"PATH=" + bin, "CARGO_TERM_PROGRESS_WHEN=always"})
	if want := "error: progress is never"; r.Detail != want {
		t.Errorf("detail = %q, want %q", r.Detail, want)
	}
}

// captureFile points one of the process's streams at a file for the test, and
// returns a reader of what was written to it.
func captureFile(t *testing.T, stream **os.File) func() string {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stream"))
	if err != nil {
		t.Fatal(err)
	}
	original := *stream
	*stream = f
	t.Cleanup(func() { *stream = original; _ = f.Close() })
	return func() string {
		data, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

// One crate of a workspace can report a lint in the run in which another's build
// script dies, and the crates behind that script are not linted.
func TestClippyShowsADeadBuildScriptBesideWhatItLocated(t *testing.T) {
	stderr, err := os.ReadFile("testdata/clippy-nolibrary.stderr")
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	note := `{"reason":"compiler-message","message":{"level":"failure-note","message":"a note","spans":[],"rendered":"a note"}}`
	for name, tc := range map[string]struct {
		run    executil.Result
		claims int
		first  string
	}{
		"a lint": {stdoutRun(t, "clippy.ndjson"), 2, "src/lib.rs:1  clippy::ptr_arg  "},
		"a note": {executil.Result{Output: note + "\n", Err: fmt.Errorf("exit status 101")}, 0, "a note\n"},
	} {
		t.Run(name, func(t *testing.T) {
			tc.run.Stderr = string(stderr)
			r := clippyResult(crateUnderClippy(t), tc.run)
			if len(r.Findings) != tc.claims || !strings.HasPrefix(r.Detail, tc.first) {
				t.Errorf("%d claims, detail =\n%s\nwant what was located first", len(r.Findings), r.Detail)
			}
			if !strings.Contains(r.Detail, "\nerror: failed to run custom build command for `glib-sys") ||
				!strings.Contains(r.Detail, "The system library `glib-2.0` required by crate `glib-sys` was not found.") {
				t.Errorf("detail =\n%s\nwant cargo's report of the build script", r.Detail)
			}
			if !r.Crashed {
				t.Error("a run that did not lint every crate is reported as a whole answer")
			}
		})
	}
}

// cargo states "could not compile" on stderr over a plain lint, which the claims
// already account for.
func TestClippyAddsNothingFromStderrToAPlainLintFailure(t *testing.T) {
	run := stdoutRun(t, "clippy.ndjson")
	want := clippyResult(crateUnderClippy(t), run).Detail
	run.Stderr = "error: could not compile `clippyprobe` (lib) due to 2 previous errors\n"
	r := clippyResult(crateUnderClippy(t), run)
	if r.Detail != want || r.Crashed {
		t.Errorf("crashed %v, detail =\n%s\nwant the lints alone:\n%s", r.Crashed, r.Detail, want)
	}
}

func TestClippyEndIsZeroForASingleLineSpan(t *testing.T) {
	// EndLine is zero for a claim about one line, so a consumer does not have
	// to tell a one-line span from a zero-length one.
	cases := []struct {
		name    string
		span    clippySpan
		wantEnd int
	}{
		{"one line", clippySpan{LineStart: 3, LineEnd: 3}, 0},
		{"no end stated", clippySpan{LineStart: 3}, 0},
		{"a real span", clippySpan{LineStart: 3, LineEnd: 7}, 7},
		{"an end before the start is not a span", clippySpan{LineStart: 7, LineEnd: 3}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := clippyEnd(tc.span); got != tc.wantEnd {
				t.Errorf("clippyEnd(%+v) = %d, want %d", tc.span, got, tc.wantEnd)
			}
		})
	}
}

func TestClippyPrimaryFallsBackToTheFirstSpan(t *testing.T) {
	// A diagnostic that marks none of its spans primary still locates
	// something, and the first is the best guess available.
	got, ok := clippyPrimary([]clippySpan{{FileName: "a.rs", LineStart: 1}, {FileName: "b.rs", LineStart: 2}})
	if !ok || got.FileName != "a.rs" {
		t.Errorf("clippyPrimary = %+v, %v, want the first span", got, ok)
	}
	if _, ok := clippyPrimary(nil); ok {
		t.Error("clippyPrimary claimed a span for a diagnostic with none")
	}
}

func TestClippyCrashesOnlyWhereItsDiagnosticsAreNotAllLints(t *testing.T) {
	// cargo exits 101 over a lint and over a crate that will not build alike,
	// so the status alone cannot say whether the claims are a whole answer. A
	// crate that does not type-check is one clippy linted none of, and a
	// history diffing its missing claims would read them as resolved.
	if broken := clippyResult(fixture.Tree(t, "testdata/brokenprobe"), stdoutRun(t, "clippy-nocompile.ndjson")); !broken.Crashed {
		t.Error("crashed = false over a crate that does not compile, want true")
	}
	if linted := clippyResult(crateUnderClippy(t), stdoutRun(t, "clippy.ndjson")); linted.Ok() || linted.Crashed {
		t.Errorf("ok %v, crashed %v; want a failing run its lints account for", linted.Ok(), linted.Crashed)
	}
	if clean := clippyResult(crateUnderClippy(t), stdoutRun(t, "clippy-clean.ndjson")); clean.Crashed {
		t.Error("crashed = true over a clean report, want false")
	}
	// No diagnostic at all: cargo failed before rustc said anything.
	unreadable := clippyResult(t.TempDir(), executil.Result{
		Output: "not json at all\n",
		Err:    fmt.Errorf("exit status 101"),
	})
	if !unreadable.Crashed {
		t.Error("crashed = false over a failing run stating no diagnostic, want true")
	}
}

func TestClippyCrashesOnAnErrorCarryingNoCode(t *testing.T) {
	// A parse error carries no code at all, and a crate that does not parse
	// is one nothing was linted in, however many lints another target raised.
	lint := `{"reason":"compiler-message","message":{"level":"error","code":{"code":"clippy::ptr_arg"},"message":"lint","spans":[],"rendered":"lint"}}`
	parse := `{"reason":"compiler-message","message":{"level":"error","code":null,"message":"expected one of","spans":[],"rendered":"expected one of"}}`
	r := clippyResult(t.TempDir(), executil.Result{
		Output: lint + "\n" + parse + "\n",
		Err:    fmt.Errorf("exit status 101"),
	})
	if !r.Crashed {
		t.Error("crashed = false beside an error with no code, want true")
	}
}

func TestRustcErrorCodeTellsAnErrorFromALint(t *testing.T) {
	for code, want := range map[string]bool{
		"E0277":            true,
		"E":                false,
		"clippy::ptr_arg":  false,
		"unused_variables": false,
		"Exx":              false,
	} {
		if got := rustcErrorCode(code); got != want {
			t.Errorf("rustcErrorCode(%q) = %v, want %v", code, got, want)
		}
	}
}
