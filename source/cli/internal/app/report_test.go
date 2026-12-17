package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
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
	run := executeCmd(context.Background(), newReportCmd(), "report", "--dir", dir)
	if run.Code != 0 {
		t.Fatalf("exit %d: %v\n%s%s", run.Code, run.Err, run.Stdout, run.Stderr)
	}
	reports := filepath.Join(dir, ".lydite-reports")

	data := pageData(t, filepath.Join(reports, reportstages.PageName))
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
