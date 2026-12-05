package contract

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

// indented encodes v the way a writer that indents its document does.
func indented(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// streamed encodes v the way a writer that hands it to a json.Encoder does.
func streamed(t *testing.T, v any) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := json.NewEncoder(&b).Encode(v); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// roundTrips decodes want into a fresh T and re-encodes it, and fails unless
// the decoded value is doc and the bytes come back identical: a key renamed,
// dropped or reordered on any field changes what every reader of a stored
// document finds.
func roundTrips[T any](t *testing.T, doc T, want string, encode func(*testing.T, any) []byte) {
	t.Helper()
	if got := encode(t, doc); string(got) != want {
		t.Errorf("encoded as\n%s\nwant\n%s", got, want)
	}
	var decoded T
	if err := json.Unmarshal([]byte(want), &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded, doc) {
		t.Errorf("decoded as %+v, want %+v", decoded, doc)
	}
	if again := encode(t, decoded); string(again) != want {
		t.Errorf("re-encoded as\n%s\nwant\n%s", again, want)
	}
}

func TestTheMutantsDocumentBytes(t *testing.T) {
	doc := Mutants{
		Tree: "abc",
		Components: map[string]MutantCounts{
			"lib": {Killed: 3, TimedOut: 1, OutOfMemory: 2, Survived: 4, Unviable: 5, Acknowledged: 6, ElapsedSeconds: 1.5, Reused: 2},
		},
		IncompleteComponents: map[string]MutantCounts{
			"app": {Killed: 1, Incomplete: &IncompleteCounts{Measured: 2, Wanted: 5}},
		},
		Ruleset: &Identity{Hash: "sha256:00", Version: "1"},
	}
	roundTrips(t, doc, `{
  "tree": "abc",
  "components": {
    "lib": {
      "killed": 3,
      "timed_out": 1,
      "out_of_memory": 2,
      "survived": 4,
      "unviable": 5,
      "acknowledged": 6,
      "elapsed_seconds": 1.5,
      "reused": 2
    }
  },
  "incomplete_components": {
    "app": {
      "killed": 1,
      "timed_out": 0,
      "out_of_memory": 0,
      "survived": 0,
      "unviable": 0,
      "acknowledged": 0,
      "incomplete": {
        "measured": 2,
        "wanted": 5
      }
    }
  },
  "ruleset": {
    "version": "1",
    "hash": "sha256:00"
  }
}`, indented)
}

func TestTheThreadOpsDocumentBytes(t *testing.T) {
	doc := ThreadOps{
		Version: 1, PullRequest: 42, Head: "abc",
		Create: []ThreadCreate{
			{Fingerprint: "v1:a", Path: "a.go", Line: 12, Subject: "line", Body: "on a line"},
			{Fingerprint: "v1:b", Path: "b.go", Subject: "file", Body: "on a file"},
		},
		Reply:  []ThreadReply{{Comment: 7, Body: "still reported"}},
		Delete: []ThreadDelete{{Comment: 8}, {Comment: 9, Refused: "cleared"}},
	}
	roundTrips(t, doc, `{
  "version": 1,
  "pull_request": 42,
  "head": "abc",
  "create": [
    {
      "fingerprint": "v1:a",
      "path": "a.go",
      "line": 12,
      "subject": "line",
      "body": "on a line"
    },
    {
      "fingerprint": "v1:b",
      "path": "b.go",
      "subject": "file",
      "body": "on a file"
    }
  ],
  "reply": [
    {
      "comment": 7,
      "body": "still reported"
    }
  ],
  "delete": [
    {
      "comment": 8,
      "refused": ""
    },
    {
      "comment": 9,
      "refused": "cleared"
    }
  ]
}`, indented)
}

func TestTheSurfaceDocumentBytes(t *testing.T) {
	doc := SurfaceDocument{
		Base: "abc",
		Results: []SurfaceComparison{
			{Component: "cli", Dir: "source/cli", Findings: []Finding{{Gate: "api surface", Component: "cli", Path: "a.go", Line: 3, Message: "removed", Site: "Run", Anchor: AnchorLine}}},
			{Component: "web", Dir: "source/web", Uncomputable: "no entry point", Skipped: []string{"pkg"}},
		},
	}
	roundTrips(t, doc, `{"base":"abc","results":[`+
		`{"component":"cli","dir":"source/cli","findings":[{"gate":"api surface","component":"cli","path":"a.go","line":3,"message":"removed","site":"Run","ordinal":0,"anchor":"line"}]},`+
		`{"component":"web","dir":"source/web","uncomputable":"no entry point","skipped":["pkg"]}]}`+"\n", streamed)
}
