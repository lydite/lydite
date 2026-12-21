package app

import (
	"context"
	"errors"
	"io"

	"go.vipengele.org/cli/spec"

	"lydite/lydite/internal/flow"
	publishflow "lydite/lydite/internal/flows/publish"
	"lydite/lydite/internal/runner"
	publishstages "lydite/lydite/internal/stages/publish"
	"lydite/lydite/internal/ui"
)

// newPublishCmd renders the standing pull-request comment from the documents
// one or more runs wrote.
//
// It is pure: no network, no token, and nothing about a hosting platform. What
// it emits is markdown on stdout or in a file, and posting that is a separate
// step with a separate identity. Two things follow, and both are the point. A
// developer can run it locally and read exactly what a reviewer would see. And
// refining the comment never needs a release of whatever posts it, which is
// the coupling that made every change to the human surface a two-repository
// release the last time.
func newPublishCmd() *spec.Command {
	reports := spec.StringSliceFlag("reports", "a "+runner.ReportDir+" directory to read; repeatable")
	expect := spec.StringSliceFlag("expect",
		"a command this run expected a report from; repeatable, and unmeasured when none arrived; `report` expects the full report")
	out := spec.StringFlag("out", `file to write the comment to ("-" is stdout)`, spec.Default("-"))
	base := spec.StringFlag("base", "commit the change was measured against, for the footer")
	reportURL := spec.StringFlag("report-url", "where the full report is published, linked from the comment")
	return &spec.Command{
		Name:    "publish",
		Summary: "Render the standing pull-request comment from one or more report directories",
		Description: "Render the standing pull-request comment from the report documents lydite wrote.\n\n" +
			"Each --reports directory is a " + runner.ReportDir + " directory: one per job that ran a\n" +
			"lydite command, or one for every command when they shared a scan root. Nothing is\n" +
			"posted — the markdown goes to --out, and posting it is a separate step.\n\n" +
			"--expect names the commands this run was supposed to produce a report for. One that\n" +
			"reaches no --reports directory at all renders as an unmeasured section naming it,\n" +
			"rather than being absent from the comment. The reserved name `report` is not a command:\n" +
			"with --expect report and no --report-url the comment says the full report could not be\n" +
			"produced, and with --report-url it links the report.",
		Flags: []spec.Flag{reports, expect, out, base, reportURL},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			dirs := reports.Get(inv)
			if len(dirs) == 0 && len(expect.Get(inv)) == 0 && reportURL.Get(inv) == "" {
				return errors.New("nothing to render: pass --reports <dir>, once per directory, or --expect or --report-url")
			}
			render, err := publishflow.New()
			if err != nil {
				return err
			}
			_, err = render.Run(ctx, publishflow.Params{
				Dirs:          dirs,
				Expect:        expect.Get(inv),
				Base:          base.Get(inv),
				ReportURL:     reportURL.Get(inv),
				Version:       version,
				ReadDocuments: readDocuments,
				ReadLog:       readLog,
				TailLines:     tailLines,
				Out:           out.Get(inv),
				Stdout:        inv.Env.Stdout,
			}.Inputs())
			return publishError(err)
		},
	}
}

// publishError is a run's failure as this command reports it: the stage's own
// error, not the flow's framing of it.
func publishError(err error) error {
	var failed *flow.StageError
	if errors.As(err, &failed) {
		return failed.Err
	}
	return err
}

// buildComment is the comment the publish flow renders from dirs, run exactly
// as the command runs it with the rendered body discarded.
//
// Every error it can see means the flow is miswired rather than that a
// directory could not be read — an unreadable directory is a section of the
// comment, not a failure — so it panics rather than return an empty comment a
// caller would read as one that rendered nothing.
func buildComment(dirs []string, base, reportURL string, expect ...string) ui.Comment {
	render, err := publishflow.New()
	if err != nil {
		panic(err)
	}
	r, err := render.Run(context.Background(), publishflow.Params{
		Dirs:          dirs,
		Expect:        expect,
		Base:          base,
		ReportURL:     reportURL,
		Version:       version,
		ReadDocuments: readDocuments,
		ReadLog:       readLog,
		TailLines:     tailLines,
		Out:           "-",
		Stdout:        io.Discard,
	}.Inputs())
	if err != nil {
		panic(err)
	}
	built, err := flow.Output[publishstages.BuildOut](r, publishflow.StageBuildComment)
	if err != nil {
		panic(err)
	}
	return built.Comment
}
