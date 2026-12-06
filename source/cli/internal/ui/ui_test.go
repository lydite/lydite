package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/finding"
)

// The grammar in docs/design/tokens.md puts every value at the same column so
// two rows, and two runs, can be compared by eye.
func TestLeaderDotsAlignTheValueColumn(t *testing.T) {
	for _, label := range []string{"go", "typescript patch", "rust floor: crates/daemon"} {
		var buf bytes.Buffer
		rep := NewReport("coverage")
		rep.Add(Row{Status: contract.StatusPass, Label: label, Value: "86.1%"})
		if err := rep.WriteText(&buf, false); err != nil {
			t.Fatalf("WriteText: %v", err)
		}
		line := strings.SplitN(buf.String(), "\n", 2)[0]
		idx := strings.Index(line, "86.1%")
		if idx < 0 {
			t.Fatalf("value missing from %q", line)
		}
		if got := utf8.RuneCountInString(line[:idx]); got != valueColumn {
			t.Errorf("label %q put the value at column %d, want %d: %q", label, got, valueColumn, line)
		}
	}
}

// A label long enough to reach the value column leaves no room for a leader
// that reads as one. Emitting a lone dot there would look like a typo, so the
// row falls back to a plain separator rather than mangling the alignment it
// can no longer keep.
func TestOverlongLabelFallsBackToASingleSpace(t *testing.T) {
	var buf bytes.Buffer
	rep := NewReport("scan")
	long := strings.Repeat("x", valueColumn)
	rep.Add(Row{Status: contract.StatusPass, Label: long, Value: "passed"})
	if err := rep.WriteText(&buf, false); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	if want := "✓ " + long + " passed"; !strings.Contains(buf.String(), want) {
		t.Errorf("got %q, want it to contain %q", buf.String(), want)
	}
}

// Colour is the only part of the grammar that is ever dropped. A reader
// piping lydite into a pager still has to be able to tell a pass from a
// referral, so the glyphs survive.
func TestNoColorKeepsEveryGlyph(t *testing.T) {
	var buf bytes.Buffer
	rep := NewReport("review")
	rep.Add(Row{Status: contract.StatusPass, Label: "a", Value: "v"})
	rep.Add(Row{Status: contract.StatusRefer, Label: "b", Value: "v"})
	rep.Add(Row{Status: contract.StatusFail, Label: "c", Value: "v"})
	rep.Add(Row{Status: contract.StatusNew, Label: "d", Value: "v"})
	if err := rep.WriteText(&buf, false); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	out := buf.String()
	if strings.Contains(out, "\x1b[") {
		t.Errorf("--no-color must emit no escape sequences, got %q", out)
	}
	for _, glyph := range []string{"✓", "!", "✗", "→"} {
		if !strings.Contains(out, glyph) {
			t.Errorf("glyph %q dropped along with the colour:\n%s", glyph, out)
		}
	}
}

// The exit code comes from the verdict, never from a row's glyph. Three
// statuses share the "!" glyph and only one of them votes — an unmeasured
// gate is loud in the terminal and silent in CI, because a path-filtered
// coverage job is not a reason to fail somebody's build.
func TestExitCodeComesFromTheVerdictNotTheGlyph(t *testing.T) {
	cases := []struct {
		name string
		rows []contract.Status
		want int
	}{
		{"all passing", []contract.Status{contract.StatusPass, contract.StatusPass}, 0},
		{"unmeasured does not vote", []contract.Status{contract.StatusPass, contract.StatusUnmeasured}, 0},
		{"dropped does not vote", []contract.Status{contract.StatusPass, contract.StatusDropped}, 0},
		{"new does not vote", []contract.Status{contract.StatusPass, contract.StatusNew}, 0},
		{"declined does not vote", []contract.Status{contract.StatusPass, contract.StatusDeclined}, 0},
		{"a referral is exit 4", []contract.Status{contract.StatusPass, contract.StatusRefer}, 4},
		{"a failure is exit 1", []contract.Status{contract.StatusPass, contract.StatusFail}, 1},
		// A failure outranks a referral because it is actionable by the
		// author: fetching a human for a change that does not build yet
		// wastes the human.
		{"a failure outranks a referral", []contract.Status{contract.StatusRefer, contract.StatusFail}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := NewReport("review")
			for _, s := range tc.rows {
				rep.Add(Row{Status: s, Label: "x"})
			}
			if got := rep.ExitCode(); got != tc.want {
				t.Errorf("ExitCode = %d, want %d", got, tc.want)
			}
		})
	}
}

// A run marked incomplete exits 3 whatever its rows say short of a failure or
// a referral: the rows about what it did not finish are unmeasured, and an
// unmeasured row does not vote. A failure it already found still exits 1, and
// a referral still exits 4.
func TestAnIncompleteRunExitsThreeUnlessSomethingOutranksIt(t *testing.T) {
	cases := []struct {
		name        string
		rows        []contract.Status
		wantVerdict contract.Verdict
		wantExit    int
		wantLine    string
	}{
		{"only unmeasured rows", []contract.Status{contract.StatusPass, contract.StatusUnmeasured}, contract.VerdictIncomplete, ExitIncomplete, "mutation incomplete in"},
		{"no rows at all", nil, contract.VerdictIncomplete, ExitIncomplete, "mutation incomplete in"},
		{"a failure outranks it", []contract.Status{contract.StatusUnmeasured, contract.StatusFail}, contract.VerdictFail, ExitFail, "mutation failed in"},
		{"a referral outranks it", []contract.Status{contract.StatusUnmeasured, contract.StatusRefer}, contract.VerdictRefer, ExitRefer, "mutation referred in"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := NewReport("mutation")
			for _, s := range tc.rows {
				rep.Add(Row{Status: s, Label: "x"})
			}
			rep.MarkIncomplete()
			if got := rep.Verdict(); got != tc.wantVerdict {
				t.Errorf("Verdict = %q, want %q", got, tc.wantVerdict)
			}
			if got := rep.ExitCode(); got != tc.wantExit {
				t.Errorf("ExitCode = %d, want %d", got, tc.wantExit)
			}
			var exit ExitError
			if err := rep.Err(); !errors.As(err, &exit) || exit.Code != tc.wantExit {
				t.Errorf("Err() = %v, want an ExitError with code %d", err, tc.wantExit)
			}
			var buf bytes.Buffer
			if err := rep.WriteText(&buf, false); err != nil {
				t.Fatalf("WriteText: %v", err)
			}
			if !strings.Contains(buf.String(), tc.wantLine) {
				t.Errorf("verdict line missing %q:\n%s", tc.wantLine, buf.String())
			}
			buf.Reset()
			if err := rep.WriteJSON(&buf); err != nil {
				t.Fatalf("WriteJSON: %v", err)
			}
			doc, err := ReadDocument(&buf)
			if err != nil {
				t.Fatal(err)
			}
			if doc.Verdict != tc.wantVerdict || doc.Exit != tc.wantExit {
				t.Errorf("document says %q/%d, want %q/%d", doc.Verdict, doc.Exit, tc.wantVerdict, tc.wantExit)
			}
		})
	}
}

// A run that passed returns no error at all, so a caller cannot accidentally
// treat "passed" as "something went wrong".
func TestPassingReportReturnsNoError(t *testing.T) {
	rep := NewReport("scan")
	rep.Add(Row{Status: contract.StatusPass, Label: "biome(.)"})
	if err := rep.Err(); err != nil {
		t.Errorf("Err() = %v, want nil", err)
	}
}

// The verdict line is the last thing a reader sees and the only place the
// duration appears.
func TestVerdictLineNamesTheCommandAndTheOutcome(t *testing.T) {
	for status, word := range map[contract.Status]string{
		contract.StatusPass:  "review passed in",
		contract.StatusRefer: "review referred in",
		contract.StatusFail:  "review failed in",
	} {
		var buf bytes.Buffer
		rep := NewReport("review")
		rep.Add(Row{Status: status, Label: "referral"})
		if err := rep.WriteText(&buf, false); err != nil {
			t.Fatalf("WriteText: %v", err)
		}
		if !strings.Contains(buf.String(), word) {
			t.Errorf("status %q: expected a verdict line containing %q, got:\n%s", status, word, buf.String())
		}
	}
}

// The machine surface carries statuses by name. A consumer that had to map
// "!" back onto three different meanings would be doing the work this
// document exists to save it.
func TestJSONCarriesStatusNamesNotGlyphs(t *testing.T) {
	var buf bytes.Buffer
	rep := NewReport("review")
	rep.Add(Row{Status: contract.StatusRefer, Label: "referral", Value: "no exemption matched", Detail: []string{"ask a human"}})
	if err := rep.WriteJSON(&buf); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	if strings.ContainsAny(buf.String(), "✓!✗→") {
		t.Errorf("the machine report must not carry glyphs: %s", buf.String())
	}
	var got contract.RunDocument
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if got.Verdict != contract.VerdictRefer || got.Exit != 4 || got.Command != "review" {
		t.Errorf("got %+v, want review/refer/4", got)
	}
	if len(got.Rows) != 1 || got.Rows[0].Status != contract.StatusRefer || len(got.Rows[0].Detail) != 1 {
		t.Errorf("row did not survive: %+v", got.Rows)
	}
}

// A detail line is indented so it can never begin a line the way a status row
// does. Scanner findings quote source, which can contain anything the source
// contains — including something shaped like a verdict.
func TestDetailLinesCannotForgeAStatusRow(t *testing.T) {
	var buf bytes.Buffer
	rep := NewReport("scan")
	rep.Add(Row{Status: contract.StatusFail, Label: "biome(.)", Value: "failed", Detail: []string{"✓ biome(.) ... passed"}})
	if err := rep.WriteText(&buf, false); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.HasPrefix(line, "✓") {
			t.Errorf("a detail line forged a status row: %q", line)
		}
	}
}

// A row that ran no command has no log, and a key carrying an empty string
// would have a consumer link nowhere.
func TestJSONOmitsAnEmptyLog(t *testing.T) {
	var buf bytes.Buffer
	rep := NewReport("scan")
	rep.Add(Row{Status: contract.StatusPass, Label: "gosec", Value: "passed"})
	if err := rep.WriteJSON(&buf); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	if strings.Contains(buf.String(), `"log"`) {
		t.Errorf("document carries an empty log key: %s", buf.String())
	}
}

// A report that recorded no ruleset carries no key, so a consumer reads
// absence as "none" rather than as an empty identity.
func TestJSONOmitsAnUnsetRuleset(t *testing.T) {
	for _, decided := range []bool{false, true} {
		var buf bytes.Buffer
		rep := NewReport("scan")
		if decided {
			rep.SetRuleset(nil)
		}
		if err := rep.WriteJSON(&buf); err != nil {
			t.Fatalf("WriteJSON: %v", err)
		}
		if strings.Contains(buf.String(), `"ruleset"`) {
			t.Errorf("document carries a ruleset key (decided=%v): %s", decided, buf.String())
		}
	}
}

// A nil identity is a decision: RulesetDecided is what keeps a later stamp
// from overwriting it.
func TestRulesetDecidedFollowsSetRuleset(t *testing.T) {
	rep := NewReport("scan")
	if rep.RulesetDecided() || rep.Ruleset() != nil {
		t.Fatal("a new report has decided a ruleset")
	}
	rep.SetRuleset(nil)
	if !rep.RulesetDecided() || rep.Ruleset() != nil {
		t.Errorf("SetRuleset(nil): decided=%v ruleset=%v", rep.RulesetDecided(), rep.Ruleset())
	}
	id := &contract.Identity{Version: "v1", Hash: "sha256:x"}
	rep.SetRuleset(id)
	if rep.Ruleset() != id {
		t.Errorf("Ruleset() = %v, want %v", rep.Ruleset(), id)
	}
}

// The document a run writes is read by older and newer binaries alike, so its
// bytes are pinned whole for a report carrying every part: a row with and
// without its optional keys, a finding, a crash and a ruleset. Only the
// duration is masked, because it is the wall clock.
func TestWriteJSONBytes(t *testing.T) {
	rep := NewReport("scan")
	rep.Add(Row{Status: contract.StatusFail, Label: "biome(.)", Value: "failed", Detail: []string{"a finding"}, Log: ".lydite-reports/cli/test.log"})
	rep.Add(Row{Status: contract.StatusContext, Label: "note"})
	rep.AddFindings(contract.Finding{Gate: "biome", Component: "web", Path: "a.ts", Line: 3, Rule: "noVar", Message: "use let", Site: "var x"})
	rep.AddCrashed(contract.Crash{Gate: "gosec", Component: "cli"})
	rep.SetRuleset(&contract.Identity{Version: "v1.2.3", Hash: "sha256:abc"})
	var buf bytes.Buffer
	if err := rep.WriteJSON(&buf); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	got := regexp.MustCompile(`"duration_ms": -?\d+`).ReplaceAllString(buf.String(), `"duration_ms": 0`)
	want := `{
  "command": "scan",
  "verdict": "fail",
  "exit": 1,
  "duration_ms": 0,
  "rows": [
    {
      "status": "fail",
      "label": "biome(.)",
      "value": "failed",
      "detail": [
        "a finding"
      ],
      "log": ".lydite-reports/cli/test.log"
    },
    {
      "status": "context",
      "label": "note"
    }
  ],
  "findings": [
    {
      "gate": "biome",
      "component": "web",
      "path": "a.ts",
      "line": 3,
      "rule": "noVar",
      "message": "use let",
      "site": "var x",
      "ordinal": 0
    }
  ],
  "crashed": [
    {
      "gate": "gosec",
      "component": "cli"
    }
  ],
  "ruleset": {
    "version": "v1.2.3",
    "hash": "sha256:abc"
  }
}
`
	if got != want {
		t.Errorf("WriteJSON wrote\n%s\nwant\n%s", got, want)
	}
}

// The document several producers write into is the one every consumer reads,
// and a claim in it twice is a sentence said twice — so a report collects on
// the fingerprint and a repeat is dropped wherever it arrives from.
func TestAReportHoldsEachClaimOnce(t *testing.T) {
	claim := contract.Finding{
		Gate: "crap", Component: "cli", Path: "a.go", Line: 10, Site: "first()",
	}
	moved := claim
	moved.Line = 40

	rep := NewReport("test")
	rep.AddFindings(claim)
	rep.AddFindings(moved, contract.Finding{
		Gate: "crap", Component: "cli", Path: "b.go", Line: 1, Site: "other()",
	})

	got := rep.Findings()
	if len(got) != 2 {
		t.Fatalf("the report holds %d claims, want 2: %+v", len(got), got)
	}
	if got[0].Line != 10 {
		t.Errorf("the first occurrence did not win: %+v", got[0])
	}
}

// Two identical comparisons on two lines are two claims, not one reported
// twice: finding.Number gives them different ordinals and the ordinal is a
// fingerprint ingredient. Collapse them and a gate silently stops reporting
// the second of every pair it finds.
func TestTwoClaimsOnOneSiteBothReachTheReport(t *testing.T) {
	claims := []contract.Finding{
		{Gate: "mutation", Component: "cli", Path: "a.go", Line: 10, Site: "relational < >="},
		{Gate: "mutation", Component: "cli", Path: "a.go", Line: 40, Site: "relational < >="},
	}
	finding.Number(claims)

	rep := NewReport("mutation")
	rep.AddFindings(claims...)

	if got := rep.Findings(); len(got) != 2 {
		t.Fatalf("the report holds %d of two distinct claims: %+v", len(got), got)
	}
}

// A finding's keys are what a consumer anchors, counts and tracks by, so they
// are as much a contract as the row's are. A field renamed here silently stops
// a thread finding the finding it belongs to.
func TestFindingKeysArePartOfTheContract(t *testing.T) {
	var buf bytes.Buffer
	rep := NewReport("mutation")
	rep.AddFindings(contract.Finding{
		Gate: "mutation", Component: "cli", Path: "internal/runner/runner.go",
		Line: 412, EndLine: 414, Rule: "G306", Severity: "high",
		Message: "a survivor", Detail: []string{"< -> >="},
		Site: "relational < >=", Ordinal: 1, Row: "mutation(cli)", Anchor: contract.AnchorLine,
	})
	if err := rep.WriteJSON(&buf); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	findings, ok := doc["findings"].([]any)
	if !ok || len(findings) != 1 {
		t.Fatalf("expected one finding, got %v", doc["findings"])
	}
	one, ok := findings[0].(map[string]any)
	if !ok {
		t.Fatalf("expected a finding object, got %v", findings[0])
	}
	for _, key := range []string{
		"gate", "component", "path", "line", "end_line", "rule",
		"severity", "message", "detail", "site", "ordinal", "row", "anchor",
	} {
		if _, ok := one[key]; !ok {
			t.Errorf("the finding is missing the %q key: %s", key, buf.String())
		}
	}
}
