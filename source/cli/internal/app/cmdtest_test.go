package app

import (
	"bytes"
	"context"
	"os"

	cli "go.vipengele.org/cli/core"
	"go.vipengele.org/cli/spec"
)

// cmdRun is what one execution of a command left behind: both streams, kept
// apart so a diagnostic on stdout is never hidden by one merged buffer, the
// exit code the App returned, and the error the run function returned.
type cmdRun struct {
	Stdout string
	Stderr string
	Code   int
	Err    error
}

// executeCmd runs cmd as the one command of a minimal lydite App, taking the
// standard --json and --no-color flags, against args — which name cmd first,
// as a command line names it after the binary.
//
// Every run function in the tree receives a context cancelled when ctx is, and
// the error the one that ran returned is kept: the App folds that error into an
// exit code, and a test asserting on what a command returned — an exit error's
// own code, a cancellation — needs the error itself.
func executeCmd(ctx context.Context, cmd *spec.Command, args ...string) cmdRun {
	var run cmdRun
	app := cli.New(spec.Identity{Name: "lydite"}, cli.WithJSON(), cli.WithNoColor())
	app.Add(observed(ctx, cmd, &run.Err))
	var out, errOut bytes.Buffer
	run.Code = app.ExecuteArgs(&spec.Env{
		Stdout:    &out,
		Stderr:    &errOut,
		LookupEnv: os.LookupEnv,
	}, args)
	run.Stdout, run.Stderr = out.String(), errOut.String()
	return run
}

// observed is a copy of cmd and its subcommands whose run functions receive a
// context cancelled when ctx is, and record the error they return in *err.
func observed(ctx context.Context, cmd *spec.Command, err *error) *spec.Command {
	c := *cmd
	if run := cmd.Run; run != nil {
		c.Run = func(runCtx context.Context, inv *spec.Invocation) error {
			runCtx, cancel := context.WithCancel(runCtx)
			defer cancel()
			// AfterFunc calls cancel on a goroutine of its own even for a ctx
			// already done, which the run could otherwise start ahead of.
			if ctx.Err() != nil {
				cancel()
			}
			stop := context.AfterFunc(ctx, cancel)
			defer stop()
			*err = run(runCtx, inv)
			return *err
		}
	}
	c.Commands = make([]*spec.Command, len(cmd.Commands))
	for i, sub := range cmd.Commands {
		c.Commands[i] = observed(ctx, sub, err)
	}
	return &c
}
