package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.vipengele.org/cli/core/buildinfo"
	"go.vipengele.org/cli/spec"

	"lydite/lydite/internal/ui"
)

// returning is a command whose run function returns err.
func returning(err error) *spec.Command {
	return &spec.Command{
		Name:    "probe",
		Summary: "return an error",
		Run:     func(context.Context, *spec.Invocation) error { return err },
	}
}

// A verdict exits with its own code and prints nothing beneath the line that
// already stated it; any other error is printed and exits 1.
func TestAppExitCodes(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		code       int
		wantStderr string
	}{
		{name: "pass", err: nil, code: ui.ExitPass},
		{name: "fail", err: ui.ExitError{Code: ui.ExitFail}, code: ui.ExitFail},
		{name: "incomplete", err: ui.ExitError{Code: ui.ExitIncomplete}, code: ui.ExitIncomplete},
		{name: "refer", err: ui.ExitError{Code: ui.ExitRefer}, code: ui.ExitRefer},
		{name: "a malfunction", err: errors.New("boom"), code: 1, wantStderr: "lydite: boom\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := executeCmd(t.Context(), returning(tc.err), "probe")
			if run.Code != tc.code {
				t.Errorf("exit code = %d, want %d", run.Code, tc.code)
			}
			if run.Stderr != tc.wantStderr {
				t.Errorf("stderr = %q, want %q", run.Stderr, tc.wantStderr)
			}
		})
	}
}

// A command line lydite does not accept exits 2, the code no verdict takes.
func TestAppUsageExitsTwo(t *testing.T) {
	run := executeCmd(t.Context(), returning(nil), "probe", "--no-such-flag")
	if run.Code != 2 {
		t.Errorf("exit code = %d, want 2\nstderr: %s", run.Code, run.Stderr)
	}
}

// Every command takes the standard --json and --no-color, the version command
// the App owns among them.
func TestAppStandardFlags(t *testing.T) {
	run := executeCmd(t.Context(), returning(nil), "version", "--json", "--no-color")
	if run.Code != 0 {
		t.Fatalf("exit code = %d, want 0\nstderr: %s", run.Code, run.Stderr)
	}
	if !strings.Contains(run.Stdout, `"version": "dev"`) {
		t.Errorf("version --json = %s, want the build's version", run.Stdout)
	}
	run = executeCmd(t.Context(), returning(nil), "probe", "--json", "--no-color")
	if run.Code != 0 {
		t.Errorf("exit code = %d, want 0\nstderr: %s", run.Code, run.Stderr)
	}
}

// A release version is printed with the "v" its tag carries, since the update
// command's preflight compares a downloaded binary's version with the tag.
func TestBuildInfo(t *testing.T) {
	info := buildInfo("1.2.3", "0123abcdef0123abcdef", "2026-01-02T03:04:05Z")
	want := buildinfo.Info{Version: "v1.2.3", Commit: "0123abcdef0123abcdef", Date: "2026-01-02T03:04:05Z"}
	if info.Version != want.Version || info.Commit != want.Commit || info.Date != want.Date {
		t.Errorf("buildInfo = %+v, want %+v", info, want)
	}
}

// The update notice is written after a run that succeeded and never beneath a
// verdict or an error: the post-run hook then sees a context already done.
func TestAfterSuccess(t *testing.T) {
	var done []bool
	post := afterSuccess(func(ctx context.Context, _ *spec.Invocation, _ spec.CommandInfo, _ error) error {
		done = append(done, ctx.Err() != nil)
		return nil
	})
	info := spec.NewCommandInfo([]string{"lydite", "scan"}, nil)
	_ = post(t.Context(), &spec.Invocation{}, info, nil)
	_ = post(t.Context(), &spec.Invocation{}, info, ui.ExitError{Code: ui.ExitRefer})
	_ = post(t.Context(), &spec.Invocation{}, info, errors.New("boom"))
	if want := []bool{false, true, true}; len(done) != 3 || done[0] != want[0] || done[1] != want[1] || done[2] != want[2] {
		t.Errorf("context done after (success, refer, error) = %v, want %v", done, want)
	}
}
