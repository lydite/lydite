package kotlin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/config"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/licence"
	"lydite/lydite/internal/maven"
)

// A POM can restrict the licence it names in `<comments>` alone, so the row shows
// the comment beside a verdict it does not change.
func TestALicencesCommentsAreNotedAndNotEvaluated(t *testing.T) {
	const note = "licence comment, not evaluated: "
	long := strings.Repeat("x", gitdiff.ReportedRunes+1)
	cut := fmt.Sprintf(" (cut at %d characters; the rest, which can hold further terms, is in the dependency's POM)",
		gitdiff.ReportedRunes)
	for name, tc := range map[string]struct {
		// comments is each licence's comment in the one POM every coordinate has.
		comments []string
		head     string
		want     []string
	}{
		"a restriction over several lines": {
			comments: []string{"you may not use this framework\n\t\tif you have a policy prohibiting contributions"},
			head:     pins("jexpress:2.8.3"),
			want:     []string{note + "g:jexpress 2.8.3: you may not use this framework if you have a policy prohibiting contributions"},
		},
		"one comment on two dependencies": {
			comments: []string{"may not be sold"},
			head:     pins("a:1", "b:2"),
			want:     []string{note + "g:a 1, g:b 2: may not be sold"},
		},
		"several licences": {
			comments: []string{"one", "two", "", "one"},
			head:     pins("a:1"),
			want:     []string{note + "g:a 1: one; two"},
		},
		"a character that does not print": {
			comments: []string{"fine &#x202e; print"},
			head:     pins("a:1"),
			want:     []string{note + `g:a 1: "fine \u202e print"`},
		},
		"an oversized comment": {
			comments: []string{long},
			head:     pins("a:1"),
			want:     []string{note + "g:a 1: " + gitdiff.Reportable(long) + cut},
		},
		"a restriction pushed past the cut": {
			comments: []string{long, "may not be sold"},
			head:     pins("a:1"),
			want:     []string{note + "g:a 1: " + gitdiff.Reportable(long) + cut},
		},
		"a blank comment": {comments: []string{" \n "}, head: pins("a:1")},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, "<project><licenses>")
				for _, c := range tc.comments {
					_, _ = fmt.Fprintf(w, "<license><name>Apache License, Version 2.0</name><comments>%s</comments></license>", c)
				}
				_, _ = fmt.Fprint(w, "</licenses></project>")
			}))
			t.Cleanup(server.Close)

			c, _, err := NewLicenceSession(maven.New(server.URL, server.URL)).LicenceCheck(t.Context(),
				tree(t, map[string]string{"gradle.lockfile": tc.head}), nil,
				licence.NewPolicy([]string{"Apache-2.0"}), baseAt(tree(t, nil)))
			if err != nil {
				t.Fatal(err)
			}
			if c.Verdict != licence.VerdictPass {
				t.Errorf("verdict = %q (%s), want a pass", c.Verdict, c.Reason)
			}
			got := slices.DeleteFunc(c.Notes, func(n string) bool { return n == licenceSentNote })
			if !slices.Equal(got, tc.want) {
				t.Errorf("notes = %q, want %q", got, tc.want)
			}
		})
	}
}

// A declared entry passes a licence whose name is not recognised, and says nothing
// of the terms the POM's comment adds.
func TestACommentIsNotedBesideADeclaredLicence(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "<project><licenses><license><name>Our Terms</name>"+
			"<comments>may not be sold</comments></license></licenses></project>")
	}))
	t.Cleanup(server.Close)

	c, _, err := NewLicenceSession(maven.New(server.URL, server.URL)).LicenceCheck(t.Context(),
		tree(t, map[string]string{"gradle.lockfile": pins("odd:1")}),
		[]config.DeclaredLicence{{Package: "g:odd", Licence: "MIT", Reason: "r"}},
		mitPolicy(), baseAt(tree(t, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if c.Verdict != licence.VerdictPass {
		t.Errorf("verdict = %q (%s), want a pass", c.Verdict, c.Reason)
	}
	if want := "licence comment, not evaluated: g:odd 1: may not be sold"; !slices.Contains(c.Notes, want) {
		t.Errorf("notes = %q, want %q among them", c.Notes, want)
	}
}
