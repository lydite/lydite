package ui

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/contract"
)

// The document is written by one process and read by another, so a row that
// does not survive the round trip is a row the pull-request comment cannot
// show.
func TestADocumentSurvivesTheRoundTrip(t *testing.T) {
	rep := NewReport("test")
	rep.Add(Row{Status: contract.StatusPass, Label: "test(cli)", Value: "passed", Log: ".lydite-reports/cli/test.log"})
	rep.Add(Row{
		Status: contract.StatusFail, Label: "test(web)", Value: "failed",
		Detail: []string{"FAIL src/app.test.ts", "1 failed"},
		Log:    ".lydite-reports/web/test.log",
	})
	rep.Add(Row{Status: contract.StatusUnmeasured, Label: "test(sdk)", Value: "not affected"})

	var buf bytes.Buffer
	if err := rep.WriteJSON(&buf); err != nil {
		t.Fatal(err)
	}
	doc, err := ReadDocument(&buf)
	if err != nil {
		t.Fatal(err)
	}

	if doc.Command != "test" {
		t.Errorf("command is %q, want test", doc.Command)
	}
	if doc.Verdict != contract.VerdictFail || doc.Exit != 1 {
		t.Errorf("verdict %q exit %d, want fail and 1", doc.Verdict, doc.Exit)
	}
	if len(doc.Rows) != 3 {
		t.Fatalf("%d rows survived, want 3", len(doc.Rows))
	}
	failing := doc.Rows[1]
	if failing.Log != ".lydite-reports/web/test.log" {
		t.Errorf("the log did not survive: %q", failing.Log)
	}
	if len(failing.Detail) != 2 {
		t.Errorf("the detail did not survive: %v", failing.Detail)
	}
	if doc.Rows[2].Status != contract.StatusUnmeasured {
		t.Errorf("an unmeasured row read back as %q", doc.Rows[2].Status)
	}
}

// The reader is routinely an older binary than the writer: a workflow pins the
// version that renders the comment separately from the one that ran the suite.
// Refusing a key a newer lydite added would fail the comment for a run that
// succeeded.
func TestAKeyTheReaderDoesNotKnowIsAccepted(t *testing.T) {
	doc, err := ReadDocument(strings.NewReader(
		`{"command":"scan","verdict":"pass","exit":0,"duration_ms":12,"shards":4,` +
			`"rows":[{"status":"pass","label":"gosec(cli)","value":"passed","mutants":3}]}`))
	if err != nil {
		t.Fatalf("a document with an unknown key was refused: %v", err)
	}
	if len(doc.Rows) != 1 || doc.Rows[0].Label != "gosec(cli)" {
		t.Fatalf("the known keys did not survive: %+v", doc)
	}
}

// A file that parses as JSON but carries no verdict is not a report, and
// rendering it as one would put an empty section in the comment where a
// missing input should have been named.
func TestSomethingThatIsNotAReportIsRefused(t *testing.T) {
	for name, body := range map[string]string{
		"an unrelated object": `{"name":"lydite-biome-pin","version":"0.0.0"}`,
		"no verdict":          `{"command":"scan","rows":[]}`,
		"no command":          `{"verdict":"pass","rows":[]}`,
		"not json":            `passed`,
	} {
		if _, err := ReadDocument(strings.NewReader(body)); err == nil {
			t.Errorf("%s was accepted as a report", name)
		}
	}
}

// Findings travel beside the rows, and a consumer anchoring one to a line
// reads them rather than parsing the prose a row renders.
func TestFindingsSurviveTheRoundTrip(t *testing.T) {
	rep := NewReport("mutation")
	rep.Add(Row{Status: contract.StatusFail, Label: "mutation(cli)", Value: "1 of 8 mutant(s) survived"})
	rep.AddFindings(contract.Finding{
		Gate: "mutation", Component: "cli", Path: "internal/runner/runner.go",
		Line: 412, Message: "a survivor", Site: "relational < >=", Ordinal: 1,
		Detail: []string{"< -> >="}, Anchor: contract.AnchorLine,
	})

	var buf bytes.Buffer
	if err := rep.WriteJSON(&buf); err != nil {
		t.Fatal(err)
	}
	doc, err := ReadDocument(&buf)
	if err != nil {
		t.Fatal(err)
	}

	if len(doc.Findings) != 1 {
		t.Fatalf("%d findings survived, want 1", len(doc.Findings))
	}
	got := doc.Findings[0]
	if got.Fingerprint() != rep.Findings()[0].Fingerprint() {
		t.Errorf("the fingerprint did not survive: %s, want %s", got.Fingerprint(), rep.Findings()[0].Fingerprint())
	}
	if got.Anchor != contract.AnchorLine {
		t.Errorf("the anchor read back as %q, want %q", got.Anchor, contract.AnchorLine)
	}
	if len(got.Detail) != 1 || got.Line != 412 {
		t.Errorf("the located claim did not survive: %+v", got)
	}
}

// A fix is optional on a finding: it survives the document when set, writes no
// key when empty, and a document without the key reads back with it empty.
func TestAFindingsFixSurvivesTheRoundTrip(t *testing.T) {
	for name, fix := range map[string]string{"with a fix": "Pin the version.", "without a fix": ""} {
		rep := NewReport("scan")
		rep.Add(Row{Status: contract.StatusFail, Label: "gosec(cli)", Value: "1 finding"})
		rep.AddFindings(contract.Finding{
			Gate: "gosec", Path: "a.go", Line: 3, Message: "m", Site: "s", Fix: fix,
		})

		var buf bytes.Buffer
		if err := rep.WriteJSON(&buf); err != nil {
			t.Fatal(err)
		}
		if has := strings.Contains(buf.String(), `"fix"`); has != (fix != "") {
			t.Errorf("%s: the fix key's presence was %v", name, has)
		}
		doc, err := ReadDocument(&buf)
		if err != nil {
			t.Fatal(err)
		}
		if len(doc.Findings) != 1 || doc.Findings[0].Fix != fix {
			t.Errorf("%s: the fix read back as %+v, want %q", name, doc.Findings, fix)
		}
	}
}

func TestADocumentWithoutAFixKeyReadsBackWithNone(t *testing.T) {
	doc, err := ReadDocument(strings.NewReader(
		`{"command":"scan","verdict":"fail","exit":1,"rows":[],` +
			`"findings":[{"gate":"gosec","path":"a.go","line":3,"message":"m","site":"s","ordinal":0}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Findings) != 1 || doc.Findings[0].Fix != "" {
		t.Errorf("a finding with no fix key read back as %+v", doc.Findings)
	}
}

// Every document written before anything emitted a finding carries no such
// key, and a reader that refused one would fail the comment for every run that
// found nothing.
func TestADocumentWithNoFindingsIsAReport(t *testing.T) {
	doc, err := ReadDocument(strings.NewReader(
		`{"command":"scan","verdict":"pass","exit":0,"duration_ms":12,"rows":[]}`))
	if err != nil {
		t.Fatalf("a document carrying no findings was refused: %v", err)
	}
	if len(doc.Findings) != 0 {
		t.Errorf("findings were invented: %v", doc.Findings)
	}
}

// A run that found nothing must not write an empty list where a reader could
// mistake it for a key it has to understand.
func TestNoFindingsWritesNoKey(t *testing.T) {
	rep := NewReport("scan")
	rep.Add(Row{Status: contract.StatusPass, Label: "gosec(cli)", Value: "passed"})

	var buf bytes.Buffer
	if err := rep.WriteJSON(&buf); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "findings") {
		t.Errorf("a run with no findings wrote the key anyway: %s", buf.String())
	}
}

// A crash is what makes the findings beside it readable — a crashed gate's
// missing claims are unmeasured, not cleared — so it survives the document
// exactly as it was added, and a run with none writes no key.
func TestACrashSurvivesTheDocument(t *testing.T) {
	rep := NewReport("scan")
	rep.AddCrashed(contract.Crash{Gate: "gosec", Component: "cli"}, contract.Crash{Gate: "gitleaks"})

	var buf bytes.Buffer
	if err := rep.WriteJSON(&buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"crashed"`) {
		t.Errorf("the document carries no crashed key: %s", buf.String())
	}
	doc, err := ReadDocument(&buf)
	if err != nil {
		t.Fatal(err)
	}
	want := []contract.Crash{{Gate: "gosec", Component: "cli"}, {Gate: "gitleaks"}}
	if !slices.Equal(doc.Crashed, want) {
		t.Errorf("crashed read back as %+v, want %+v", doc.Crashed, want)
	}

	var clean bytes.Buffer
	if err := NewReport("scan").WriteJSON(&clean); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(clean.String(), "crashed") {
		t.Errorf("a run with no crash wrote the key anyway: %s", clean.String())
	}
}

// The ruleset identity travels in the document, and a document without one
// reads back as nil.
func TestADocumentCarriesItsRulesetIdentity(t *testing.T) {
	for _, want := range []*contract.Identity{nil, {Version: "v1.2.3", Hash: "sha256:abc"}} {
		rep := NewReport("scan")
		rep.SetRuleset(want)
		var buf bytes.Buffer
		if err := rep.WriteJSON(&buf); err != nil {
			t.Fatal(err)
		}
		doc, err := ReadDocument(&buf)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case want == nil && doc.Ruleset != nil:
			t.Errorf("a document without an identity read back %+v", doc.Ruleset)
		case want != nil && (doc.Ruleset == nil || *doc.Ruleset != *want):
			t.Errorf("identity read back as %+v, want %+v", doc.Ruleset, want)
		}
	}
}
