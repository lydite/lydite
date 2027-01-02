package kotlin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"lydite/lydite/internal/config"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/licence"
	"lydite/lydite/internal/maven"
)

// commentNotesFor is the verdict on head, whose every coordinate has the one POM
// with these `<license>` entries, and the notes that are of its comments.
func commentNotesFor(
	t *testing.T, entries, head string, declared []config.DeclaredLicence,
) (licence.Comparison, []string) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, "<project><licenses>%s</licenses></project>", entries)
	}))
	t.Cleanup(server.Close)
	c, _, err := NewLicenceSession(maven.New(server.URL, server.URL)).LicenceCheck(t.Context(),
		tree(t, map[string]string{"gradle.lockfile": head}), declared, mitPolicy(), baseAt(tree(t, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return c, slices.DeleteFunc(slices.Clone(c.Notes), func(n string) bool { return !strings.Contains(n, "licence comments") })
}

// A POM can restrict the licence it names in `<comments>` alone, so the row names
// the dependency beside a verdict the comment does not change, and quotes nothing
// of it: no part shown could be taken for the whole.
func TestACommentedLicencePassesAndNamesTheDependency(t *testing.T) {
	const note = "licence comments, which can add terms, are not evaluated; read them in the POM of: "
	entry := func(comments string) string { return "<license><name>MIT</name>" + comments + "</license>" }
	for name, tc := range map[string]struct {
		entries, head string
		want          []string
	}{
		"a restriction": {
			entries: entry("<comments>may not be sold</comments>"), head: pins("a:1"), want: []string{note + "g:a 1"},
		},
		"on two dependencies": {
			entries: entry("<comments>may not be sold</comments>"), head: pins("a:1", "b:2"), want: []string{note + "g:a 1, g:b 2"},
		},
		"inside an element": {
			entries: entry("<comments><p>may not be sold</p></comments>"), head: pins("a:1"), want: []string{note + "g:a 1"},
		},
		"a restriction after a long text": {
			entries: entry("<comments>"+strings.Repeat("x", gitdiff.ReportedRunes+1)+"</comments>") +
				entry("<comments>may not be sold</comments>"),
			head: pins("a:1"), want: []string{note + "g:a 1"},
		},
		"a character that does not print": {
			entries: entry("<comments>fine &#x202e; print</comments>"), head: pins("a:1"), want: []string{note + "g:a 1"},
		},
		"blank": {entries: entry("<comments> \n </comments>"), head: pins("a:1")},
		"none":  {entries: entry(""), head: pins("a:1")},
	} {
		t.Run(name, func(t *testing.T) {
			c, notes := commentNotesFor(t, tc.entries, tc.head, nil)
			if c.Verdict != licence.VerdictPass {
				t.Errorf("verdict = %q (%s), want a pass", c.Verdict, c.Reason)
			}
			if !slices.Equal(notes, tc.want) {
				t.Errorf("notes = %q, want %q", notes, tc.want)
			}
		})
	}
}

// Many commented dependencies, or one with a long name, push no other off the note.
func TestEveryCommentedDependencyIsNamed(t *testing.T) {
	coordinates := []string{"a" + strings.Repeat("x", 2*gitdiff.ReportedRunes) + ":1"}
	for i := range 200 {
		coordinates = append(coordinates, fmt.Sprintf("lib%d:1", i))
	}
	_, notes := commentNotesFor(t, "<license><name>MIT</name><comments>c</comments></license>", pins(coordinates...), nil)
	if len(notes) != 1 {
		t.Fatalf("notes = %q, want one", notes)
	}
	for i := range 200 {
		if name := fmt.Sprintf("g:lib%d 1", i); !slices.Contains(strings.Split(notes[0], ", "), name) {
			t.Errorf("%s is not named", name)
		}
	}
}

// Work that grows with the square of the entries takes a minute or more here, once for each
// dependency inheriting the POM, and no time budget covers it.
func TestAPOMFullOfCommentedLicencesDoesNotStallTheCheck(t *testing.T) {
	var entries strings.Builder
	for i := range 40_000 {
		fmt.Fprintf(&entries, "<license><name>MIT</name><comments>%05d</comments></license>", i)
	}
	f := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/parent-1.pom") {
			_, _ = fmt.Fprintf(w, "<project><licenses>%s</licenses></project>", entries.String())
			return
		}
		_, _ = fmt.Fprint(w, "<project><parent><groupId>g</groupId><artifactId>parent</artifactId><version>1</version></parent></project>")
	})
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	var coordinates []string
	for i := range 20 {
		coordinates = append(coordinates, fmt.Sprintf("lib%d:1", i))
	}

	start := time.Now()
	c, _, err := NewLicenceSession(maven.New(server.URL, server.URL)).LicenceCheck(t.Context(),
		tree(t, map[string]string{"gradle.lockfile": pins(coordinates...)}), nil, mitPolicy(), baseAt(tree(t, nil)))
	if err != nil || c.Verdict != licence.VerdictPass {
		t.Fatalf("verdict = %q (%s), %v, want a pass", c.Verdict, c.Reason, err)
	}
	if took := time.Since(start); took > 30*time.Second {
		t.Errorf("the check took %v", took)
	}
}

// A declared entry passes a licence that cannot be read, whatever the reason, and
// says nothing of the terms the POM's comment adds.
func TestACommentIsNotedBesideADeclaredLicence(t *testing.T) {
	for name, entries := range map[string]string{
		"a name not recognised":     "<license><name>Our Terms</name><comments>may not be sold</comments></license>",
		"no name or URL":            "<license><comments>may not be sold</comments></license>",
		"an element inside a name":  "<license><name>MIT<b>!</b></name><comments>may not be sold</comments></license>",
		"a comment past an unknown": "<license><name>Our Terms</name></license><license><name>MIT</name><comments>c</comments></license>",
	} {
		t.Run(name, func(t *testing.T) {
			c, notes := commentNotesFor(t, entries, pins("odd:1"),
				[]config.DeclaredLicence{{Package: "g:odd", Licence: "MIT", Reason: "r"}})
			if c.Verdict != licence.VerdictPass {
				t.Errorf("verdict = %q (%s), want a pass", c.Verdict, c.Reason)
			}
			if len(notes) != 1 || !strings.HasSuffix(notes[0], ": g:odd 1") {
				t.Errorf("notes = %q, want one naming g:odd 1", notes)
			}
		})
	}
}

// What a licence is missing is not read as the licence that is left.
func TestALicenceNameWithAnElementInsideFails(t *testing.T) {
	c, _ := commentNotesFor(t, "<license><name>MIT<b> with Commons Clause</b></name></license>", pins("a:1"), nil)
	if c.Verdict != licence.VerdictFail {
		t.Errorf("verdict = %q (%s), want a failure", c.Verdict, c.Reason)
	}
}
