package golang

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/finding"
	"lydite/lydite/internal/gotool"
)

// GateGolangciLint names golangci-lint's row and finding count.
const GateGolangciLint = "golangci-lint"

const golangciLintPkg = "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@" + golangciLintVersion

// golangciConfigNames is the config files golangci-lint recognises, in the
// order it picks one where a directory holds several.
var golangciConfigNames = []string{".golangci.json", ".golangci.toml", ".golangci.yaml", ".golangci.yml"}

// golangciReport mirrors the subset of golangci-lint's JSON output lydite
// reads.
type golangciReport struct {
	Issues []golangciIssue `json:"Issues"`
	Report struct {
		// Error is golangci-lint's own statement that the run did not finish.
		Error string `json:"Error"`
	} `json:"Report"`
}

type golangciIssue struct {
	FromLinter string `json:"FromLinter"`
	Text       string `json:"Text"`
	Severity   string `json:"Severity"`
	// SourceLines is the raw text of the flagged lines, the first being Pos's.
	SourceLines []string `json:"SourceLines"`
	Pos         struct {
		// Filename is absolute, under --path-mode=abs.
		Filename string `json:"Filename"`
		Line     int    `json:"Line"`
		// Column is a one-based byte offset, and zero where the linter names
		// no column.
		Column int `json:"Column"`
	} `json:"Pos"`
}

// typecheckLinter is the name golangci-lint reports a package that did not
// compile under. Every other linter is silent about such a package.
const typecheckLinter = "typecheck"

// golangciConfig is the nearest golangci config from dir up to root, as an
// absolute path, and empty where there is none.
func golangciConfig(dir, root string) string {
	absRoot, rootErr := filepath.Abs(root)
	absDir, dirErr := filepath.Abs(dir)
	if rootErr != nil || dirErr != nil {
		return ""
	}
	rel, err := filepath.Rel(absRoot, absDir)
	if err != nil || escapes(rel) {
		return ""
	}
	for ; ; rel = filepath.Dir(rel) {
		for _, name := range golangciConfigNames {
			path := filepath.Join(absRoot, rel, name)
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				return path
			}
		}
		if rel == "." {
			return ""
		}
	}
}

// goflagsTags is the build tags GOFLAGS states in env, a "KEY=value" list
// whose last GOFLAGS entry is the one a child process reads. The last -tags in
// it is the one go reads.
func goflagsTags(env []string) []string {
	goflags := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "GOFLAGS="); ok {
			goflags = v
		}
	}
	var tags []string
	for _, flag := range strings.Fields(goflags) {
		name, value, ok := strings.Cut(strings.TrimLeft(flag, "-"), "=")
		if ok && name == "tags" && strings.HasPrefix(flag, "-") {
			tags = strings.FieldsFunc(value, func(r rune) bool { return r == ',' })
		}
	}
	return tags
}

// lintTags is the build tags the component's suite is built with: those of its
// test args, or GOFLAGS' in env where the args state none. A command-line -tags
// replaces GOFLAGS', so joining the two selects files the suite never builds.
func lintTags(component, env []string) []string {
	if len(component) > 0 {
		return component
	}
	return goflagsTags(env)
}

// golangciArgv is the one invocation, as argv.
//
// The config is used as written, and each flag overrides something in it that
// would make the row untrue: a fix rewrites the source under scan, a `new`
// filter or a cap drops findings, an exit code of zero passes them, and a path
// setting moves them off the files they are in. --output.text.path keeps the
// findings on the terminal beside the JSON copy. Every other output format
// path is blanked: golangci-lint creates or truncates the file a config names
// there, anywhere the scan user can write.
//
// --build-tags adds to the config's run.build-tags. golangci-lint ignores the
// tags in GOFLAGS once any tag is set elsewhere, so tags that come from GOFLAGS
// are passed here too.
func golangciArgv(config, outPath string, tags []string) []string {
	args := []string{"run"}
	if config == "" {
		args = append(args, "--no-config")
	} else {
		args = append(args, "--config", config)
	}
	args = append(args,
		"--fix=false",
		"--new=false", "--new-from-rev=", "--new-from-patch=", "--new-from-merge-base=",
		"--max-issues-per-linter=0", "--max-same-issues=0", "--uniq-by-line=false",
		"--issues-exit-code=1",
		"--path-mode=abs", "--path-prefix=",
		"--allow-parallel-runners",
		"--output.json.path="+outPath,
		"--output.text.path=stdout",
		"--output.tab.path=", "--output.html.path=", "--output.checkstyle.path=",
		"--output.code-climate.path=", "--output.junit-xml.path=",
		"--output.teamcity.path=", "--output.sarif.path=",
	)
	if len(tags) > 0 {
		args = append(args, "--build-tags="+strings.Join(tags, ","))
	}
	return args
}

// golangciInstall is the environment and cache key golangci-lint is installed
// under, built from the toolchain's install environment and key.
//
// A config in the scanned tree can name a Go plugin, which golangci-lint loads
// with plugin.Open: the tree's own native code, run with the job's credentials.
// A binary built without cgo cannot open one, so loading that config fails.
// CGO_ENABLED=0 goes last, where it wins over any earlier value, and the key
// keeps a cgo build of the same version from answering for this one.
func golangciInstall(env []string, toolchainKey string) ([]string, string) {
	return slices.Concat(env, []string{"CGO_ENABLED=0"}), toolchainKey + "-nocgo"
}

// checkGolangciLint installs golangci-lint and lints the component in dir.
// env is the component's two environments, toolchainKey its resolved Go
// toolchain, root the scan root that bounds the search for a config, and tags
// the build tags its tests are run with.
// [lydite:exclude_from_coverage][installs and runs the pinned golangci-lint; a
// unit test here would fetch it over the network, and every decision is in
// golangciInstall, golangciConfig, golangciRefusal, lintTags, golangciArgv and
// golangciResult]
func checkGolangciLint(ctx context.Context, dir, root string, env executil.Env, toolchainKey string, tags []string) executil.Result {
	config := golangciConfig(dir, root)
	if r, refused := golangciRefusal(config, dir, root); refused {
		return r
	}
	install, key := golangciInstall(env.Install, toolchainKey)
	bin, err := gotool.Ensure(ctx, install, GateGolangciLint, golangciLintVersion, golangciLintPkg, key)
	if err != nil {
		return executil.Result{Name: GateGolangciLint, Err: err, Detail: err.Error(), Crashed: true}
	}
	out, err := os.CreateTemp("", "lydite-golangci-lint-*.json")
	if err != nil {
		return executil.Result{Name: GateGolangciLint, Err: err, Detail: err.Error(), Crashed: true}
	}
	outPath := out.Name()
	_ = out.Close()
	defer func() { _ = os.Remove(outPath) }()

	tags = lintTags(tags, append(os.Environ(), env.Check...))
	r := executil.RunEnv(ctx, dir, env.Check, bin, golangciArgv(config, outPath, tags)...)
	r.Name = GateGolangciLint

	return golangciResult(r, dir, outPath)
}

// golangciResult is everything decided after golangci-lint has exited.
//
// Crashed is read off the report: none or an unparsable one, a report stating
// an error, a package that did not compile, or a failing run naming nothing.
// golangci-lint writes no report for a config it cannot load or a module with
// no Go files. A clean exit beside an incomplete answer fails the row.
func golangciResult(r executil.Result, dir, outPath string) executil.Result {
	var report golangciReport
	data, err := os.ReadFile(outPath) // #nosec G304 -- outPath is our own CreateTemp result, not user input
	if err == nil {
		err = json.Unmarshal(data, &report)
	}
	incomplete := ""
	switch {
	case err != nil:
		incomplete = "golangci-lint wrote no readable report: " + err.Error()
	case report.Report.Error != "":
		incomplete = "golangci-lint did not finish: " + report.Report.Error
	case slices.ContainsFunc(report.Issues, func(i golangciIssue) bool { return i.FromLinter == typecheckLinter }):
		incomplete = "golangci-lint linted nothing in at least one package: it did not compile"
	}
	r.Findings = golangciFindings(dir, report)
	r.Crashed = incomplete != "" || (!r.Ok() && len(r.Findings) == 0)
	if incomplete != "" && r.Ok() {
		r.Err = errors.New(incomplete)
		r.Detail = incomplete
	}
	return r
}

// golangciFindings is every issue in the report as a located claim, in source
// order.
//
// The site is the linter with the flagged line's text up to the earliest
// column any issue on that line reports. A line can carry more than one issue,
// and a cut at each one's own column puts the text of an earlier match into a
// later one's site. A cut that keeps nothing gives way to the whole line, see
// siteText.
func golangciFindings(dir string, report golangciReport) []contract.Finding {
	type line struct {
		path string
		n    int
	}
	root := resolvedRoot(dir)
	issues := slices.Clone(report.Issues)
	slices.SortStableFunc(issues, func(a, b golangciIssue) int {
		return cmp.Or(
			strings.Compare(a.Pos.Filename, b.Pos.Filename),
			cmp.Compare(a.Pos.Line, b.Pos.Line),
			cmp.Compare(a.Pos.Column, b.Pos.Column),
		)
	})
	// Sorted by column, so the first column seen on a line is its earliest. Zero
	// is no column, and records nothing.
	cols := map[line]int{}
	for _, issue := range issues {
		k := line{issue.Pos.Filename, issue.Pos.Line}
		if _, seen := cols[k]; !seen && issue.Pos.Column > 0 {
			cols[k] = issue.Pos.Column
		}
	}
	var out []contract.Finding
	for _, issue := range issues {
		path := root.rel(issue.Pos.Filename)
		if path == "" || issue.Pos.Line < 1 {
			continue
		}
		out = append(out, contract.Finding{
			Gate:     GateGolangciLint,
			Path:     path,
			Line:     issue.Pos.Line,
			Rule:     issue.FromLinter,
			Severity: strings.ToLower(issue.Severity),
			Message:  issue.Text,
			Detail:   issue.SourceLines,
			Site:     issue.FromLinter + "\x1f" + siteText(issue.SourceLines, cols[line{issue.Pos.Filename, issue.Pos.Line}]),
		})
	}
	finding.Number(out)
	return out
}

// siteRunes bounds a line's contribution to a claim's identity, as
// finding.Source bounds its own.
const siteRunes = 256

// siteText is the first of lines up to the one-based byte column col,
// normalised. Where that keeps nothing — col is zero, or only whitespace
// precedes it — it is the whole line: an empty text leaves claims told apart by
// linter and ordinal alone. The whole line holds any text a column on it marks,
// which the claim's Detail carries too.
func siteText(lines []string, col int) string {
	if len(lines) == 0 {
		return ""
	}
	text := finding.Normalise(lines[0][:min(max(col-1, 0), len(lines[0]))])
	if text == "" {
		text = finding.Normalise(lines[0])
	}
	runes := []rune(text)
	return string(runes[:min(len(runes), siteRunes)])
}
