// Package app is the lydite command line: its commands, the App that runs
// them, and the way a command's outcome becomes a process exit code.
package app

import (
	"context"
	"errors"
	"os"

	cli "go.vipengele.org/cli/core"
	"go.vipengele.org/cli/core/buildinfo"
	"go.vipengele.org/cli/spec"
	"go.vipengele.org/update"
	"go.vipengele.org/update/updatecmd"

	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/selfupdate"
	"lydite/lydite/internal/ui"
)

// version is the running binary's release version as the release build
// stamps it — "1.2.3", without the "v" — or "dev" for a build from source.
// Run sets it; the documents a command writes record it.
var version = "dev"

// Run executes the lydite command line for a binary built as buildVersion,
// from commit, on date, and returns the process exit code. An empty commit or
// date is read from the build's own VCS stamp, when it has one.
func Run(buildVersion, commit, date string) int {
	version = buildVersion
	return newApp(buildInfo(buildVersion, commit, date), commands()...).Execute()
}

// buildInfo is what `lydite version` prints. A release version is given the
// "v" its tag carries, so `version --json` names the tag an update selected —
// which is what the update command's preflight of a downloaded binary checks.
func buildInfo(buildVersion, commit, date string) buildinfo.Info {
	info := buildinfo.Read()
	if buildVersion != "dev" {
		info.Version = selfupdate.New(buildVersion).Version
	}
	if commit != "" {
		info.Commit = commit
	}
	if date != "" {
		info.Date = date
	}
	return info
}

// commands is lydite's own commands, in the order its help lists them. The
// App adds `update` after them and owns `version`.
func commands() []*spec.Command {
	return []*spec.Command{
		newScanCmd(),
		newTestCmd(),
		newMutationCmd(),
		newReviewCmd(),
		newPublishCmd(),
		newThreadsCmd(),
		newClearanceCmd(),
		newReleaseCmd(),
		newReportCmd(),
		newRemovedCoverageCmd(),
	}
}

// newApp is the lydite App for a binary described by info, running cmds and
// the update command.
//
// A verdict's exit code is lydite's own: 1 fails, 3 is incomplete, 4 refers.
// 2 is a command line lydite does not accept, and 130 an interrupted run.
func newApp(info buildinfo.Info, cmds ...*spec.Command) *cli.App {
	upd := selfupdate.New(info.Version)
	opts := []cli.Option{
		cli.WithBuildInfo(info),
		cli.WithJSON(),
		cli.WithNoColor(),
		cli.WithExitCodeAs(func(e ui.ExitError) int { return e.Code }),
	}
	opts = append(opts, updateCheck(upd)...)
	app := cli.New(selfupdate.Identity, opts...)
	for _, cmd := range cmds {
		app.Add(verdicts(cmd))
	}
	for _, cmd := range updatecmd.Commands(upd) {
		app.Add(cmd)
	}
	return app
}

// updateCheck is the background update check around every command, as the
// hooks of the update library run it: never for a version that is not a
// release, with CI set, with a standard error that is not a terminal, with
// LYDITE_NO_UPDATE_CHECK set, or more than once a day; and never for longer
// than the library's own short wait at the end of a run.
//
// Its notice is written only after a run that succeeded. A run that failed,
// referred or was cut short has already said so on its last line, and a
// notice beneath that line would bury the verdict: its check is abandoned
// instead, with nothing written.
//
// A Config the library refuses runs no check, since a check never fails a
// command.
func updateCheck(cfg update.Config) []cli.Option {
	pre, post, err := cfg.UpdateCheckHooks()
	if err != nil {
		return nil
	}
	return []cli.Option{cli.WithPreRun(pre), cli.WithPostRun(afterSuccess(post))}
}

// afterSuccess is post, handed a context already cancelled when the run it
// follows returned an error — which the update library's post-run hook reads
// as a check to abandon with nothing written.
func afterSuccess(post cli.PostRunHook) cli.PostRunHook {
	return func(ctx context.Context, inv *spec.Invocation, cmd spec.CommandInfo, runErr error) error {
		if runErr != nil {
			abandoned, cancel := context.WithCancel(ctx)
			cancel()
			return post(abandoned, inv, cmd, runErr)
		}
		return post(ctx, inv, cmd, nil)
	}
}

// verdicts is cmd and its subcommands, with a run function's ui.ExitError
// marked as already reported.
//
// A command that reached a verdict has already printed it, and its last line
// said what happened. Restating that as "lydite: exit status N" would report
// a referral — which asserts nothing is wrong — as a malfunction of the tool,
// so the error reaches the App only for its exit code.
func verdicts(cmd *spec.Command) *spec.Command {
	c := *cmd
	if run := cmd.Run; run != nil {
		c.Run = func(ctx context.Context, inv *spec.Invocation) error {
			err := run(ctx, inv)
			var exit ui.ExitError
			if errors.As(err, &exit) {
				return spec.Reported(err)
			}
			return err
		}
	}
	c.Commands = make([]*spec.Command, len(cmd.Commands))
	for i, sub := range cmd.Commands {
		c.Commands[i] = verdicts(sub)
	}
	return &c
}

// streamDiagnostics keeps stdout free for the report.
//
// Scanners stream their findings live, which is what a developer watching a
// run wants and what the CI log captures. Under --json stdout carries a
// document, so that stream moves to stderr rather than being silenced —
// losing the findings would be a worse trade than losing their placement.
func streamDiagnostics(asJSON bool) {
	if asJSON {
		executil.StreamTo(os.Stderr)
	}
}

// baseBranchUsage documents --base-branch identically wherever it appears.
//
// Every command that measures a change against "before it" resolves the same
// merge-base, so they must agree on which branch that is — a scan and a
// coverage gate disagreeing about what this change contains is worse than
// either being wrong alone. One string, so the three cannot drift.
const baseBranchUsage = "branch on origin the change is measured against; " +
	"discovered from origin/HEAD, else whichever of main and master origin has"
