package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.vipengele.org/cli/spec"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/flow"
	reportflow "lydite/lydite/internal/flows/report"
	"lydite/lydite/internal/forge"
	"lydite/lydite/internal/reportbundle"
	reportstages "lydite/lydite/internal/stages/report"
	"lydite/lydite/internal/ui"
)

// newReportCmd writes the run already on disk and the local history as one
// page.
func newReportCmd() *spec.Command {
	dir := spec.StringFlag("dir", "root directory whose run and history are reported", spec.Default("."))
	out := spec.StringFlag("out", "directory the page and report.json are written into (defaults to the reports directory under --dir)")
	return &spec.Command{
		Name:    "report",
		Summary: "Write the run and its history as one self-contained page",
		Description: `Write the run and its history as one self-contained page.

The page is report.html, with the run's documents and a window of the history
inlined into it, and report.json describes what it was written from. Both are
written into the reports directory unless --out names another.

The run is the documents ` + "`scan`, `test`, `review` and `mutation`" + ` already left in
the reports directory. The history is read from the checkout's own lydite
branch, for the base branch and the branch checked out. Nothing is run and
nothing is fetched, so a report needs no network and no credential; a document
or a history the checkout does not hold is shown as missing rather than empty.

The history inlined is the newest records that fit ` + fmt.Sprint(reportstages.WindowBudget>>10) + ` KiB, and the page says
where that window starts and how many older records it left out.

A report that was written exits 0, whatever it found missing.`,
		Flags: []spec.Flag{dir, out},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return runReport(ctx, inv.Env.Stdout, inv.Env.Stderr, reportOptions{
				dir:   dir.Get(inv),
				out:   out.Get(inv),
				color: inv.Output.Color(spec.Stdout),
			})
		},
	}
}

// reportOptions is what runReport was asked for.
type reportOptions struct {
	dir   string
	out   string
	color bool
}

func runReport(ctx context.Context, stdout, stderr io.Writer, opt reportOptions) error {
	reports := reportsDir(opt.dir)
	out := firstNonEmpty(opt.out, reports)
	write, err := reportflow.New()
	if err != nil {
		return err
	}
	r, err := write.Run(ctx, reportflow.Params{
		Dir:         opt.dir,
		Reports:     reports,
		Out:         out,
		At:          time.Now().UTC(),
		Repository:  reportRepository(ctx, opt.dir),
		Head:        reportHead(ctx, opt.dir),
		Bundle:      reportbundle.Bundle(),
		Reader:      reportRunReader{},
		Diagnostics: stderr,
	}.Inputs())
	if err != nil {
		var failed *flow.StageError
		if errors.As(err, &failed) {
			return failed.Err
		}
		return err
	}
	if out == reports {
		ignoreReports(out)
	}
	rows, err := reportPageRows(r)
	if err != nil {
		return err
	}
	return writeReport(stdout, ui.NewReport("report"), opt.color, rows...)
}

// reportPageRows say where the page was written, which run documents it carries,
// and what each branch's history held.
func reportPageRows(r *flow.Result) ([]ui.Row, error) {
	written, err := flow.Output[reportstages.WriteOut](r, reportflow.StageWrite)
	if err != nil {
		return nil, err
	}
	run, err := flow.Output[reportstages.ReadRunOut](r, reportflow.StageReadRun)
	if err != nil {
		return nil, err
	}
	history, err := flow.Output[reportstages.ReadHistoryOut](r, reportflow.StageReadHistory)
	if err != nil {
		return nil, err
	}
	rows := []ui.Row{
		{Status: contract.StatusContext, Label: "page", Value: written.Page},
		{Status: contract.StatusContext, Label: "run", Value: runValue(run)},
	}
	base := string(history.Comparison.State)
	if c := history.Comparison.BaseCommit; c != "" {
		base = shortSHA(c) + ", " + base
	}
	rows = append(rows, ui.Row{Status: contract.StatusContext, Label: "base", Value: base})
	for _, name := range slices.Sorted(maps.Keys(history.Branches)) {
		rows = append(rows, ui.Row{Status: contract.StatusContext, Label: "history " + name, Value: historyValue(history.Branches[name])})
	}
	return rows, nil
}

func runValue(run reportstages.ReadRunOut) string {
	var parts []string
	if len(run.Read) > 0 {
		parts = append(parts, "read "+strings.Join(run.Read, ", "))
	}
	if len(run.Missing) > 0 {
		parts = append(parts, "missing "+strings.Join(run.Missing, ", "))
	}
	return strings.Join(parts, "; ")
}

func historyValue(b reportstages.Branch) string {
	switch {
	case b.Window != nil && b.Window.Dropped > 0:
		return fmt.Sprintf("%d record(s) inlined, %d older left out", b.Window.Kept, b.Window.Dropped)
	case b.Window != nil:
		return fmt.Sprintf("%d record(s) inlined", b.Window.Kept)
	case b.Detail != "":
		return string(b.State) + ": " + b.Detail
	default:
		return string(b.State)
	}
}

// githubRemote captures owner and name from a github.com remote; both are held
// to the characters GitHub names allow, so a query string or fragment never
// reaches the page. Enterprise managed-user owners carry an underscore.
var githubRemote = regexp.MustCompile(`^(?:git@github\.com:|(?:https|ssh)://(?:[^@/?#]+@)?github\.com/)([A-Za-z0-9_-]+)/([A-Za-z0-9._-]+?)(?:\.git)?/?$`)

// githubSlug is exactly owner/name in GitHub's name characters.
var githubSlug = regexp.MustCompile(`^[A-Za-z0-9_-]+/[A-Za-z0-9._-]+$`)

// reportRepository is the GitHub repository as owner/name: GITHUB_REPOSITORY
// when set and dir is the workflow's own checkout, else the origin remote of
// dir. The page builds github.com links, so GITHUB_REPOSITORY counts only when
// GITHUB_SERVER_URL is empty or github.com and the value is exactly owner/name;
// otherwise nothing resolves, with no fallback to the remote. A remote on any
// host but github.com resolves to nothing.
func reportRepository(ctx context.Context, dir string) string {
	if r := strings.TrimSpace(os.Getenv("GITHUB_REPOSITORY")); r != "" && workflowCheckout(ctx, dir) {
		server := strings.TrimRight(strings.TrimSpace(os.Getenv("GITHUB_SERVER_URL")), "/")
		if (server != "" && server != defaultServerURL) || !githubSlug.MatchString(r) {
			return ""
		}
		return r
	}
	r := executil.RunQuiet(ctx, dir, "git", "remote", "get-url", "origin")
	if !r.Ok() {
		return ""
	}
	if m := githubRemote.FindStringSubmatch(strings.TrimSpace(r.Output)); m != nil {
		return m[1] + "/" + m[2]
	}
	return ""
}

// reportHead is the pull request's head commit read from the event payload,
// empty when the run is not a pull request's or dir is not the workflow's own
// checkout, whose commits the event does not describe.
func reportHead(ctx context.Context, dir string) string {
	if !workflowCheckout(ctx, dir) {
		return ""
	}
	ref, err := forge.LoadPullRequestRef(os.Getenv("GITHUB_EVENT_PATH"))
	if err != nil {
		return ""
	}
	return ref.SHA
}

// workflowCheckout reports whether dir belongs to the checkout the workflow's
// event describes: true when GITHUB_WORKSPACE is unset, else whether dir's
// repository top level is GITHUB_WORKSPACE, both with symlinks evaluated. A
// second repository checked out under the workspace is a top level of its own,
// so the event's repository and head never reach a page reporting on it.
func workflowCheckout(ctx context.Context, dir string) bool {
	workspace := strings.TrimSpace(os.Getenv("GITHUB_WORKSPACE"))
	if workspace == "" {
		return true
	}
	top := dir
	if r := executil.RunQuiet(ctx, dir, "git", "rev-parse", "--show-toplevel"); r.Ok() {
		top = strings.TrimSpace(r.Output)
	}
	top, err := filepath.EvalSymlinks(top)
	if err != nil {
		return false
	}
	workspace, err = filepath.EvalSymlinks(workspace)
	return err == nil && top == workspace
}
