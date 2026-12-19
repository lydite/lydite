package reportstages

import "testing"

func TestFirstScriptAnswersOffsetZeroWhenItRefuses(t *testing.T) {
	for name, doc := range map[string]string{
		"no script":     "<p>x</p>",
		"data id after": `<script></script><div id="lydite-data"></div>`,
	} {
		at, err := firstScript([]byte(doc))
		if err == nil || at != 0 {
			t.Errorf("%s: firstScript = %d, %v; want 0 and an error", name, at, err)
		}
	}
}

func TestAttrValueAnswersValueEndAndWhetherTheValueClosed(t *testing.T) {
	for _, tc := range []struct {
		doc    string
		value  string
		end    int
		closed bool
	}{
		{"", "", 0, true},
		{" x", "", 1, true},
		{"=", "", 1, false},
		{"= ", "", 2, false},
		{`="abc`, "", 1, false},
		{`="abc"`, "abc", 6, true},
		{`='a'`, "a", 4, true},
		{"=>", "", 1, true},
		{"=abc def", "abc", 4, true},
		{"=abc>", "abc", 4, true},
	} {
		value, end, closed := attrValue([]byte(tc.doc), 0)
		if value != tc.value || end != tc.end || closed != tc.closed {
			t.Errorf("attrValue(%q) = %q, %d, %v; want %q, %d, %v", tc.doc, value, end, closed, tc.value, tc.end, tc.closed)
		}
	}
}

func TestNamedAtNeedsTheNameAndATagEndingByte(t *testing.T) {
	for _, tc := range []struct {
		doc  string
		at   int
		want bool
	}{
		{"<script>", 1, true},
		{"<SCRIPT ", 1, true},
		{"<script/", 1, true},
		{"<script\n", 1, true},
		{"<scriptx", 1, false},
		{"<script", 1, false},
		{"<scrip>", 1, false},
		{"<style>>", 1, false},
		{"<scr", 1, false},
	} {
		if got := namedAt([]byte(tc.doc), tc.at, "script"); got != tc.want {
			t.Errorf("namedAt(%q, %d) = %v, want %v", tc.doc, tc.at, got, tc.want)
		}
	}
}

func TestStartAndEndTagAtNeedTheirOpeningBytes(t *testing.T) {
	if !startTagAt([]byte("<script>"), 0, "script") || startTagAt([]byte("</script>"), 0, "script") {
		t.Error("startTagAt must accept '<script' and refuse '</script'")
	}
	if !endTagAt([]byte("</script>"), 0, "script") || endTagAt([]byte("<script>"), 0, "script") {
		t.Error("endTagAt must accept '</script' and refuse '<script'")
	}
}

func TestIsLetterIsExactlyAsciiLetters(t *testing.T) {
	for c := 0; c < 256; c++ {
		want := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if got := isLetter(byte(c)); got != want {
			t.Errorf("isLetter(%q) = %v, want %v", byte(c), got, want)
		}
	}
}

func TestABogusCommentEndingAtItsFirstByteEndsThere(t *testing.T) {
	if got := bogusEnd([]byte("<!><b>"), 2); got != 3 {
		t.Fatalf("bogusEnd = %d, want 3", got)
	}
	if got := bogusEnd([]byte("<!"), 2); got != 2 {
		t.Fatalf("bogusEnd with no '>' = %d, want len", got)
	}
}
