package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	cli "go.vipengele.org/cli/core"
	"go.vipengele.org/cli/spec"
	"go.vipengele.org/filelock"
	"go.vipengele.org/update"

	"lydite/lydite/internal/selfupdate"
	"lydite/lydite/internal/ui"
)

// A command line one of lydite's own commands refuses exits 2 — an unknown
// flag, a flag value its type rejects, a flag missing its value, an argument a
// command takes none of — and says why on stderr, never on stdout.
func TestRealCommandUsageExitsTwo(t *testing.T) {
	for _, tc := range []struct {
		name string
		cmd  *spec.Command
		args []string
	}{
		{name: "unknown flag", cmd: newScanCmd(), args: []string{"scan", "--no-such-flag"}},
		{name: "bad duration", cmd: newMutationCmd(), args: []string{"mutation", "--timeout", "soon"}},
		{name: "missing value", cmd: newReviewCmd(), args: []string{"review", "compare", "--dir"}},
		{name: "unexpected argument", cmd: newScanCmd(), args: []string{"scan", "extra"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := executeCmd(t.Context(), tc.cmd, tc.args...)
			if run.Code != 2 {
				t.Errorf("exit code = %d, want 2\nstderr: %s", run.Code, run.Stderr)
			}
			if run.Stdout != "" {
				t.Errorf("stdout = %q, want nothing", run.Stdout)
			}
			if !strings.HasPrefix(run.Stderr, "lydite: ") {
				t.Errorf("stderr = %q, want the refusal prefixed with the binary's name", run.Stderr)
			}
			if run.Err != nil {
				t.Errorf("run function returned %v, want it never called", run.Err)
			}
		})
	}
}

// A verdict keeps its code and its silence however deep the command that
// reached it is, and however the error carrying it was wrapped.
func TestNestedAndWrappedVerdicts(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code int
	}{
		{name: "refer", err: ui.ExitError{Code: ui.ExitRefer}, code: ui.ExitRefer},
		{name: "wrapped refer", err: fmt.Errorf("deciding: %w", ui.ExitError{Code: ui.ExitRefer}), code: ui.ExitRefer},
		{name: "incomplete", err: ui.ExitError{Code: ui.ExitIncomplete}, code: ui.ExitIncomplete},
		{name: "fail", err: ui.ExitError{Code: ui.ExitFail}, code: ui.ExitFail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := &spec.Command{
				Name:     "outer",
				Summary:  "hold a subcommand",
				Commands: []*spec.Command{returning(tc.err)},
			}
			run := executeCmd(t.Context(), parent, "outer", "probe")
			if run.Code != tc.code {
				t.Errorf("exit code = %d, want %d", run.Code, tc.code)
			}
			if run.Stderr != "" {
				t.Errorf("stderr = %q, want nothing beneath the verdict", run.Stderr)
			}
		})
	}
}

// memoryState is an update.StateStore holding its State in memory.
type memoryState struct {
	mu sync.Mutex
	st update.State
}

func (s *memoryState) Load(context.Context) (update.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st, nil
}

func (s *memoryState) Save(_ context.Context, st update.State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st = st
	return nil
}

// releasedSource answers every query with one release.
type releasedSource struct{ tag string }

func (s releasedSource) Latest(context.Context, update.Channel) (update.Release, error) {
	return update.Release{Tag: s.tag}, nil
}

// announcingConfig is lydite's update configuration for a release build, run
// interactively outside CI, whose check finds a newer release at once and
// already knows of it from an earlier run — so a notice is due on every run
// the hooks do not abandon.
func announcingConfig(t *testing.T) update.Config {
	t.Helper()
	cfg := selfupdate.New("1.0.0")
	cfg.Source = releasedSource{tag: "v9.9.9"}
	cfg.StateStore = &memoryState{st: update.State{LatestVersion: "v9.9.9"}}
	cfg.Locker = filelock.NewNoop()
	cfg.StateDir = t.TempDir()
	cfg.Getenv = func(string) string { return "" }
	cfg.IsTerminal = func() bool { return true }
	cfg.InContainer = func() bool { return false }
	cfg.Executable = func() (string, error) { return "", errors.New("no executable to inspect") }
	cfg.Now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	cfg.CheckWait = 2 * time.Second
	return cfg
}

// announcingApp runs cmd as newApp runs a command — its verdicts reported by
// exit code alone, and updateCheck around it — under an update configuration
// whose check always has a notice to write. newApp derives its configuration
// from the build's version, which never checks outside a release.
func announcingApp(t *testing.T, cmd *spec.Command) *cli.App {
	t.Helper()
	check := updateCheck(announcingConfig(t))
	if len(check) == 0 {
		t.Fatal("updateCheck refused the configuration, so no check runs")
	}
	opts := append([]cli.Option{cli.WithExitCodeAs(func(e ui.ExitError) int { return e.Code })}, check...)
	app := cli.New(selfupdate.Identity, opts...)
	app.Add(verdicts(cmd))
	return app
}

// The update notice follows a run that succeeded, and never one that referred,
// failed, came out incomplete, malfunctioned or was refused: a verdict or an
// error is the last line such a run writes.
func TestUpdateNoticeOnlyAfterSuccess(t *testing.T) {
	const notice = "lydite v9.9.9 is available (you're on v1.0.0)"
	for _, tc := range []struct {
		name       string
		err        error
		args       []string
		code       int
		wantStderr string
	}{
		{name: "refer", err: ui.ExitError{Code: ui.ExitRefer}, code: ui.ExitRefer},
		{name: "fail", err: ui.ExitError{Code: ui.ExitFail}, code: ui.ExitFail},
		{name: "incomplete", err: ui.ExitError{Code: ui.ExitIncomplete}, code: ui.ExitIncomplete},
		{name: "a malfunction", err: errors.New("boom"), code: 1, wantStderr: "lydite: boom\n"},
		{name: "a refused command line", args: []string{"--no-such-flag"}, code: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := announcingApp(t, returning(tc.err)).ExecuteArgs(&spec.Env{
				Stdout:    &out,
				Stderr:    &errOut,
				LookupEnv: os.LookupEnv,
			}, append([]string{"probe"}, tc.args...))
			if code != tc.code {
				t.Errorf("exit code = %d, want %d\nstderr: %s", code, tc.code, errOut.String())
			}
			if strings.Contains(errOut.String(), notice) || strings.Contains(out.String(), notice) {
				t.Errorf("an update notice followed a run that did not succeed:\nstdout: %s\nstderr: %s", out.String(), errOut.String())
			}
			if tc.wantStderr != "" && errOut.String() != tc.wantStderr {
				t.Errorf("stderr = %q, want %q", errOut.String(), tc.wantStderr)
			}
		})
	}

	// The same configuration announces after a success, so the runs above
	// wrote no notice because they did not succeed, not because none was due.
	t.Run("success", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := announcingApp(t, returning(nil)).ExecuteArgs(&spec.Env{
			Stdout:    &out,
			Stderr:    &errOut,
			LookupEnv: os.LookupEnv,
		}, []string{"probe"})
		if code != ui.ExitPass {
			t.Fatalf("exit code = %d, want %d\nstderr: %s", code, ui.ExitPass, errOut.String())
		}
		if !strings.Contains(errOut.String(), notice) {
			t.Errorf("stderr = %q, want the update notice", errOut.String())
		}
	})
}
