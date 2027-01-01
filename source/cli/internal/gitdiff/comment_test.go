package gitdiff

import "testing"

func TestCommentTextLeavesNothingLive(t *testing.T) {
	for in, want := range map[string]string{
		"source/cli/main_test.go:3":   "source/cli/main_test.go:3",
		"a_b":                         "a_b",
		":white_check_mark:":          ":&#8203;white_check_mark:",
		"a.go:100:5":                  "a.go:&#8203;100:5",
		":+1: :-1:":                   ":&#8203;+1: :&#8203;-1:",
		":a:b:":                       ":&#8203;a:&#8203;b:",
		"a::b :a b: :a.b: :a":         "a::b :a b: :a.b: :a",
		"@octocat.go":                 "@&#8203;octocat.go",
		"[x](http://e)":               "&#91;x&#93;(http:&#8203;//e)",
		"![x](//e)":                   "!&#91;x&#93;(//e)",
		"<img src=x>":                 "&lt;img src=x&gt;",
		"&#64;octocat":                "&amp;#&#8203;64;octocat",
		"a`b`c":                       "a&#96;b&#96;c",
		"a|b":                         "a&#124;b",
		"#1":                          "#&#8203;1",
		"GH-1 high-1":                 "GH&#8203;-1 high-1",
		"WWW.e.com":                   "WWW&#8203;.e.com",
		"$x$":                         "&#36;&#8203;x&#36;&#8203;",
		"*a* ~b~ _c_ __init__.py":     "&#42;a&#42; &#126;b&#126; &#95;c&#95; &#95;&#95;init&#95;&#95;.py",
		`\[x]`:                        "&#92;&#91;x&#93;",
		"a\n\n# Success\r\n| b |\t c": "a #&#8203; Success &#124; b &#124; c",
		"":                            "",
	} {
		if got := CommentText(in); got != want {
			t.Errorf("CommentText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCommentInlineKeepsOnlyAClosedCodeSpan(t *testing.T) {
	for in, want := range map[string]string{
		"run `lydite <a> @b` now, @c": "run `lydite <a> @b` now, @&#8203;c",
		"`a` `b`":                     "`a` `b`",
		"`:tada:` :tada:":             "`:tada:` :&#8203;tada:",
		"$`\\color{green}{x}`$":       "&#36;&#8203;`\\color{green}{x}`&#36;&#8203;",
		"`a`_b_":                      "`a`&#95;b&#95;",
		"a`@b":                        "a&#96;@&#8203;b",
		"``@b``":                      "&#96;&#96;@&#8203;b&#96;&#96;",
		"`a``<b>`":                    "&#96;a&#96;&#96;&lt;b&gt;&#96;",
		"`a|<b>`":                     "&#96;a&#124;&lt;b&gt;&#96;",
		"\\`<b>`":                     "&#92;`<b>`",
		"`":                           "&#96;",
		"":                            "",
	} {
		if got := CommentInline(in); got != want {
			t.Errorf("CommentInline(%q) = %q, want %q", in, got, want)
		}
	}
}
