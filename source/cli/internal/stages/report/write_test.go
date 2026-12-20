package reportstages

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteCreatesTheDirectoryAndBothFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b")
	out, err := Write(context.Background(), WriteIn{Out: dir, Page: []byte("page"), Report: []byte("report")})
	if err != nil {
		t.Fatal(err)
	}
	if out.Page != filepath.Join(dir, PageName) || out.Report != filepath.Join(dir, ReportName) {
		t.Errorf("paths = %+v", out)
	}
	for path, want := range map[string]string{out.Page: "page", out.Report: "report"} {
		if got, _ := os.ReadFile(path); string(got) != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
}

func TestWriteReplacesExistingFilesAndLeavesNoTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	for _, body := range []string{"one", "two"} {
		if _, err := Write(context.Background(), WriteIn{Out: dir, Page: []byte(body), Report: []byte(body)}); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Errorf("directory holds %d entries, want exactly the page and report.json", len(entries))
	}
	if got, _ := os.ReadFile(filepath.Join(dir, PageName)); string(got) != "two" {
		t.Errorf("page = %q, want the second write", got)
	}
}

func TestWriteFailsWhenTheDirectoryCannotBeMade(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(context.Background(), WriteIn{Out: filepath.Join(file, "sub")}); err == nil {
		t.Fatal("want an error")
	}
}

func TestWriteFailsWhenAFileCannotBeReplacedAndRemovesItsTemporaryFile(t *testing.T) {
	for _, blocked := range []string{PageName, ReportName} {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, blocked, "keep"), 0o750); err != nil {
			t.Fatal(err)
		}
		if _, err := Write(context.Background(), WriteIn{Out: dir, Page: []byte("p"), Report: []byte("r")}); err == nil {
			t.Fatalf("%s blocked: want an error", blocked)
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.Name() != blocked && e.Name() != PageName {
				t.Errorf("%s blocked: %s left behind", blocked, e.Name())
			}
		}
	}
}

func TestReplaceFailsWhenTheDirectoryIsMissing(t *testing.T) {
	if err := replace(filepath.Join(t.TempDir(), "missing", "x"), nil); err == nil {
		t.Fatal("want an error")
	}
}
