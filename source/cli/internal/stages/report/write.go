package reportstages

import (
	"context"
	"os"
	"path/filepath"
)

// The files a report is written as.
const (
	PageName   = "report.html"
	ReportName = "report.json"
)

// WriteIn is the rendered page and its description, and the directory they
// are written into.
type WriteIn struct {
	Out    string
	Page   []byte
	Report []byte
}

// WriteOut is where each file was written.
type WriteOut struct {
	Page   string
	Report string
}

// Write writes the page, then report.json, each through a temporary file
// renamed into place: a reader never sees a half-written file, and a
// report.json never describes a page that was not written.
func Write(_ context.Context, in WriteIn) (WriteOut, error) {
	if err := os.MkdirAll(in.Out, 0o750); err != nil {
		return WriteOut{}, err
	}
	out := WriteOut{Page: filepath.Join(in.Out, PageName), Report: filepath.Join(in.Out, ReportName)}
	if err := replace(out.Page, in.Page); err != nil {
		return WriteOut{}, err
	}
	if err := replace(out.Report, in.Report); err != nil {
		return WriteOut{}, err
	}
	return out, nil
}

// replace writes data to path through a temporary file beside it.
func replace(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
