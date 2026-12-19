package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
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
	event := filepath.Join(t.TempDir(), "event.json")
	write(t, filepath.Dir(event), "event.json", `{"number":3,"pull_request":{"number":3,"head":{"sha":"abc123"}}}`)
	t.Setenv("GITHUB_SERVER_URL", "")
	t.Setenv("GITHUB_REPOSITORY", "owner/name")
	t.Setenv("GITHUB_WORKSPACE", "")
	t.Setenv("GITHUB_EVENT_PATH", event)
	run := executeCmd(context.Background(), newReportCmd(), "report", "--dir", dir)
	if run.Code != 0 {
		t.Fatalf("exit %d: %v\n%s%s", run.Code, run.Err, run.Stdout, run.Stderr)
	}
	reports := filepath.Join(dir, ".lydite-reports")

	data := pageData(t, filepath.Join(reports, reportstages.PageName))
	if data.Repository != "owner/name" || data.Head != "abc123" {
		t.Errorf("repository %q head %q, want owner/name and abc123", data.Repository, data.Head)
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

func TestReportRepositoryResolvesTheOrigin(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "")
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
		if got := reportRepository(context.Background(), dir); got != want {
			t.Errorf("origin %q resolved %q, want %q", remote, got, want)
		}
	}
	if got := reportRepository(context.Background(), reportCheckout(t, "m")); got != "" {
		t.Errorf("no origin resolved %q", got)
	}
}

func TestReportRepositoryPrefersTheEnvironment(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "env/repo")
	t.Setenv("GITHUB_WORKSPACE", "")
	dir := reportCheckout(t, "m")
	gitIn(t, dir, "remote", "add", "origin", "git@github.com:o/n.git")
	if got := reportRepository(context.Background(), dir); got != "env/repo" {
		t.Fatalf("resolved %q, want env/repo", got)
	}
}

func TestReportRepositoryEnvironmentIsGitHubOwnerNameOnly(t *testing.T) {
	for _, c := range []struct{ server, repo, want string }{
		{"https://ghe.corp", "team/app", ""},
		{"", "noslash", ""},
		{"", "a/b/c", ""},
		{"", "/name", ""},
		{"", "owner/", ""},
		{"", "a b/c", ""},
		{"", "team/app?x=1", ""},
		{"", "team/app#frag", ""},
		{"", "te?am/app", ""},
		{"https://github.com", "team/app", "team/app"},
		{"https://github.com/", "team/app", "team/app"},
		{"", "team/app", "team/app"},
		{"", "mona-cat_octo/app", "mona-cat_octo/app"},
	} {
		t.Setenv("GITHUB_SERVER_URL", c.server)
		t.Setenv("GITHUB_REPOSITORY", c.repo)
		t.Setenv("GITHUB_WORKSPACE", "")
		dir := reportCheckout(t, "m")
		gitIn(t, dir, "remote", "add", "origin", "git@github.com:o/n.git")
		if got := reportRepository(context.Background(), dir); got != c.want {
			t.Errorf("server %q repository %q resolved %q, want %q", c.server, c.repo, got, c.want)
		}
	}
}

// A job that checks a second repository out beside its own and reports on it
// names that checkout's repository, not the workflow's, and no pull request head.
func TestReportOnAnotherCheckoutThanTheWorkspaceIgnoresTheEvent(t *testing.T) {
	workspace := reportCheckout(t, "m")
	gitIn(t, workspace, "remote", "add", "origin", "git@github.com:workflow/own.git")
	library := reportCheckout(t, "m")
	gitIn(t, library, "remote", "add", "origin", "https://github.com/other/library.git")
	write(t, workspace, "event.json", `{"number":3,"pull_request":{"number":3,"head":{"sha":"abc123"}}}`)
	t.Setenv("GITHUB_SERVER_URL", "")
	t.Setenv("GITHUB_REPOSITORY", "workflow/own")
	t.Setenv("GITHUB_EVENT_PATH", filepath.Join(workspace, "event.json"))
	t.Setenv("GITHUB_WORKSPACE", workspace)

	if run := executeCmd(context.Background(), newReportCmd(), "report", "--dir", library); run.Code != 0 {
		t.Fatalf("exit %d: %v\n%s", run.Code, run.Err, run.Stderr)
	}
	data := pageData(t, filepath.Join(library, ".lydite-reports", reportstages.PageName))
	if data.Repository != "other/library" || data.Head != "" {
		t.Errorf("repository %q head %q, want other/library and no head", data.Repository, data.Head)
	}

	if run := executeCmd(context.Background(), newReportCmd(), "report", "--dir", workspace); run.Code != 0 {
		t.Fatalf("exit %d: %v\n%s", run.Code, run.Err, run.Stderr)
	}
	data = pageData(t, filepath.Join(workspace, ".lydite-reports", reportstages.PageName))
	if data.Repository != "workflow/own" || data.Head != "abc123" {
		t.Errorf("repository %q head %q, want workflow/own and abc123", data.Repository, data.Head)
	}
}

func TestReportHeadIsThePullRequestHeadOnly(t *testing.T) {
	dir := t.TempDir()
	pr := filepath.Join(dir, "pr.json")
	write(t, dir, "pr.json", `{"number":3,"pull_request":{"number":3,"head":{"sha":"abc123"}}}`)
	push := filepath.Join(dir, "push.json")
	write(t, dir, "push.json", `{"ref":"refs/heads/main","after":"def456"}`)
	t.Setenv("GITHUB_SHA", "merge999")
	t.Setenv("GITHUB_WORKSPACE", "")
	t.Setenv("GITHUB_EVENT_PATH", pr)
	if got := reportHead(context.Background(), dir); got != "abc123" {
		t.Errorf("pull request head = %q", got)
	}
	t.Setenv("GITHUB_EVENT_PATH", push)
	if got := reportHead(context.Background(), dir); got != "" {
		t.Errorf("push head = %q, want none", got)
	}
	t.Setenv("GITHUB_EVENT_PATH", "")
	if got := reportHead(context.Background(), dir); got != "" {
		t.Errorf("no event head = %q, want none", got)
	}
}
