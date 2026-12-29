package referral

import (
	"testing"

	"lydite/lydite/internal/annotation"
)

// The mutation-equivalence marker is a suppression token whatever language it
// sits in — internal/referral reads it by the prefix every gate's
// declaration shares, not by which grammar's comment syntax carries it.
// TestTheEquivalentMutantAnnotationIsASuppression in referral_test.go pins
// this for Go; this pins the same behaviour for a TypeScript line, so a
// declaration added there refers the change exactly as one in Go does.
func TestTheEquivalentMutantAnnotationIsASuppressionInTypeScript(t *testing.T) {
	d := Disqualifications(Change{
		Paths: []string{"src/a.ts"},
		Added: []DiffLine{{Path: "src/a.ts", Text: "\treturn n < 10; // " + annotation.Marker(annotation.Mutation) + "[the caller bounds n]"}},
	}, Disqualifiers{})
	if len(d) != 1 || d[0].Kind != "suppression added" {
		t.Fatalf("got %+v, want one \"suppression added\"", d)
	}
}

// Disqualifications itself vetoes every changed path under the workflow
// directory, whatever the edit: the yield for a measured `uses:` bump is
// Decide's, from Evidence, and never read off the diff here.
func TestEveryWorkflowEditIsVetoed(t *testing.T) {
	d := Disqualifications(Change{
		Paths: []string{".github/workflows/ci.yml", ".github/actions/setup/action.yml"},
		Added: []DiffLine{{Path: ".github/workflows/ci.yml", Text: "      - uses: actions/setup-go@v5.0.1"}},
	}, Disqualifiers{})
	if len(d) != 1 || d[0].Kind != disqualificationWorkflowEdited || d[0].Path != ".github/workflows/ci.yml" {
		t.Fatalf("got %+v, want the workflow alone vetoed", d)
	}
}

// Text whose comments open with no directive names none.
func TestTextWithNoCommentDirectiveNamesNone(t *testing.T) {
	for _, text := range []string{"x := 1", "x := 1 // counts the rows"} {
		if name, ok := containsCommentDirective(text); name != "" || ok {
			t.Errorf("containsCommentDirective(%q) = %q, %v, want none", text, name, ok)
		}
	}
}
