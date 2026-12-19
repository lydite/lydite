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
	sha := headOf(t, dir)
	t.Setenv("GITHUB_SERVER_URL", "")
	t.Setenv("GITHUB_REPOSITORY", "owner/name")
	t.Setenv("GITHUB_SHA", "")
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

// reportEvent is an event payload for a pull request whose head is sha.
func reportEvent(t *testing.T, sha string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "event.json", `{"number":3,"pull_request":{"number":3,"head":{"sha":"`+sha+`"}}}`)
	return filepath.Join(dir, "event.json")
}

// reportPullRequestEvent is an event payload for a pull request whose head is
// abc123, a commit no test checkout holds.
func reportPullRequestEvent(t *testing.T) string {
	t.Helper()
	return reportEvent(t, "abc123")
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

func TestReportSourceResolvesTheOriginOutsideActions(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "")
	t.Setenv("GITHUB_EVENT_PATH", reportPullRequestEvent(t))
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

func TestReportSourceTakesTheEventOnlyForACheckoutItDescribes(t *testing.T) {
	t.Setenv("GITHUB_SERVER_URL", "")
	t.Setenv("GITHUB_SHA", "")
	for name, c := range map[string]struct {
		env, origin string
		subdir      bool
		workspace   bool
		atHead      bool
		repository  string
		headIsEvent bool
	}{
		"origin names the event's repository in another case":   {env: "workflow/own", origin: "git@github.com:Workflow/Own.git", subdir: true, atHead: true, repository: "workflow/own", headIsEvent: true},
		"origin names the event's repository at another commit": {env: "workflow/own", origin: "https://github.com/workflow/own.git", repository: "workflow/own"},
		"no origin at the event's head":                         {env: "workflow/own", atHead: true, repository: "workflow/own", headIsEvent: true},
		"no origin at another commit":                           {env: "workflow/own"},
		"origin names another repository":                       {env: "workflow/own", origin: "https://github.com/other/library.git", repository: "other/library"},
		"another repository at the workspace":                   {env: "workflow/own", origin: "https://github.com/other/library.git", workspace: true, repository: "other/library"},
		"origin off github.com at the event's head":             {env: "workflow/own", origin: "git@gitlab.com:other/library.git", atHead: true, repository: "workflow/own", headIsEvent: true},
		"no GITHUB_REPOSITORY":                                  {origin: "git@github.com:other/library.git", repository: "other/library"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GITHUB_REPOSITORY", c.env)
			dir := reportCheckout(t, "m")
			event := "abc123"
			if c.atHead {
				event = headOf(t, dir)
			}
			t.Setenv("GITHUB_EVENT_PATH", reportEvent(t, event))
			t.Setenv("GITHUB_WORKSPACE", "")
			if c.workspace {
				t.Setenv("GITHUB_WORKSPACE", dir)
			}
			if c.origin != "" {
				gitIn(t, dir, "remote", "add", "origin", c.origin)
			}
			if c.subdir {
				dir = filepath.Join(dir, "sub")
				if err := os.Mkdir(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			want := ""
			if c.headIsEvent {
				want = event
			}
			if repository, head := reportSource(context.Background(), dir); repository != c.repository || head != want {
				t.Errorf("resolved %q head %q, want %q head %q", repository, head, c.repository, want)
			}
		})
	}
}

func TestReportSourceVerifiesAMergeOfTheHeadInAShallowClone(t *testing.T) {
	t.Setenv("GITHUB_SERVER_URL", "")
	t.Setenv("GITHUB_REPOSITORY", "workflow/own")
	t.Setenv("GITHUB_SHA", "")
	src := reportCheckout(t, "m")
	gitIn(t, src, "checkout", "--quiet", "-b", "feature")
	gitIn(t, src, "commit", "--quiet", "--allow-empty", "-m", "feature")
	event := headOf(t, src)
	gitIn(t, src, "checkout", "--quiet", "main")
	gitIn(t, src, "commit", "--quiet", "--allow-empty", "-m", "main moves")
	gitIn(t, src, "merge", "--quiet", "--no-ff", "-m", "merge", "feature")
	dir := filepath.Join(t.TempDir(), "clone")
	if out, err := exec.Command("git", "clone", "--quiet", "--depth", "1", "file://"+src, dir).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}
	gitIn(t, dir, "remote", "remove", "origin")
	if err := exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", "HEAD^2").Run(); err == nil {
		t.Fatal("the clone is not shallow: HEAD^2 resolves")
	}
	t.Setenv("GITHUB_EVENT_PATH", reportEvent(t, event))
	if repository, head := reportSource(context.Background(), dir); repository != "workflow/own" || head != event {
		t.Errorf("resolved %q head %q, want workflow/own head %s", repository, head, event)
	}
}

func TestReportSourceNamesNoHeadForACheckoutThatDoesNotHoldIt(t *testing.T) {
	t.Setenv("GITHUB_SERVER_URL", "")
	t.Setenv("GITHUB_REPOSITORY", "workflow/own")
	dir := reportCheckout(t, "m")
	t.Setenv("GITHUB_SHA", headOf(t, dir))
	t.Setenv("GITHUB_EVENT_PATH", reportPullRequestEvent(t))
	if repository, head := reportSource(context.Background(), dir); repository != "" || head != "" {
		t.Errorf("resolved %q head %q, want neither: GITHUB_SHA alone does not verify the head", repository, head)
	}
	t.Setenv("GITHUB_EVENT_PATH", "")
	if repository, head := reportSource(context.Background(), dir); repository != "" || head != "" {
		t.Errorf("with no pull request head, resolved %q head %q, want neither", repository, head)
	}
}

func TestReportSourceEnvironmentIsGitHubOwnerNameOnly(t *testing.T) {
	t.Setenv("GITHUB_SHA", "")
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
		dir := reportCheckout(t, "m")
		t.Setenv("GITHUB_SERVER_URL", c.server)
		t.Setenv("GITHUB_REPOSITORY", c.repo)
		t.Setenv("GITHUB_EVENT_PATH", reportEvent(t, headOf(t, dir)))
		if got, _ := reportSource(context.Background(), dir); got != c.want {
			t.Errorf("server %q repository %q resolved %q, want %q", c.server, c.repo, got, c.want)
		}
	}
}

func TestReportSourceHeadIsThePullRequestHeadOnly(t *testing.T) {
	dir := reportCheckout(t, "m")
	sha := headOf(t, dir)
	push := filepath.Join(t.TempDir(), "push.json")
	write(t, filepath.Dir(push), "push.json", `{"ref":"refs/heads/main","after":"`+sha+`"}`)
	t.Setenv("GITHUB_SERVER_URL", "")
	t.Setenv("GITHUB_REPOSITORY", "owner/name")
	t.Setenv("GITHUB_SHA", "merge999")
	t.Setenv("GITHUB_EVENT_PATH", reportEvent(t, sha))
	if _, head := reportSource(context.Background(), dir); head != sha {
		t.Errorf("pull request head = %q, want %s", head, sha)
	}
	t.Setenv("GITHUB_EVENT_PATH", push)
	if _, head := reportSource(context.Background(), dir); head != "" {
		t.Errorf("push head = %q, want none", head)
	}
	t.Setenv("GITHUB_EVENT_PATH", "")
	if _, head := reportSource(context.Background(), dir); head != "" {
		t.Errorf("no event head = %q, want none", head)
	}
}

func TestReportSourceNamesNoHeadForAnOriginOtherThanTheEventsRepository(t *testing.T) {
	t.Setenv("GITHUB_SERVER_URL", "")
	t.Setenv("GITHUB_REPOSITORY", "workflow/own")
	t.Setenv("GITHUB_SHA", "")
	dir := reportCheckout(t, "m")
	gitIn(t, dir, "remote", "add", "origin", "https://github.com/other/repo.git")
	t.Setenv("GITHUB_EVENT_PATH", reportEvent(t, headOf(t, dir)))
	if repository, head := reportSource(context.Background(), dir); repository != "other/repo" || head != "" {
		t.Errorf("resolved %q head %q, want other/repo with no head", repository, head)
	}
}
