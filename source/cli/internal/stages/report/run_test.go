package reportstages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
)

// fakeReader answers the documents it holds by file name, and reports any
// other as absent, or as unreadable when it is named in broken.
type fakeReader struct {
	docs   map[string]string
	broken map[string]bool
}

func (f fakeReader) answer(name string) (json.RawMessage, error) {
	if f.broken[name] {
		return nil, errors.New("not a lydite report")
	}
	doc, ok := f.docs[name]
	if !ok {
		return nil, fmt.Errorf("open %s: %w", name, fs.ErrNotExist)
	}
	return json.RawMessage(doc), nil
}

func (f fakeReader) ReadDocument(_, command string) (json.RawMessage, error) {
	return f.answer(DocumentName(command))
}

func (f fakeReader) ReadMeasurements(string) (json.RawMessage, error) {
	return f.answer(MeasurementsName)
}

func (f fakeReader) ReadMutants(string) (json.RawMessage, error) { return f.answer(MutantsName) }

func TestReadRunNamesEveryDocumentReadOrMissing(t *testing.T) {
	var diagnostics bytes.Buffer
	out, err := ReadRun(context.Background(), ReadRunIn{
		Reports: []string{"a"},
		Reader: fakeReader{
			docs:   map[string]string{"test.json": `{"command":"test"}`, "scan.json": `{"command":"scan"}`, MeasurementsName: `{"tree":"t"}`},
			broken: map[string]bool{"review.json": true},
		},
		Diagnostics: &diagnostics,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(out.Read, ","); got != "scan.json,test.json,measurements.json" {
		t.Errorf("read = %s", got)
	}
	if got := strings.Join(out.Missing, ","); got != "review.json,mutation.json,mutants.json" {
		t.Errorf("missing = %s", got)
	}
	if len(out.Documents) != 2 || string(out.Documents[0]) != `{"command":"scan"}` || out.Mutants != nil {
		t.Errorf("documents = %s, mutants = %s", out.Documents, out.Mutants)
	}
	if d := diagnostics.String(); !strings.Contains(d, "review.json") || strings.Contains(d, "mutation.json") {
		t.Errorf("diagnostics = %q, want a warning for the unreadable document only", d)
	}
}

// dirReader answers each document from the directories that hold it.
type dirReader map[string]map[string]string

func (d dirReader) ReadDocument(dir, command string) (json.RawMessage, error) {
	return fakeReader{docs: d[dir]}.answer(DocumentName(command))
}

func (d dirReader) ReadMeasurements(dir string) (json.RawMessage, error) {
	return fakeReader{docs: d[dir]}.answer(MeasurementsName)
}

func (d dirReader) ReadMutants(dir string) (json.RawMessage, error) {
	return fakeReader{docs: d[dir]}.answer(MutantsName)
}

func TestReadRunTakesEachDocumentFromWhicheverDirectoryHoldsIt(t *testing.T) {
	var diagnostics bytes.Buffer
	out, err := ReadRun(context.Background(), ReadRunIn{
		Reports: []string{"a", "b", "c"},
		Reader: dirReader{
			"a": {"scan.json": `{"command":"scan"}`},
			"c": {"test.json": `{"command":"test"}`, MutantsName: `{}`},
		},
		Diagnostics: &diagnostics,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(out.Read, ","); got != "scan.json,test.json,mutants.json" {
		t.Errorf("read = %s", got)
	}
	if got := strings.Join(out.Missing, ","); got != "review.json,mutation.json,measurements.json" {
		t.Errorf("missing = %s", got)
	}
	if diagnostics.Len() != 0 {
		t.Errorf("diagnostics = %q, want none", diagnostics.String())
	}
}

func TestReadRunTreatsADocumentInTwoDirectoriesAsMissingAndNamesBoth(t *testing.T) {
	var diagnostics bytes.Buffer
	out, err := ReadRun(context.Background(), ReadRunIn{
		Reports: []string{"a", "b"},
		Reader: dirReader{
			"a": {"scan.json": `{"command":"scan"}`, "test.json": `{"command":"test"}`},
			"b": {"scan.json": `{"command":"scan"}`},
		},
		Diagnostics: &diagnostics,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(out.Read, ","); got != "test.json" {
		t.Errorf("read = %s", got)
	}
	if !strings.Contains(strings.Join(out.Missing, ","), "scan.json") {
		t.Errorf("missing = %v, want scan.json", out.Missing)
	}
	if d := diagnostics.String(); !strings.Contains(d, "scan.json") || !strings.Contains(d, "a, b") {
		t.Errorf("diagnostics = %q, want a warning naming scan.json and both directories", d)
	}
}

// brokenDirReader answers dirReader's documents, and reports every document
// of the directories named in broken as unreadable.
type brokenDirReader struct {
	dirReader
	broken map[string]bool
}

func (b brokenDirReader) ReadDocument(dir, command string) (json.RawMessage, error) {
	if b.broken[dir] {
		return fakeReader{broken: map[string]bool{DocumentName(command): true}}.answer(DocumentName(command))
	}
	return b.dirReader.ReadDocument(dir, command)
}

func TestReadRunNeverPrefersAReadableCopyOverAnUnreadableOne(t *testing.T) {
	var diagnostics bytes.Buffer
	out, err := ReadRun(context.Background(), ReadRunIn{
		Reports: []string{"a", "b"},
		Reader: brokenDirReader{
			dirReader: dirReader{"b": {"scan.json": `{"command":"scan"}`}},
			broken:    map[string]bool{"a": true},
		},
		Diagnostics: &diagnostics,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(out.Missing, ","), "scan.json") || strings.Contains(strings.Join(out.Read, ","), "scan.json") {
		t.Errorf("read = %v, missing = %v, want scan.json missing", out.Read, out.Missing)
	}
	d := diagnostics.String()
	if !strings.Contains(d, "scan.json in a could not be read") || !strings.Contains(d, "not a lydite report") {
		t.Errorf("diagnostics = %q, want the read error naming directory a", d)
	}
	if !strings.Contains(d, "scan.json is in more than one reports directory (a, b)") {
		t.Errorf("diagnostics = %q, want the duplicate warning naming a and b", d)
	}
}

func TestReadRunWarnsOfADuplicateWhenOneCopyIsUnreadable(t *testing.T) {
	var diagnostics bytes.Buffer
	out, err := ReadRun(context.Background(), ReadRunIn{
		Reports: []string{"a", "b"},
		Reader: brokenDirReader{
			dirReader: dirReader{"a": {"scan.json": `{"command":"scan"}`}},
			broken:    map[string]bool{"b": true},
		},
		Diagnostics: &diagnostics,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(out.Missing, ","), "scan.json") || strings.Contains(strings.Join(out.Read, ","), "scan.json") {
		t.Errorf("read = %v, missing = %v, want scan.json missing", out.Read, out.Missing)
	}
	d := diagnostics.String()
	if !strings.Contains(d, "scan.json is in more than one reports directory (a, b)") {
		t.Errorf("diagnostics = %q, want the duplicate warning naming a and b", d)
	}
	if !strings.Contains(d, "scan.json in b could not be read") || !strings.Contains(d, "not a lydite report") {
		t.Errorf("diagnostics = %q, want the read error naming directory b", d)
	}
}
