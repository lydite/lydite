// Package reportstages holds the stages of `lydite report`: reading the run
// documents already on disk, locating the checkout's branch and base, reading
// their history off the local lydite branch, rendering the page and its
// description, and writing both.
//
// Nothing here runs a gate or touches the network, so a report is written
// offline and with no credential.
package reportstages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
)

// The report documents a run's other documents sit beside, named as the
// commands that own them write them.
const (
	MeasurementsName = "measurements.json"
	MutantsName      = "mutants.json"
)

// Commands are the commands whose run document the page renders, in the order
// the pull-request comment presents them.
var Commands = []string{"review", "scan", "test", "mutation"}

// DocumentName is where command's run document sits in a reports directory.
func DocumentName(command string) string { return command + ".json" }

// RunReader reads a run's documents through the code of the command that owns
// each, so a document reaches the page only when its owner accepts it.
//
// Each answer is the document whole, re-encoded by its owner: the page renders
// every field of it, so the stage carries it as opaque JSON rather than a copy
// of the owner's type that would change whenever the document does. An absent
// document's error wraps fs.ErrNotExist.
type RunReader interface {
	ReadDocument(dir, command string) (json.RawMessage, error)
	ReadMeasurements(dir string) (json.RawMessage, error)
	ReadMutants(dir string) (json.RawMessage, error)
}

// ReadRunIn is the reports directories a run's documents are read from.
type ReadRunIn struct {
	Reader  RunReader
	Reports []string
	// Diagnostics receives a warning for each document that exists and could
	// not be read, and for each one found in more than one directory.
	Diagnostics io.Writer
}

// ReadRunOut is what the run left on disk.
type ReadRunOut struct {
	// Documents are the run documents read, in Commands order.
	Documents    []json.RawMessage
	Measurements json.RawMessage
	Mutants      json.RawMessage
	// Read and Missing name every document by its file name: one read, or
	// one absent or unreadable, which the page renders as not having run.
	Read    []string
	Missing []string
}

// ReadRun reads every document a run can leave, each from whichever directory
// holds it. None fails the stage: a run that wrote nothing still gets a page
// saying so. A document in two directories cannot be told apart from a wiring
// mistake, and one that exists in any directory but cannot be read leaves the
// run's true copy unknown, so either is missing rather than one copy chosen.
func ReadRun(_ context.Context, in ReadRunIn) (ReadRunOut, error) {
	var out ReadRunOut
	read := func(name string, from func(dir string) (json.RawMessage, error)) json.RawMessage {
		type failure struct {
			dir string
			err error
		}
		var (
			doc    json.RawMessage
			ok     []string
			found  []string
			failed []failure
		)
		for _, dir := range in.Reports {
			d, err := from(dir)
			switch {
			case err == nil:
				doc = d
				ok = append(ok, dir)
				found = append(found, dir)
			case !errors.Is(err, fs.ErrNotExist):
				failed = append(failed, failure{dir, err})
				found = append(found, dir)
			}
		}
		for _, f := range failed {
			_, _ = fmt.Fprintf(in.Diagnostics, "warning: %s in %s could not be read, so the report shows it as missing: %v\n", name, f.dir, f.err)
		}
		if len(found) > 1 {
			_, _ = fmt.Fprintf(in.Diagnostics, "warning: %s is in more than one reports directory (%s), so the report shows it as missing\n", name, strings.Join(found, ", "))
		}
		if len(ok) == 1 && len(failed) == 0 {
			out.Read = append(out.Read, name)
			return doc
		}
		out.Missing = append(out.Missing, name)
		return nil
	}
	for _, command := range Commands {
		doc := read(DocumentName(command), func(dir string) (json.RawMessage, error) {
			return in.Reader.ReadDocument(dir, command)
		})
		if doc != nil {
			out.Documents = append(out.Documents, doc)
		}
	}
	out.Measurements = read(MeasurementsName, in.Reader.ReadMeasurements)
	out.Mutants = read(MutantsName, in.Reader.ReadMutants)
	return out, nil
}
