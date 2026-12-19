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
