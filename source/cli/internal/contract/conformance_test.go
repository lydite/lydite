package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// ledgerGolden is the ledger writer's own output, one complete tree per
// scenario, which internal/ledger's golden test keeps byte-for-byte current.
const ledgerGolden = "../ledger/testdata/golden"

// unparseableScenario is the one golden tree holding a line the writer did
// not produce: a truncated record appended between two it did.
const unparseableScenario = "unparseable-line"

// TestTheLedgerGoldenTreesRoundTripThroughTheContract decodes every record,
// rollup and open-findings part the ledger writer produced into the contract
// type that declares it, refusing any key the type does not name, and
// re-encodes it the way the writer does. A field the writer emits that the
// contract lacks, or one the contract names differently, orders differently
// or omits differently, changes the bytes and fails here, so the schema
// generated from these types describes what is actually stored.
func TestTheLedgerGoldenTreesRoundTripThroughTheContract(t *testing.T) {
	scenarios, err := os.ReadDir(ledgerGolden)
	if err != nil {
		t.Fatal(err)
	}
	if len(scenarios) == 0 {
		t.Fatalf("%s holds no scenario", ledgerGolden)
	}
	seen := map[string]int{}
	for _, sc := range scenarios {
		if !sc.IsDir() {
			continue
		}
		t.Run(sc.Name(), func(t *testing.T) {
			root := filepath.Join(ledgerGolden, sc.Name())
			unparseable := 0
			err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, err := filepath.Rel(root, path)
				if err != nil {
					return err
				}
				rel = filepath.ToSlash(rel)
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				switch kind := goldenKind(rel); kind {
				case "record":
					seen[kind]++
					unparseable += eachLine(t, rel, data, sc.Name() == unparseableScenario, conformsAs[Record])
				case "rollup":
					seen[kind]++
					eachLine(t, rel, data, false, conformsAs[Rollup])
				case "snapshot":
					seen[kind]++
					conformsAs[OpenDocument](t, rel, data)
				default:
					t.Errorf("%s is no ledger file the contract declares a type for", rel)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if sc.Name() == unparseableScenario && unparseable != 1 {
				t.Errorf("found %d unparseable lines, want the one the scenario appends", unparseable)
			}
		})
	}
	for _, kind := range []string{"record", "rollup", "snapshot"} {
		if seen[kind] == 0 {
			t.Errorf("no golden tree holds a %s file, so nothing proves its type", kind)
		}
	}
}

// goldenKind names which contract type a file in a ledger tree is written
// from, by where the writer puts it.
func goldenKind(rel string) string {
	switch {
	case strings.HasPrefix(rel, "history/v1/daily/") && strings.HasSuffix(rel, ".ndjson"):
		return "rollup"
	case strings.HasPrefix(rel, "history/v1/") && strings.HasSuffix(rel, ".ndjson") && !strings.Contains(strings.TrimPrefix(rel, "history/v1/"), "/"):
		return "record"
	case strings.HasPrefix(rel, "snapshot/v1/") && strings.HasPrefix(filepath.Base(rel), "findings") && strings.HasSuffix(rel, ".json"):
		return "snapshot"
	}
	return ""
}

// eachLine checks every newline-terminated line of an ndjson file. A line that
// is not JSON at all is counted and skipped only where allowInvalid says the
// scenario put one there; anywhere else it fails.
func eachLine(t *testing.T, rel string, data []byte, allowInvalid bool, check func(*testing.T, string, []byte)) int {
	t.Helper()
	if len(data) == 0 || data[len(data)-1] != '\n' {
		t.Errorf("%s does not end in a newline", rel)
		return 0
	}
	invalid := 0
	for i, line := range bytes.SplitAfter(data[:len(data)-1], []byte("\n")) {
		line = append(bytes.TrimSuffix(line, []byte("\n")), '\n')
		where := rel + ":" + strconv.Itoa(i+1)
		if allowInvalid && !json.Valid(line) {
			invalid++
			continue
		}
		check(t, where, line)
	}
	return invalid
}

// conformsAs decodes doc into a T, refusing unknown keys and trailing data,
// and fails unless json.Marshal of the result plus the writer's trailing
// newline gives doc back byte for byte.
func conformsAs[T any](t *testing.T, where string, doc []byte) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.DisallowUnknownFields()
	var v T
	if err := dec.Decode(&v); err != nil {
		t.Errorf("%s does not decode as %T: %v", where, v, err)
		return
	}
	if err := dec.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		t.Errorf("%s holds more than one %T", where, v)
		return
	}
	again, err := json.Marshal(v)
	if err != nil {
		t.Errorf("%s does not re-encode as %T: %v", where, v, err)
		return
	}
	again = append(again, '\n')
	if !bytes.Equal(again, doc) {
		t.Errorf("%s re-encodes as %T to\n%s\nwant\n%s", where, v, again, doc)
	}
}
