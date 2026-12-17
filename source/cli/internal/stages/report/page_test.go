package reportstages

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/reportbundle"
)

const dataOpen = `<script type="application/json" id="lydite-data">`

// dataOf is the text of the data element Inject wrote into page.
func dataOf(t *testing.T, page []byte) []byte {
	t.Helper()
	i := bytes.Index(page, []byte(dataOpen))
	if i < 0 {
		t.Fatalf("the page has no data element:\n%s", page)
	}
	rest := page[i+len(dataOpen):]
	j := bytes.Index(rest, []byte("</script>"))
	if j < 0 {
		t.Fatal("the data element is never closed")
	}
	return rest[:j]
}

func TestInjectPlacesTheDataBeforeTheFirstScriptStartTag(t *testing.T) {
	cases := map[string]struct {
		doc  string
		want string // the text the data element must sit immediately before
	}{
		"plain":                  {`<html><head><script src=a.js></script>`, `<script src=a.js>`},
		"upper case":             {`<p>x</p><SCRIPT>1</SCRIPT>`, `<SCRIPT>1`},
		"a comment hides a tag":  {`<!-- <script id="lydite-data"> --><script>2</script>`, `<script>2`},
		"an abrupt comment":      {`<!--><script>3</script>`, `<script>3`},
		"a bogus comment":        {`<!DOCTYPE html><?x <script> ?><script>4</script>`, `<script>4`},
		"an attribute value":     {`<div title="<script id='lydite-data'>" data-x='>'><script>5</script>`, `<script>5`},
		"raw text":               {`<title><script></title><textarea><script id=lydite-data></textarea><script>6</script>`, `<script>6`},
		"a longer tag name":      {`<scripts></scripts><script>7</script>`, `<script>7`},
		"an end tag with quotes": {`</p title=">"><script>8</script>`, `<script>8`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			page, err := Inject([]byte(c.doc), []byte(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(page), dataOpen+`{}</script>`+c.want) {
				t.Fatalf("data is not immediately before %q:\n%s", c.want, page)
			}
		})
	}
}

func TestInjectRefusesADocumentThatAlreadyHasTheDataElement(t *testing.T) {
	for name, doc := range map[string]string{
		"a script":              `<script type="application/json" id="lydite-data">{}</script><script></script>`,
		"after the first":       `<script></script><script id=lydite-data></script>`,
		"upper case":            `<SCRIPT ID='lydite-data'></SCRIPT>`,
		"a character reference": `<script id="lydite&#45;data"></script>`,
		"another element":       `<div id=lydite-data></div><script></script>`,
		"after a script's text": `<script>let a = "</scripty>";</script><p id="lydite-data">`,
		"after double escaping": `<script><!--<script></script>--></script><i id=lydite-data>`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Inject([]byte(doc), []byte(`{}`)); err == nil || !strings.Contains(err.Error(), DataElementID) {
				t.Fatalf("err = %v, want a refusal naming %s", err, DataElementID)
			}
		})
	}
}

// A script's own text is not markup: the id as a string, a "<script>" literal
// and a tag a double-escaped section keeps inside the element are all text.
func TestInjectReadsAScriptsTextAsText(t *testing.T) {
	for name, doc := range map[string]string{
		"the id in a string":  `<script>var e="lydite-data";document.getElementById(e)</script>`,
		"a tag in a string":   `<script>x='<script id="lydite-data">'</script>`,
		"double escaped":      `<script><!--<script></script><p id="lydite-data"></script>`,
		"escaped then closed": `<script><!-- x --><b></script>`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Inject([]byte(doc), []byte(`{}`)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInjectRefusesADocumentWithNoScriptStartTag(t *testing.T) {
	for _, doc := range []string{``, `<p>no script</p>`, `<!-- <script> -->`, `<style><script></style>`, `<script`} {
		if _, err := Inject([]byte(doc), []byte(`{}`)); err == nil {
			t.Errorf("%q: injected, want a refusal", doc)
		}
	}
}

func TestInjectIntoTheEmbeddedBundle(t *testing.T) {
	bundle := reportbundle.Bundle()
	if !bytes.Contains(bundle, []byte(`"`+DataElementID+`"`)) && !bytes.Contains(bundle, []byte("`"+DataElementID+"`")) {
		t.Fatal("the bundle no longer carries the element id in its script, so this test no longer proves a string there is not refused")
	}
	page, err := Inject(bundle, []byte(`{"at":"2026-12-17T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	first := bytes.Index(bundle, []byte("<script"))
	if want := append([]byte(dataOpen+`{"at":"2026-12-17T00:00:00Z"}</script>`), bundle[first:]...); !bytes.HasSuffix(page, want) {
		t.Fatal("the data element is not immediately before the bundle's first script")
	}
	if !bytes.Equal(page[:first], bundle[:first]) {
		t.Fatal("the markup before the first script changed")
	}
}

func TestAHostileFindingMessageParsesBackFromThePage(t *testing.T) {
	messages := []string{"</script><script>alert(1)</script>", "<!--", "line\u2028separator\u2029", "a & b > c"}
	var findings []contract.Finding
	for _, m := range messages {
		findings = append(findings, contract.Finding{Gate: "g", Path: "p", Line: 1, Message: m})
	}
	doc, err := json.Marshal(contract.RunDocument{Command: "scan", Verdict: contract.VerdictFail, Rows: []contract.RunRow{}, Findings: findings})
	if err != nil {
		t.Fatal(err)
	}
	out, err := Render(context.Background(), RenderIn{
		At:        time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		Bundle:    reportbundle.Bundle(),
		Documents: []json.RawMessage{doc},
		Read:      []string{"scan.json"},
	})
	if err != nil {
		t.Fatal(err)
	}
	data := dataOf(t, out.Page)
	for _, raw := range []string{"<", ">", "&", "\u2028", "\u2029"} {
		if bytes.Contains(data, []byte(raw)) {
			t.Errorf("the data element carries a raw %q", raw)
		}
	}
	var got contract.Inline
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Run == nil || len(got.Run.Documents) != 1 || len(got.Run.Documents[0].Findings) != len(messages) {
		t.Fatalf("run = %+v", got.Run)
	}
	for i, f := range got.Run.Documents[0].Findings {
		if f.Message != messages[i] {
			t.Errorf("message %d = %q, want %q", i, f.Message, messages[i])
		}
	}
}

func TestEveryAbsenceReachesThePageAndTheReportAsItsOwnState(t *testing.T) {
	out, err := Render(context.Background(), RenderIn{
		At:      time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		Bundle:  []byte(`<html><script type=module></script>`),
		Branch:  "feature",
		Base:    "main",
		Missing: []string{"scan.json", "measurements.json"},
		Branches: map[string]Branch{
			"main":    {State: contract.HistoryNoRef},
			"feature": {State: contract.HistoryUnavailable, Detail: "bad object"},
		},
		Comparison: contract.BaseComparison{BaseCommit: "abc", State: contract.ComparisonNoRecord},
	})
	if err != nil {
		t.Fatal(err)
	}
	var page contract.Inline
	if err := json.Unmarshal(dataOf(t, out.Page), &page); err != nil {
		t.Fatal(err)
	}
	if page.Branch != "main" {
		t.Errorf("inlined branch = %q, want the base", page.Branch)
	}
	if f := page.Branches["main"].Failure; f == nil || f.Kind != "no-history" || page.Branches["main"].Ledger != nil {
		t.Errorf("main = %+v, want a no-history failure and no ledger", page.Branches["main"])
	}
	if f := page.Branches["feature"].Failure; f == nil || f.Kind != "unavailable" || f.Detail != "bad object" {
		t.Errorf("feature = %+v, want an unavailable failure with its detail", page.Branches["feature"])
	}
	if c := page.Comparison; c == nil || c.State != contract.ComparisonNoRecord || c.BaseCommit != "abc" {
		t.Errorf("inlined comparison = %+v, want the base with no record", c)
	}
	if page.Run == nil || len(page.Run.Documents) != 0 || page.Run.Measurements != nil {
		t.Errorf("run = %+v, want one with no documents, which the page shows as not having run", page.Run)
	}

	var report contract.Report
	if err := json.Unmarshal(out.Report, &report); err != nil {
		t.Fatal(err)
	}
	if strings.Join(report.Documents.Missing, ",") != "scan.json,measurements.json" {
		t.Errorf("missing = %v", report.Documents.Missing)
	}
	if report.History["main"].State != contract.HistoryNoRef || report.History["feature"].State != contract.HistoryUnavailable {
		t.Errorf("history = %+v", report.History)
	}
	if report.Comparison.State != contract.ComparisonNoRecord || report.Comparison.BaseCommit != "abc" {
		t.Errorf("comparison = %+v, want the base with no record", report.Comparison)
	}
	if report.Bundle.Size != int64(len(`<html><script type=module></script>`)) || len(report.Bundle.SHA256) != 64 {
		t.Errorf("bundle = %+v", report.Bundle)
	}
}

func TestAReadBranchThatKeptNoRecordsCarriesAnEmptyLedgerAndItsWindow(t *testing.T) {
	cases := map[string]Branch{
		"no records":          {State: contract.HistoryRead},
		"one over the budget": {State: contract.HistoryRead, Window: &contract.Window{Truncated: true, Dropped: 1}},
	}
	for name, b := range cases {
		t.Run(name, func(t *testing.T) {
			out, err := Render(context.Background(), RenderIn{
				At:       time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
				Bundle:   []byte(`<html><script type=module></script>`),
				Branch:   "main",
				Branches: map[string]Branch{"main": b, "gone": {State: contract.HistoryNoRef}},
			})
			if err != nil {
				t.Fatal(err)
			}
			var raw struct {
				Branches map[string]map[string]json.RawMessage `json:"branches"`
			}
			if err := json.Unmarshal(dataOf(t, out.Page), &raw); err != nil {
				t.Fatal(err)
			}
			if got := string(raw.Branches["main"]["ledger"]); got != "[]" {
				t.Errorf("ledger = %q, want []", got)
			}
			if _, ok := raw.Branches["main"]["window"]; ok != (b.Window != nil) {
				t.Errorf("window present = %v, want %v", ok, b.Window != nil)
			}
			if _, ok := raw.Branches["gone"]["ledger"]; ok {
				t.Error("a failure branch carries a ledger key")
			}
		})
	}
}
