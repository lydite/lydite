package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/contract"
	reportstages "lydite/lydite/internal/stages/report"
)

// reportCheckout is a repository on main with no lydite branch, whose reports
// directory holds a scan document carrying a finding with message.
func reportCheckout(t *testing.T, message string) string {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet", "-b", "main")
	gitIn(t, dir, "config", "user.email", "t@example.com")
	gitIn(t, dir, "config", "user.name", "t")
	gitIn(t, dir, "commit", "--quiet", "--allow-empty", "-m", "base")
	doc, err := json.Marshal(contract.RunDocument{
		Command: "scan",
		Verdict: contract.VerdictFail,
		Exit:    1,
		Rows:    []contract.RunRow{{Status: contract.StatusFail, Label: "gosec"}},
		Findings: []contract.Finding{{
			Gate: "gosec", Path: "a.go", Line: 1, Message: message,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, filepath.Join(".lydite-reports", "scan.json"), string(doc))
	return dir
}

// pageData is the data element of the page at path.
func pageData(t *testing.T, path string) contract.Inline {
	t.Helper()
	page, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	open := []byte(`<script type="application/json" id="` + reportstages.DataElementID + `">`)
	i := bytes.Index(page, open)
	if i < 0 {
		t.Fatal("the page carries no data element")
	}
	rest := page[i+len(open):]
	var data contract.Inline
	if err := json.Unmarshal(rest[:bytes.Index(rest, []byte("</script>"))], &data); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestReportWritesThePageAndItsDescription(t *testing.T) {
	message := "</script><script>alert(1)</script> <!-- \u2028"
	dir := reportCheckout(t, message)
	sha := headOf(t, dir)
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_SERVER_URL", "")
	t.Setenv("GITHUB_REPOSITORY", "owner/name")
	t.Setenv("GITHUB_EVENT_PATH", reportEvent(t, sha))
	run := executeCmd(context.Background(), newReportCmd(), "report", "--dir", dir)
	if run.Code != 0 {
		t.Fatalf("exit %d: %v\n%s%s", run.Code, run.Err, run.Stdout, run.Stderr)
	}
	reports := filepath.Join(dir, ".lydite-reports")

	data := pageData(t, filepath.Join(reports, reportstages.PageName))
	if data.Repository != "owner/name" || data.Head != sha {
		t.Errorf("repository %q head %q, want owner/name and %s", data.Repository, data.Head, sha)
	}
	if data.Run == nil || len(data.Run.Documents) != 1 || len(data.Run.Documents[0].Findings) != 1 {
		t.Fatalf("run = %+v", data.Run)
	}
	if got := data.Run.Documents[0].Findings[0].Message; got != message {
		t.Errorf("message = %q, want %q", got, message)
	}
	if f := data.Branches["main"].Failure; data.Branch != "main" || f == nil || f.Kind != "no-history" {
		t.Errorf("branch %q, main = %+v, want main's missing ref as a no-history failure", data.Branch, data.Branches["main"])
	}

	raw, err := os.ReadFile(filepath.Join(reports, reportstages.ReportName))
	if err != nil {
		t.Fatal(err)
	}
	var report contract.Report
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(report.Documents.Missing, ","); got != "review.json,test.json,mutation.json,measurements.json,mutants.json" {
		t.Errorf("missing = %s", got)
	}
	if c := report.Comparison; c.State != contract.ComparisonNoRecord || len(c.BaseCommit) != 40 {
		t.Errorf("comparison = %+v, want main's tip with no record", c)
	}
	if c := data.Comparison; c == nil || c.State != contract.ComparisonNoRecord {
		t.Errorf("inlined comparison = %+v, want no-record", c)
	}
	if report.History["main"].State != contract.HistoryNoRef {
		t.Errorf("history = %+v, want main as no-ref", report.History)
	}
	if !strings.Contains(run.Stdout, filepath.Join(reports, reportstages.PageName)) {
		t.Errorf("stdout names no page:\n%s", run.Stdout)
	}
}

func TestReportWritesWhereOutNames(t *testing.T) {
	dir := reportCheckout(t, "m")
	out := filepath.Join(t.TempDir(), "elsewhere")
	if run := executeCmd(context.Background(), newReportCmd(), "report", "--dir", dir, "--out", out); run.Code != 0 {
		t.Fatalf("exit %d: %v\n%s", run.Code, run.Err, run.Stderr)
	}
	for _, name := range []string{reportstages.PageName, reportstages.ReportName} {
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Error(err)
		}
	}
}

func TestReportFailsWhenItCannotWrite(t *testing.T) {
	dir := reportCheckout(t, "m")
	out := filepath.Join(t.TempDir(), "file")
	write(t, filepath.Dir(out), "file", "not a directory")
	if run := executeCmd(context.Background(), newReportCmd(), "report", "--dir", dir, "--out", out); run.Code == 0 {
		t.Fatal("exit 0 for a report that could not be written")
	}
}

// A page's description sits beside the run's documents, and publish reading
// that directory reads the documents alone rather than refusing it.
func TestAReportInTheReportsDirectoryIsNoRunDocument(t *testing.T) {
	dir := reportCheckout(t, "m")
	if run := executeCmd(context.Background(), newReportCmd(), "report", "--dir", dir); run.Code != 0 {
		t.Fatalf("exit %d: %v\n%s", run.Code, run.Err, run.Stderr)
	}
	docs, err := readDocuments(filepath.Join(dir, ".lydite-reports"))
	if err != nil {
		t.Fatalf("a reports directory holding %s could not be read: %v", reportstages.ReportName, err)
	}
	if len(docs) != 1 || docs[0].Command != "scan" {
		t.Errorf("readDocuments returned %d document(s), want the scan report alone", len(docs))
	}
}

func TestReportIgnoresItsOwnDefaultDirectoryAndNoOther(t *testing.T) {
	dir := reportCheckout(t, "m")
	out := filepath.Join(t.TempDir(), "elsewhere")
	if run := executeCmd(context.Background(), newReportCmd(), "report", "--dir", dir, "--out", out); run.Code != 0 {
		t.Fatalf("exit %d: %v\n%s", run.Code, run.Err, run.Stderr)
	}
	if _, err := os.Stat(filepath.Join(out, ".gitignore")); err == nil {
		t.Error("a directory the caller named got a .gitignore")
	}
	if run := executeCmd(context.Background(), newReportCmd(), "report", "--dir", dir); run.Code != 0 {
		t.Fatalf("exit %d: %v\n%s", run.Code, run.Err, run.Stderr)
	}
	got, err := os.ReadFile(filepath.Join(dir, ".lydite-reports", ".gitignore"))
	if err != nil || string(got) != "*\n" {
		t.Errorf(".gitignore = %q, %v, want the reports directory ignored", got, err)
	}
}

func TestReportRowsNameTheBaseCommitShortenedBesideItsState(t *testing.T) {
	dir := reportCheckout(t, "m")
	run := executeCmd(context.Background(), newReportCmd(), "report", "--dir", dir)
	if run.Code != 0 {
		t.Fatalf("exit %d: %v\n%s", run.Code, run.Err, run.Stderr)
	}
	revParse, err := exec.Command("git", "-C", dir, "rev-parse", "main").Output()
	if err != nil {
		t.Fatal(err)
	}
	sha := strings.TrimSpace(string(revParse))
	if want := shortSHA(sha) + ", " + string(contract.ComparisonNoRecord); !strings.Contains(run.Stdout, want) {
		t.Errorf("stdout lacks the base value %q:\n%s", want, run.Stdout)
	}
}

func TestRunValueListsWhatWasReadAndWhatWasMissing(t *testing.T) {
	for name, c := range map[string]struct {
		run  reportstages.ReadRunOut
		want string
	}{
		"nothing":      {reportstages.ReadRunOut{}, ""},
		"only read":    {reportstages.ReadRunOut{Read: []string{"a", "b"}}, "read a, b"},
		"only missing": {reportstages.ReadRunOut{Missing: []string{"c"}}, "missing c"},
		"both":         {reportstages.ReadRunOut{Read: []string{"a"}, Missing: []string{"c", "d"}}, "read a; missing c, d"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := runValue(c.run); got != c.want {
				t.Errorf("runValue = %q, want %q", got, c.want)
			}
		})
	}
}

func TestHistoryValueSaysWhatTheBranchHeld(t *testing.T) {
	for name, c := range map[string]struct {
		b    reportstages.Branch
		want string
	}{
		"a window that dropped records": {reportstages.Branch{Window: &contract.Window{Kept: 3, Dropped: 2}}, "3 record(s) inlined, 2 older left out"},
		"a window that dropped none":    {reportstages.Branch{Window: &contract.Window{Kept: 3}}, "3 record(s) inlined"},
		"a detail":                      {reportstages.Branch{State: contract.HistoryUnavailable, Detail: "boom"}, "unavailable: boom"},
		"a bare state":                  {reportstages.Branch{State: contract.HistoryNoRef}, string(contract.HistoryNoRef)},
	} {
		t.Run(name, func(t *testing.T) {
			if got := historyValue(c.b); got != c.want {
				t.Errorf("historyValue = %q, want %q", got, c.want)
			}
		})
	}
}

func TestReportRowsShowAnUnresolvedBaseAsItsStateAlone(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet", "-b", "trunk")
	gitIn(t, dir, "config", "user.email", "t@example.com")
	gitIn(t, dir, "config", "user.name", "t")
	gitIn(t, dir, "commit", "--quiet", "--allow-empty", "-m", "base")
	run := executeCmd(context.Background(), newReportCmd(), "report", "--dir", dir)
	if run.Code != 0 {
		t.Fatalf("exit %d: %v\n%s", run.Code, run.Err, run.Stderr)
	}
	if !strings.Contains(run.Stdout, string(contract.ComparisonUnresolved)) || strings.Contains(run.Stdout, ", "+string(contract.ComparisonUnresolved)) {
		t.Errorf("stdout does not show the base as %q alone:\n%s", contract.ComparisonUnresolved, run.Stdout)
	}
}

func TestReportRunReaderReEncodesTheMeasurementAndMutantDocuments(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "measurements.json", `{"tree":"abc"}`)
	write(t, dir, "mutants.json", `{"tree":"abc"}`)
	for name, read := range map[string]func(string) (json.RawMessage, error){
		"measurements": reportRunReader{}.ReadMeasurements,
		"mutants":      reportRunReader{}.ReadMutants,
	} {
		raw, err := read(dir)
		if err != nil || !strings.Contains(string(raw), `"abc"`) {
			t.Errorf("%s: got %s, %v, want the document re-encoded", name, raw, err)
		}
		if _, err := read(t.TempDir()); err == nil {
			t.Errorf("%s: a missing document read without error", name)
		}
	}
}

// headOf is dir's HEAD commit.
func headOf(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// reportEvent is an event payload for a pull request whose head is sha.
func reportEvent(t *testing.T, sha string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "event.json", `{"number":3,"pull_request":{"number":3,"head":{"sha":"`+sha+`"}}}`)
	return filepath.Join(dir, "event.json")
}

func TestReportSourceResolvesTheOriginOutsideActions(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITHUB_REPOSITORY", "workflow/own")
	t.Setenv("GITHUB_EVENT_PATH", reportEvent(t, "abc123"))
	for remote, want := range map[string]string{
		"git@github.com:o/n.git":                    "o/n",
		"git@github.com:o/n":                        "o/n",
		"https://github.com/o/n.git":                "o/n",
		"https://github.com/o/n":                    "o/n",
		"git@gitlab.com:o/n.git":                    "",
		"https://example.com/o/n.git":               "",
		"https://github.com.evil.io/o/n":            "",
		"https://github.com/o/n.git?access_token=X": "",
		"https://github.com/o/n#frag":               "",
		"git@github.com:mona-cat_octo/app.git":      "mona-cat_octo/app",
		"https://user@github.com/o/n":               "o/n",
		"https://evil.example?x@github.com/o/n":     "",
		"https://evil.example#@github.com/o/n":      "",
	} {
		dir := reportCheckout(t, "m")
		gitIn(t, dir, "remote", "add", "origin", remote)
		if repository, head := reportSource(context.Background(), dir); repository != want || head != "" {
			t.Errorf("origin %q resolved %q head %q, want %q and no head", remote, repository, head, want)
		}
	}
	if repository, head := reportSource(context.Background(), reportCheckout(t, "m")); repository != "" || head != "" {
		t.Errorf("no origin resolved %q head %q", repository, head)
	}
}

func TestReportSourceTakesTheWorkflowsRepositoryAndPullRequestHeadUnderActions(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_SERVER_URL", "")
	t.Setenv("GITHUB_REPOSITORY", "owner/name")
	t.Setenv("GITHUB_EVENT_PATH", reportEvent(t, "abc123"))
	if repository, head := reportSource(context.Background(), reportCheckout(t, "m")); repository != "owner/name" || head != "abc123" {
		t.Errorf("resolved %q head %q, want owner/name and abc123", repository, head)
	}

	push := t.TempDir()
	write(t, push, "push.json", `{"ref":"refs/heads/main","after":"def456"}`)
	for name, path := range map[string]string{"push event": filepath.Join(push, "push.json"), "no event": ""} {
		t.Setenv("GITHUB_EVENT_PATH", path)
		if repository, head := reportSource(context.Background(), reportCheckout(t, "m")); repository != "owner/name" || head != "" {
			t.Errorf("%s resolved %q head %q, want owner/name and no head", name, repository, head)
		}
	}
}

func TestReportSourceFallsBackToTheOriginWhenTheEnvironmentIsNotGitHubOwnerName(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_EVENT_PATH", reportEvent(t, "abc123"))
	for _, c := range []struct{ server, repo string }{
		{"https://ghe.corp", "team/app"},
		{"", ""},
		{"", "noslash"},
		{"", "a/b/c"},
		{"", "team/app?x=1"},
		{"", "team/app#frag"},
		{"", "a b/c"},
	} {
		dir := reportCheckout(t, "m")
		gitIn(t, dir, "remote", "add", "origin", "https://github.com/o/n.git")
		t.Setenv("GITHUB_SERVER_URL", c.server)
		t.Setenv("GITHUB_REPOSITORY", c.repo)
		if repository, head := reportSource(context.Background(), dir); repository != "o/n" || head != "" {
			t.Errorf("server %q repository %q resolved %q head %q, want origin o/n and no head", c.server, c.repo, repository, head)
		}
	}
	for _, c := range []struct{ server, repo string }{
		{"https://github.com/", "team/app"},
		{"", "mona-cat_octo/app"},
	} {
		t.Setenv("GITHUB_SERVER_URL", c.server)
		t.Setenv("GITHUB_REPOSITORY", c.repo)
		if repository, _ := reportSource(context.Background(), reportCheckout(t, "m")); repository != c.repo {
			t.Errorf("server %q repository %q resolved %q", c.server, c.repo, repository)
		}
	}
}

// reportRunDocs runs `lydite report` over dir with args and returns the names
// of the documents the page read and the run.
func reportRunDocs(t *testing.T, dir string, args ...string) (read, missing []string, stderr string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out")
	args = append([]string{"report", "--dir", dir, "--out", out}, args...)
	run := executeCmd(context.Background(), newReportCmd(), args...)
	if run.Code != 0 {
		t.Fatalf("exit %d: %v\n%s%s", run.Code, run.Err, run.Stdout, run.Stderr)
	}
	raw, err := os.ReadFile(filepath.Join(out, reportstages.ReportName))
	if err != nil {
		t.Fatal(err)
	}
	var report contract.Report
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	return report.Documents.Read, report.Documents.Missing, run.Stderr
}

func TestReportReadsEachDocumentFromTheReportsDirectoryHoldingIt(t *testing.T) {
	dir := reportCheckout(t, "m")
	scan, err := os.ReadFile(filepath.Join(dir, ".lydite-reports", "scan.json"))
	if err != nil {
		t.Fatal(err)
	}
	test := strings.Replace(string(scan), `"command":"scan"`, `"command":"test"`, 1)
	root := t.TempDir()
	// The layouts download-artifact produces: a lone artifact straight into the
	// root, or one subdirectory per artifact, each given as its own directory.
	write(t, root, "scan.json", string(scan))
	write(t, root, filepath.Join("lydite-reports-test", "test.json"), test)

	read, missing, stderr := reportRunDocs(t, dir, "--reports", root, "--reports", filepath.Join(root, "lydite-reports-test"))
	if got := strings.Join(read, ","); got != "scan.json,test.json" {
		t.Errorf("read = %s, missing = %v", got, missing)
	}
	if stderr != "" {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestReportDocumentInTwoReportsDirectoriesIsMissingAndWarnedOf(t *testing.T) {
	dir := reportCheckout(t, "m")
	scan, err := os.ReadFile(filepath.Join(dir, ".lydite-reports", "scan.json"))
	if err != nil {
		t.Fatal(err)
	}
	a, b := t.TempDir(), t.TempDir()
	write(t, a, "scan.json", string(scan))
	write(t, b, "scan.json", string(scan))

	read, missing, stderr := reportRunDocs(t, dir, "--reports", a, "--reports", b)
	if len(read) != 0 || !strings.Contains(strings.Join(missing, ","), "scan.json") {
		t.Errorf("read = %v, missing = %v", read, missing)
	}
	if !strings.Contains(stderr, a) || !strings.Contains(stderr, b) {
		t.Errorf("stderr = %q, want both directories named", stderr)
	}
}

func TestReportReadsADirectoryGivenTwiceUnderDifferentSpellingsOnce(t *testing.T) {
	dir := reportCheckout(t, "m")
	scan, err := os.ReadFile(filepath.Join(dir, ".lydite-reports", "scan.json"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	write(t, root, "scan.json", string(scan))

	read, missing, stderr := reportRunDocs(t, dir, "--reports", root, "--reports", root+string(filepath.Separator)+".")
	if got := strings.Join(read, ","); got != "scan.json" {
		t.Errorf("read = %s, missing = %v", got, missing)
	}
	if stderr != "" {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestReportReadsADirectoryGivenRelativeAndAbsoluteOnce(t *testing.T) {
	dir := reportCheckout(t, "m")
	scan, err := os.ReadFile(filepath.Join(dir, ".lydite-reports", "scan.json"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	write(t, root, "scan.json", string(scan))
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(cwd, root)
	if err != nil {
		t.Fatal(err)
	}

	read, missing, stderr := reportRunDocs(t, dir, "--reports", rel, "--reports", root)
	if got := strings.Join(read, ","); got != "scan.json" || slices.Contains(missing, "scan.json") {
		t.Errorf("read = %s, missing = %v", got, missing)
	}
	if stderr != "" {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestReportReadsASymlinkedAndARealDirectoryOnce(t *testing.T) {
	dir := reportCheckout(t, "m")
	scan, err := os.ReadFile(filepath.Join(dir, ".lydite-reports", "scan.json"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	write(t, root, "scan.json", string(scan))
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	read, missing, stderr := reportRunDocs(t, dir, "--reports", root, "--reports", link)
	if got := strings.Join(read, ","); got != "scan.json" || slices.Contains(missing, "scan.json") {
		t.Errorf("read = %s, missing = %v", got, missing)
	}
	if stderr != "" {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestCleanDistinctComparesFilesystemIdentityNotSpelling(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	other := filepath.Join(base, "other")
	for _, d := range []string{real, other} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	missing := filepath.Join(base, "missing")

	got := cleanDistinct([]string{real, link, other, missing, missing + "/", filepath.Join(link, "..", "other")})
	want := []string{real, other, missing}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// Two directories a lexical ".." would collapse stay distinct when one is
// reached through a symlinked working directory.
func TestCleanDistinctKeepsDirectoriesALexicalDotDotWouldCollapse(t *testing.T) {
	base := t.TempDir()
	// The cwd is base/view, a symlink to base/a/sub. "../artifacts" is
	// base/a/artifacts physically but base/artifacts lexically.
	sub := filepath.Join(base, "a", "sub")
	physical := filepath.Join(base, "a", "artifacts")
	lexical := filepath.Join(base, "artifacts")
	for _, d := range []string{sub, physical, lexical} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	view := filepath.Join(base, "view")
	if err := os.Symlink(sub, view); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	t.Chdir(view)

	got := cleanDistinct([]string{"../artifacts", lexical})
	if len(got) != 2 {
		t.Errorf("got %v, want both kept", got)
	}
}

func TestReportWithoutReportsReadsTheDefaultDirectory(t *testing.T) {
	read, _, _ := reportRunDocs(t, reportCheckout(t, "m"))
	if got := strings.Join(read, ","); got != "scan.json" {
		t.Errorf("read = %s", got)
	}
}
