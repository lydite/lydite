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

func TestFirstScriptAnswersTheOffsetOfTheFirstScriptStartTag(t *testing.T) {
	for name, c := range map[string]struct {
		doc  string
		want int
	}{
		"the document opens with it":                           {`<script>a</script><script>b</script>`, 0},
		"after text":                                           {`ab<script>`, 2},
		"after an abrupt comment":                              {`<!--><script>`, 5},
		"after a dash abrupt comment":                          {`<!---><script>`, 6},
		"after an empty comment":                               {`<!----><script>`, 7},
		"after a comment closed by --!>":                       {`<!-- x --!><script>`, 11},
		"after a comment holding --!> and -->":                 {`<!-- a --!> b --><script>`, 17},
		"after a comment holding --> and --!>":                 {`<!-- a --> b --!><script>`, 17},
		"after a --!> comment at its opening":                  {`<!----!><script>`, 8},
		"after a doctype":                                      {`<!DOCTYPE html><script>`, 15},
		"after a processing instruction":                       {`<?x?><script>`, 5},
		"after a bogus end tag":                                {`</ ><script>`, 4},
		"after an end tag":                                     {`</p><script>`, 4},
		"after an end tag with attributes":                     {`</p a="b" ><script>`, 11},
		"after an end tag at the very end":                     {`<script></script`, 0},
		"a lone less-than sign":                                {`< <script>`, 2},
		"a less-than sign at the end":                          {`<script><`, 0},
		"after an empty raw text element":                      {`<title></title><script>`, 15},
		"after a raw text element":                             {`<title>a</title><script>`, 16},
		"after a raw text end tag with a slash":                {`<title>a</title/><script>`, 17},
		"a raw text end tag just before more":                  {`<style></style><script>`, 15},
		"after a raw text element ended at the document's end": {`<script></script><style>x</style`, 0},
		"after a script's end tag":                             {`<p><script>a</script><script>`, 3},
		"a script text holding a dash":                         {`<script>a-b</script>`, 0},
		"a nested script in a comment":                         {`<script><!--<script></script>--></script><script>`, 0},
		"after an escaped script":                              {`<b><script><!-- x --></script>`, 3},
		"after plaintext's tag":                                {`<plaintext><script>`, -1},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := firstScript([]byte(c.doc))
			if c.want < 0 {
				if err == nil || got != 0 {
					t.Fatalf("firstScript = %d, %v, want 0 and a refusal", got, err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("firstScript = %d, %v, want %d", got, err, c.want)
			}
		})
	}
}

func TestFirstScriptSkipsWhatTheTokeniserReadsAsOtherThanATag(t *testing.T) {
	for name, c := range map[string]struct {
		doc  string
		want int
	}{
		"an unterminated comment":                            {`<!-- <script>`, -1},
		"a comment closed at the end":                        {`<!-- x -->`, -1},
		"a tag cut off in its name":                          {`<script`, -1},
		"a tag cut off after its name":                       {`<script `, -1},
		"a tag cut off in an attribute":                      {`<script src`, -1},
		"a tag cut off after an equals":                      {`<script src=`, -1},
		"a tag cut off after spaces":                         {`<script src= `, -1},
		"a tag cut off in a value":                           {`<script src=a`, -1},
		"a tag cut off in a quoted value":                    {`<script src="a`, -1},
		"an end tag cut off":                                 {`<p></p`, -1},
		"a raw text end tag cut off":                         {`<title>a</title`, -1},
		"a raw text element never closed":                    {`<title><script>`, -1},
		"a script never closed":                              {`<script>a`, 0},
		"a script ended by an end tag at the document's end": {`<script>a</script`, 0},
		"a doctype never closed":                             {`<!DOCTYPE <script>`, -1},
		"an end tag letter at the end":                       {`<p><script></`, 3},
		"plaintext":                                          {`<plaintext><script>`, -1},
		"a processing instruction at the end":                {`<?`, -1},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := firstScript([]byte(c.doc))
			if c.want < 0 {
				if err == nil || got != 0 {
					t.Fatalf("firstScript = %d, %v, want 0 and a refusal", got, err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("firstScript = %d, %v, want %d", got, err, c.want)
			}
		})
	}
}

func TestFirstScriptRefusesADataElementIdAndNamesItsOffset(t *testing.T) {
	_, err := firstScript([]byte(`<p><i id=lydite-data>`))
	if err == nil || !strings.Contains(err.Error(), "offset 3") {
		t.Fatalf("err = %v, want a refusal at offset 3", err)
	}
}

func TestTagReadsItsNameFirstIdAndEnd(t *testing.T) {
	for name, c := range map[string]struct {
		doc      string
		name, id string
		end      int
		complete bool
	}{
		"a bare tag":                   {`DIV>`, "div", "", 4, true},
		"a self-closing tag":           {`br/>`, "br", "", 4, true},
		"an id":                        {`a id=x>`, "a", "x", 7, true},
		"an upper case attribute":      {`a ID=x>`, "a", "x", 7, true},
		"the first id only":            {`a id=x id=y>`, "a", "x", 12, true},
		"an empty first id wins":       {`a id="" id=y>`, "a", "", 13, true},
		"a quoted id":                  {`a id='x y'>`, "a", "x y", 11, true},
		"an id with a reference":       {`a id="&amp;">`, "a", "&", 13, true},
		"an id with spaces around":     {`a id = "x" >`, "a", "x", 12, true},
		"an unquoted value ended by >": {`a id=x>y`, "a", "x", 7, true},
		"an equals with no value":      {`a id=>`, "a", "", 6, true},
		"an attribute opening with =":  {`a =id=x>`, "a", "", 8, true},
		"an attribute with no value":   {`a b c>`, "a", "", 6, true},
		"a quoted > is no end":         {`a t=">" id=z>`, "a", "z", 13, true},
		"cut off in the name":          {`abc`, "abc", "", 3, false},
		"cut off after the name":       {`abc `, "abc", "", 4, false},
		"cut off after an equals":      {`a id=`, "a", "", 5, false},
		"cut off in a quoted value":    {`a id="x`, "a", "", 7, false},
		"cut off in an unquoted value": {`a id=x`, "a", "x", 6, false},
		"cut off in an attribute name": {`a id`, "a", "", 4, false},
		"cut off after an attribute":   {`a id `, "a", "", 5, false},
	} {
		t.Run(name, func(t *testing.T) {
			name, id, end, complete := tag([]byte(c.doc), 0)
			if name != c.name || id != c.id || end != c.end || complete != c.complete {
				t.Fatalf("tag = %q, %q, %d, %v, want %q, %q, %d, %v", name, id, end, complete, c.name, c.id, c.end, c.complete)
			}
		})
	}
}

func TestCommentEndAndBogusEndAnswerTheOffsetPastTheirClose(t *testing.T) {
	for name, c := range map[string]struct {
		doc  string
		want int
	}{
		"abrupt":                  {`<!-->x`, 5},
		"dash abrupt":             {`<!--->x`, 6},
		"empty":                   {`<!---->x`, 7},
		"closed":                  {`<!--a-->x`, 8},
		"closed by --!>":          {`<!--a--!>x`, 9},
		"--!> first":              {`<!--a--!>b-->x`, 9},
		"--> first":               {`<!--a-->b--!>x`, 8},
		"--!> at the opening":     {`<!----!>x`, 8},
		"never closed":            {`<!--a`, 5},
		"never closed at the end": {`<!--`, 4},
	} {
		t.Run(name, func(t *testing.T) {
			if got := commentEnd([]byte(c.doc), 0); got != c.want {
				t.Fatalf("commentEnd = %d, want %d", got, c.want)
			}
		})
	}
	if got := bogusEnd([]byte(`<?ab>c`), 2); got != 5 {
		t.Errorf("bogusEnd = %d, want 5", got)
	}
	if got := bogusEnd([]byte(`<?>`), 2); got != 3 {
		t.Errorf("bogusEnd = %d, want 3", got)
	}
	if got := bogusEnd([]byte(`<?ab`), 2); got != 4 {
		t.Errorf("bogusEnd = %d, want the document's length", got)
	}
}

func TestRenderInlinesRepositoryAndHead(t *testing.T) {
	out, err := Render(context.Background(), RenderIn{Bundle: []byte("<script></script>"), Repository: "o/n", Head: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"repository":"o/n"`, `"head":"abc"`} {
		if !strings.Contains(string(out.Page), want) {
			t.Errorf("page lacks %s", want)
		}
	}
	bare, err := Render(context.Background(), RenderIn{Bundle: []byte("<script></script>")})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bare.Page), `"repository"`) || strings.Contains(string(bare.Page), `"head"`) {
		t.Error("an unknown repository and head are inlined")
	}
}
