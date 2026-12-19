package app

import (
	"encoding/json"

	"lydite/lydite/internal/contract"
)

// reportRunReader is reportstages.RunReader over the documents this package's
// other commands write. Each document is read and validated by the code that
// owns it and re-encoded whole, so the page carries exactly the fields that
// code accepts; every error is that code's own, unchanged.
type reportRunReader struct{}

func (reportRunReader) ReadDocument(dir, command string) (json.RawMessage, error) {
	doc, err := readDocument(documentPath(dir, command))
	if err != nil {
		return nil, err
	}
	rows := make([]contract.RunRow, 0, len(doc.Rows))
	for _, row := range doc.Rows {
		rows = append(rows, contract.RunRow(row))
	}
	return json.Marshal(contract.RunDocument{
		Command:    doc.Command,
		Verdict:    doc.Verdict,
		Exit:       doc.Exit,
		DurationMS: doc.DurationMS,
		Rows:       rows,
		Findings:   doc.Findings,
		Crashed:    doc.Crashed,
		Ruleset:    doc.Ruleset,
	})
}

func (reportRunReader) ReadMeasurements(dir string) (json.RawMessage, error) {
	doc, err := readMeasurements(dir)
	if err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}

func (reportRunReader) ReadMutants(dir string) (json.RawMessage, error) {
	doc, err := readMutants(dir)
	if err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}
