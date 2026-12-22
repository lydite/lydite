package reportflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/flow"
	reportstages "lydite/lydite/internal/stages/report"
)

// absentReader reports every document as absent.
type absentReader struct{}

func (absentReader) ReadDocument(_, command string) (json.RawMessage, error) {
	return nil, fmt.Errorf("%s: %w", command, fs.ErrNotExist)
}
func (absentReader) ReadMeasurements(string) (json.RawMessage, error) { return nil, fs.ErrNotExist }
func (absentReader) ReadMutants(string) (json.RawMessage, error)      { return nil, fs.ErrNotExist }

func params(dir, out string) Params {
	return Params{
		Dir:         dir,
		Reports:     []string{filepath.Join(dir, ".lydite-reports")},
		Out:         out,
		At:          time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		Bundle:      []byte(`<html><script type="module"></script></html>`),
		Reader:      absentReader{},
		Diagnostics: io.Discard,
	}
}

func TestNewBuilds(t *testing.T) {
	if _, err := New(); err != nil {
		t.Fatal(err)
	}
}

// A directory that is no repository has nothing to report, and the page is
// still written, saying so.
func TestAReportWithNothingToReadIsStillWritten(t *testing.T) {
	f, err := New()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	if _, err := f.Run(context.Background(), params(dir, out).Inputs()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, reportstages.PageName)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, reportstages.ReportName))
	if err != nil {
		t.Fatal(err)
	}
	var report contract.Report
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Documents.Read) != 0 || len(report.Documents.Missing) != len(reportstages.Commands)+2 {
		t.Fatalf("documents = %+v", report.Documents)
	}
}

// The page is written first, so a failure writing it leaves no report.json
// describing it.
func TestAPageThatCannotBeWrittenFailsWithNoReport(t *testing.T) {
	f, err := New()
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := os.Mkdir(filepath.Join(out, reportstages.PageName), 0o750); err != nil {
		t.Fatal(err)
	}
	_, err = f.Run(context.Background(), params(t.TempDir(), out).Inputs())
	var failed *flow.StageError
	if !errors.As(err, &failed) || failed.Stage != StageWrite {
		t.Fatalf("err = %v, want the write stage's failure", err)
	}
	if _, err := os.Stat(filepath.Join(out, reportstages.ReportName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("report.json exists beside a page that was not written: %v", err)
	}
}
