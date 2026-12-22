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
	"lydite/lydite/internal/runner"
	reportstages "lydite/lydite/internal/stages/report"
	"lydite/lydite/internal/ui"
)

// newReportCmd writes the run already on disk and the local history as one
// page.
func newReportCmd() *spec.Command {
	dir := spec.StringFlag("dir", "root directory whose run and history are reported", spec.Default("."))
	out := spec.StringFlag("out", "directory the page and report.json are written into (defaults to the reports directory under --dir)")
	reports := spec.StringSliceFlag("reports", "a "+runner.ReportDir+" directory to read the run's documents from; repeatable (defaults to the reports directory under --dir)")
	return &spec.Command{
		Name:    "report",
		Summary: "Write the run and its history as one self-contained page",
		Description: `Write the run and its history as one self-contained page.

The page is report.html, with the run's documents and a window of the history
inlined into it, and report.json describes what it was written from. Both are
written into the reports directory unless --out names another.

The run is the documents ` + "`scan`, `test`, `review` and `mutation`" + ` already left in
the reports directory, or in each --reports directory when those are given; each
document is taken from whichever of them holds it. A document found in more than
one is shown as missing, with a warning naming the directories. The history is read from the checkout's own lydite
branch, for the base branch and the branch checked out. Nothing is run and
nothing is fetched, so a report needs no network and no credential; a document
or a history the checkout does not hold is shown as missing rather than empty.

The history inlined is the newest records that fit ` + fmt.Sprint(reportstages.WindowBudget>>10) + ` KiB, and the page says
where that window starts and how many older records it left out.

A report that was written exits 0, whatever it found missing.`,
		Flags: []spec.Flag{dir, out, reports},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return runReport(ctx, inv.Env.Stdout, inv.Env.Stderr, reportOptions{
				dir:     dir.Get(inv),
				out:     out.Get(inv),
				reports: reports.Get(inv),
				color:   inv.Output.Color(spec.Stdout),
			})
		},
	}
}

// reportOptions is what runReport was asked for.
type reportOptions struct {
	dir     string
	out     string
	reports []string
	color   bool
}

// cleanDistinct cleans each path and drops repeats, keeping first-seen order
// and the first spelling seen, so one directory spelled two ways, relative,
// absolute or through a symlink, is read once rather than reported as a
// document found in two directories. Each spelling is stat'ed as given, which
// is how the kernel resolves it for the reader, and a path is a repeat when it
// is the same file as one already kept. A path that cannot be stat'ed is kept
// unless its cleaned spelling repeats, so the reader reports what it finds.
func cleanDistinct(paths []string) []string {
	var out []string
	var kept []os.FileInfo
	seen := map[string]bool{}
	for _, p := range paths {
		p = filepath.Clean(p)
		if seen[p] {
			continue
		}
		seen[p] = true
		if info, err := os.Stat(p); err == nil {
			if slices.ContainsFunc(kept, func(k os.FileInfo) bool { return os.SameFile(k, info) }) {
				continue
			}
			kept = append(kept, info)
		}
		out = append(out, p)
	}
	return out
}

func runReport(ctx context.Context, stdout, stderr io.Writer, opt reportOptions) error {
	defaultDir := reportsDir(opt.dir)
	reports := cleanDistinct(opt.reports)
	if len(reports) == 0 {
		reports = []string{defaultDir}
	}
	out := firstNonEmpty(opt.out, defaultDir)
	write, err := reportflow.New()
	if err != nil {
		return err
	}
	repository, head := reportSource(ctx, opt.dir)
	r, err := write.Run(ctx, reportflow.Params{
		Dir:         opt.dir,
		Reports:     reports,
		Out:         out,
		At:          time.Now().UTC(),
		Repository:  repository,
		Head:        head,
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
	if out == defaultDir {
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

// reportSource is the GitHub repository, as owner/name, and the pull request
// head the page names for dir.
//
// Under GitHub Actions the repository is GITHUB_REPOSITORY, when
// GITHUB_SERVER_URL is empty or github.com and the value is exactly owner/name,
// and the head is the pull request head in the event payload: the checked-out
// commit on a pull_request run is a synthetic merge commit that exists on no
// branch. Outside Actions, or when the environment names no usable repository,
// the repository is dir's origin remote when that is on github.com, and there
// is no head.
func reportSource(ctx context.Context, dir string) (repository, head string) {
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		server := strings.TrimRight(strings.TrimSpace(os.Getenv("GITHUB_SERVER_URL")), "/")
		env := strings.TrimSpace(os.Getenv("GITHUB_REPOSITORY"))
		if (server == "" || server == defaultServerURL) && githubSlug.MatchString(env) {
			if ref, err := forge.LoadPullRequestRef(os.Getenv("GITHUB_EVENT_PATH")); err == nil {
				head = ref.SHA
			}
			return env, head
		}
	}
	if r := executil.RunQuiet(ctx, dir, "git", "remote", "get-url", "origin"); r.Ok() {
		if m := githubRemote.FindStringSubmatch(strings.TrimSpace(r.Output)); m != nil {
			repository = m[1] + "/" + m[2]
		}
	}
	return repository, ""
}
