package referral

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/annotation"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/executil"
)

func parseOrFail(t *testing.T, yaml string) File {
	t.Helper()
	f, err := Parse([]byte(yaml), FileName)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return f
}

// Day one, and the correct starting state rather than a transitional one:
// with nothing declared, every change is referred.
func TestEmptyFileRefersEverything(t *testing.T) {
	d := Decide(Change{Paths: []string{"README.md"}}, File{}, Evidence{})
	if !d.Referred {
		t.Fatalf("an empty exemption set must refer everything, got %+v", d)
	}
}

func TestMatchingExemptionPasses(t *testing.T) {
	f := parseOrFail(t, `
exemptions:
  - name: readme-only
    reason: prose changes nothing executable
    paths: ["README.md"]
`)
	d := Decide(Change{Paths: []string{"README.md"}}, f, Evidence{})
	if d.Referred || d.Exemption != "readme-only" {
		t.Fatalf("expected an unattended pass under readme-only, got %+v", d)
	}
}

// All-or-nothing: an exemption that matched when *some* path matched would
// let an agent staple a README tweak onto a dangerous change and take the
// unattended path.
func TestAnUncoveredPathRefersTheWholeChange(t *testing.T) {
	f := parseOrFail(t, `
exemptions:
  - name: readme-only
    reason: prose changes nothing executable
    paths: ["README.md"]
`)
	d := Decide(Change{Paths: []string{"README.md", "src/auth.go"}}, f, Evidence{})
	if !d.Referred {
		t.Fatal("a change with one uncovered path must be referred")
	}
	if len(d.Uncovered) != 1 || d.Uncovered[0] != "src/auth.go" {
		t.Errorf("the referral must name what stood in the way, got %v", d.Uncovered)
	}
}

// An exemption is a shape, not a set of blessed paths. The union of two
// declared shapes is a third shape nobody declared — and under the other
// reading, adding a narrow entry would silently widen every existing one.
func TestUnionOfTwoExemptionsIsStillReferred(t *testing.T) {
	f := parseOrFail(t, `
exemptions:
  - name: readme-only
    reason: prose changes nothing executable
    paths: ["README.md"]
  - name: docs-only
    reason: design notes are not shipped
    paths: ["docs/**"]
`)
	d := Decide(Change{Paths: []string{"README.md", "docs/adr/0013.md"}}, f, Evidence{})
	if !d.Referred {
		t.Fatal("a change covered only by two exemptions between them must be referred")
	}
	// Every path is covered by something, so naming an uncovered path would
	// send the reader looking for one that is not there.
	if len(d.Uncovered) != 0 {
		t.Errorf("no single path is uncovered here, got %v", d.Uncovered)
	}
}

func TestDisqualifiersVetoAMatchingExemption(t *testing.T) {
	f := parseOrFail(t, `
exemptions:
  - name: everything
    reason: deliberately wide, so the veto is what is under test
    paths: ["**"]
`)
	cases := []struct {
		name string
		ch   Change
		want string
	}{
		{
			"a net-new suppression",
			Change{Paths: []string{"src/a.go"}, Added: []DiffLine{{Path: "src/a.go", Text: "\tx := run(c) // #nosec G204"}}},
			"suppression added",
		},
		{
			"a newly skipped test",
			Change{Paths: []string{"src/a_test.go"}, Added: []DiffLine{{Path: "src/a_test.go", Text: "\tt.Skip(\"flaky\")"}}},
			"test disabled",
		},
		{
			// describe.only silently stops every other test in the file from
			// running, and the suite still reports passes.
			"a focused test that disables its neighbours",
			Change{Paths: []string{"src/a.test.ts"}, Added: []DiffLine{{Path: "src/a.test.ts", Text: "describe.only('auth', () => {"}}},
			"test disabled",
		},
		{
			"an edit to lydite's own config",
			Change{Paths: []string{config.FileName}},
			"lydite config edited",
		},
		{
			"an edit to the exemption set itself",
			Change{Paths: []string{FileName}},
			"lydite config edited",
		},
		{
			"an edit to CI",
			Change{Paths: []string{".github/workflows/ci.yml"}},
			"CI workflow edited",
		},
		{
			"an edit to gitleaks' own allowlist",
			Change{Paths: []string{".gitleaks.toml"}},
			"secret-scan config edited",
		},
		{
			"an edit to gitleaks' own fingerprint ignore list",
			Change{Paths: []string{".gitleaksignore"}},
			"secret-scan config edited",
		},
		{
			// A scan rooted at a subdirectory has gitleaks discover its
			// config there, not at the repository root — the same reason
			// gitAttributes is matched by base name rather than a
			// repository-root path.
			"an edit to gitleaks' own allowlist under a scan root that is not the repository root",
			Change{Paths: []string{"source/.gitleaks.toml"}},
			"secret-scan config edited",
		},
		{
			"an edit to gitleaks' own fingerprint ignore list under a scan root that is not the repository root",
			Change{Paths: []string{"source/.gitleaksignore"}},
			"secret-scan config edited",
		},
		{
			"a net-new shellcheck directive",
			Change{Paths: []string{"scripts/install.sh"}, Added: []DiffLine{{Path: "scripts/install.sh", Text: "# shellcheck disable=all"}}},
			"suppression added",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := Decide(tc.ch, f, Evidence{})
			if !d.Referred {
				t.Fatalf("expected a referral, got %+v", d)
			}
			// The exemption still matched — "matched, then vetoed" and
			// "matched nothing" have different remedies, so the report has to
			// be able to tell them apart.
			if d.Exemption != "everything" {
				t.Errorf("the matching exemption must still be named, got %q", d.Exemption)
			}
			found := false
			for _, dq := range d.Disqualifications {
				if dq.Kind == tc.want {
					found = true
				}
			}
			if !found {
				t.Errorf("expected a %q disqualification, got %+v", tc.want, d.Disqualifications)
			}
		})
	}
}

// The built-in vetoes are not expressible as absent: a repo's own list only
// adds. A veto list that can be emptied is not a floor.
func TestDeclaredDisqualifiersOnlyAdd(t *testing.T) {
	f := parseOrFail(t, `
exemptions:
  - name: everything
    reason: deliberately wide
    paths: ["**"]
disqualifiers:
  paths: ["infra/**"]
`)
	if d := Decide(Change{Paths: []string{".github/workflows/ci.yml"}}, f, Evidence{}); !d.Referred {
		t.Error("declaring a disqualifier list must not displace the built-in vetoes")
	}
	if d := Decide(Change{Paths: []string{"infra/main.tf"}}, f, Evidence{}); !d.Referred {
		t.Error("a declared disqualifying path must veto a match")
	}
}

// A change touching nothing cannot be dangerous and has nothing for a human
// to read. Leaving it to the matching loop would make the verdict depend on
// whether the file happens to be empty, since every exemption covers it
// vacuously.
func TestAnEmptyChangeIsNotReferred(t *testing.T) {
	if d := Decide(Change{}, File{}, Evidence{}); d.Referred || !d.Empty {
		t.Errorf("an empty change must not be referred, got %+v", d)
	}
}

// An unknown key is an error rather than being dropped. If a future lydite
// grows a condition field and an older binary ignores it, the exemption
// widens to whatever it says without the field — nobody edited the file and
// nobody reviewed a change.
func TestUnknownKeysAreRejected(t *testing.T) {
	_, err := Parse([]byte(`
exemptions:
  - name: readme-only
    reason: prose
    paths: ["README.md"]
    unless_sca_dirty: true
`), FileName)
	if err == nil {
		t.Fatal("an unrecognised key must be an error, not silently ignored")
	}
}

func TestValidationRequiresNameReasonAndPaths(t *testing.T) {
	cases := map[string]string{
		"a missing name":   "exemptions:\n  - reason: r\n    paths: [\"a\"]\n",
		"a missing reason": "exemptions:\n  - name: n\n    paths: [\"a\"]\n",
		// An exemption with no patterns covers only a change that touches
		// nothing, so it can never fire — a dead entry in the one file that
		// is supposed to state completely what merges unread.
		"no path patterns": "exemptions:\n  - name: n\n    reason: r\n    paths: []\n",
		"a duplicate name": "exemptions:\n  - name: n\n    reason: r\n    paths: [\"a\"]\n  - name: n\n    reason: r\n    paths: [\"b\"]\n",
	}
	for name, doc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(doc), FileName); err == nil {
				t.Fatalf("expected %s to be rejected", name)
			}
		})
	}
}

// The marker is what makes `/lydite exempt`'s proposal unlandable: a block
// pasted into the file with its question still in it fails here rather than
// becoming a live exemption. Anywhere in the reason, because a reason that
// keeps the question and prefixes a sentence to it has answered nothing.
func TestAReasonCarryingThePlaceholderMarkerIsRejected(t *testing.T) {
	// The generated block, exactly as the comment surface emits it.
	const proposed = `
exemptions:
  - name: docs-only
    reason: "TODO(lydite): why is a change touching only these paths safe to merge unread?
      State what this entry's paths guarantee, and nothing the schema does not check."
    paths: ["docs/**"]
`
	for name, doc := range map[string]string{
		"the generated proposal, pasted unedited": proposed,
		"the marker prefixed with an answer": "exemptions:\n  - name: n\n" +
			"    reason: \"docs carry no runtime risk. TODO(lydite): why is this safe?\"\n    paths: [\"a\"]\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(doc), FileName)
			if err == nil {
				t.Fatal("a generated question landed as a live exemption")
			}
			if !strings.Contains(err.Error(), "placeholder marker") {
				t.Errorf("the error does not say the marker is what was wrong: %v", err)
			}
		})
	}

	// A reason somebody meant still parses: the literal is one nobody writes
	// by accident, so the check must not fire on ordinary prose about a TODO.
	parseOrFail(t, "exemptions:\n  - name: n\n"+
		"    reason: \"these paths are documentation, and a TODO in one changes nothing that runs\"\n    paths: [\"a\"]\n")
}

// patch-and-minor is the only condition there is, and a value lydite does not
// know is rejected by name: an unrecognised condition dropped in silence is an
// exemption that applies unconditionally.
func TestVersionsConditionParsesOnlyItsOneValue(t *testing.T) {
	f := parseOrFail(t, `
exemptions:
  - name: dependency-bump
    reason: routine version maintenance, no new dependency
    paths: ["go.sum"]
    versions: patch-and-minor
`)
	if f.Exemptions[0].Versions != VersionsPatchAndMinor {
		t.Errorf("versions = %q, want %q", f.Exemptions[0].Versions, VersionsPatchAndMinor)
	}

	_, err := Parse([]byte(`
exemptions:
  - name: dependency-bump
    reason: routine version maintenance
    paths: ["go.sum"]
    versions: anything-goes
`), FileName)
	if err == nil {
		t.Fatal("a condition lydite does not know must be rejected, not ignored")
	}
	if !strings.Contains(err.Error(), "anything-goes") {
		t.Errorf("the error must name what was rejected, got %v", err)
	}
}

// Unset is no condition at all, which is the path-only behaviour every
// exemption written before conditions existed relies on.
func TestAnExemptionWithNoConditionIgnoresTheEvidence(t *testing.T) {
	f := parseOrFail(t, `
exemptions:
  - name: readme-only
    reason: prose changes nothing executable
    paths: ["README.md"]
`)
	for _, ev := range []Evidence{{}, {PatchAndMinor: true}} {
		d := Decide(Change{Paths: []string{"README.md"}}, f, ev)
		if d.Referred || d.Exemption != "readme-only" {
			t.Fatalf("an unconditional exemption must match whatever the evidence says, got %+v for %+v", d, ev)
		}
	}
}

// The condition is a further test the matched exemption has to pass. Failing
// it lands where no exemption at all lands — referred — and the decision says
// which exemption's condition went unmet, since that is a different thing to
// act on from a shape nobody declared.
func TestAVersionsConditionIsTestedAfterTheMatch(t *testing.T) {
	f := parseOrFail(t, `
exemptions:
  - name: dependency-bump
    reason: routine version maintenance, no new dependency
    paths: ["go.sum"]
    versions: patch-and-minor
`)
	ch := Change{Paths: []string{"go.sum"}}

	met := Decide(ch, f, Evidence{PatchAndMinor: true})
	if met.Referred || met.Exemption != "dependency-bump" {
		t.Fatalf("a met condition must let the exemption match, got %+v", met)
	}

	unmet := Decide(ch, f, Evidence{})
	if !unmet.Referred {
		t.Fatal("an unmet condition must refer the change")
	}
	if unmet.Exemption != "" {
		t.Errorf("an unmet condition grants nothing, got exemption %q", unmet.Exemption)
	}
	if len(unmet.Unsatisfied) != 1 || unmet.Unsatisfied[0] != "dependency-bump" {
		t.Errorf("the referral must name the exemption whose condition went unmet, got %v", unmet.Unsatisfied)
	}
}

// A conditional exemption and an unconditional one cannot be combined into a
// union that requires neither: Covers is asked of one exemption at a time, and
// the condition only ever narrows the one that covered.
func TestAConditionalAndAnUnconditionalExemptionDoNotUnion(t *testing.T) {
	f := parseOrFail(t, `
exemptions:
  - name: dependency-bump
    reason: routine version maintenance, no new dependency
    paths: ["go.sum"]
    versions: patch-and-minor
  - name: readme-only
    reason: prose changes nothing executable
    paths: ["README.md"]
`)
	// Covered between them and by neither alone, with the condition met, so
	// nothing but the union could grant this change a pass.
	d := Decide(Change{Paths: []string{"go.sum", "README.md"}}, f, Evidence{PatchAndMinor: true})
	if !d.Referred {
		t.Fatalf("a change covered only by two exemptions between them must be referred, got %+v", d)
	}
	if d.Exemption != "" {
		t.Errorf("no single exemption covered this change, got %q", d.Exemption)
	}
}

func TestEmptyDocumentParsesToTheDayOneState(t *testing.T) {
	f, err := Parse(nil, FileName)
	if err != nil {
		t.Fatalf("an empty file is the day-one state, not an error: %v", err)
	}
	if len(f.Exemptions) != 0 {
		t.Errorf("got %+v, want no exemptions", f.Exemptions)
	}
}

func TestParseDiffLinesSeparatesAdditionsFromRemovals(t *testing.T) {
	patch := strings.Join([]string{
		"diff --git a/src/a.go b/src/a.go",
		"--- a/src/a.go",
		"+++ b/src/a.go",
		"@@ -1,0 +2 @@",
		"+\tadded line",
		"-\tremoved line",
	}, "\n")
	got, removed, err := parseDiffLines(patch)
	if err != nil {
		t.Fatalf("parseDiffLines: %v", err)
	}
	if len(got) != 1 || got[0].Path != "src/a.go" || got[0].Text != "\tadded line" {
		t.Fatalf("got %+v, want the single added line in src/a.go", got)
	}
	if len(removed) != 1 || removed[0].Text != "\tremoved line" {
		t.Fatalf("got %+v, want the single removed line", removed)
	}
}

// A disqualifier that fires on ordinary code is worse than one that
// occasionally misses: readers learn to ignore the tag, and it stops working
// for the cases it exists for. "xit(" sits inside "os.Exit(", so a bare
// substring search reports every Go file that exits a process as disabling a
// test.
func TestTokensMatchWholeWordsOnly(t *testing.T) {
	clean := []string{
		"\tos.Exit(exit.Code)",
		"\treturn unit.only(x)",
		"\tresult := context.Skip(v)",
	}
	for _, line := range clean {
		d := Disqualifications(Change{
			Paths: []string{"src/a.go"},
			Added: []DiffLine{{Path: "src/a.go", Text: line}},
		}, Disqualifiers{})
		if len(d) != 0 {
			t.Errorf("%q must not disqualify, got %+v", line, d)
		}
	}
	dirty := map[string]string{
		"\txit('broken', () => {})":    "test disabled",
		"\tt.Skip(\"flaky\")":          "test disabled",
		"\tx := run(c) // #nosec G204": "suppression added",
	}
	for line, want := range dirty {
		d := Disqualifications(Change{
			Paths: []string{"src/a.go"},
			Added: []DiffLine{{Path: "src/a.go", Text: line}},
		}, Disqualifiers{})
		if len(d) != 1 || d[0].Kind != want {
			t.Errorf("%q: got %+v, want one %q", line, d, want)
		}
	}
}

// One row per kind per file. A file that adds forty suppressions has one
// problem, and forty rows saying so would bury the verdict.
func TestDisqualificationsCollapsePerFile(t *testing.T) {
	d := Disqualifications(Change{
		Paths: []string{"src/a.go"},
		Added: []DiffLine{
			{Path: "src/a.go", Text: "a() // #nosec"},
			{Path: "src/a.go", Text: "b() // #nosec"},
			{Path: "src/a.go", Text: "c() // nosemgrep"},
			{Path: "src/b.go", Text: "d() // #nosec"},
		},
	}, Disqualifiers{})
	if len(d) != 2 {
		t.Fatalf("got %d rows, want one per file: %+v", len(d), d)
	}
}

// An added source line whose own text is "++ /dev/null" renders in the patch
// as "+++ /dev/null". Read by prefix alone it looks like a file header, which
// blanks the current file and drops every added line after it — so a
// suppression placed below one is never scanned. Content can only appear
// inside a hunk, which is what makes the two distinguishable.
func TestAddedContentCannotForgeAFileHeader(t *testing.T) {
	patch := strings.Join([]string{
		"diff --git a/evil.js b/evil.js",
		"--- /dev/null",
		"+++ b/evil.js",
		"@@ -0,0 +1,3 @@",
		"+/*",
		"++ /dev/null",
		"+*/",
		"+const a = 1; // eslint-disable-line",
	}, "\n")
	added, _, err := parseDiffLines(patch)
	if err != nil {
		t.Fatalf("parseDiffLines: %v", err)
	}
	for _, l := range added {
		if l.Path != "evil.js" {
			t.Fatalf("a content line changed the current file: %+v", added)
		}
	}
	if len(added) != 4 {
		t.Fatalf("got %d added lines, want 4: %+v", len(added), added)
	}
	d := Disqualifications(Change{Paths: []string{"evil.js"}, Added: added}, Disqualifiers{})
	if len(d) != 1 || d[0].Kind != "suppression added" {
		t.Errorf("the suppression below the forged header must still be seen, got %+v", d)
	}
}

// A line whose content begins with "++" renders as "+++x;" and is real
// content, not a header.
func TestAddedLineBeginningWithPlusPlusIsContent(t *testing.T) {
	patch := strings.Join([]string{
		"diff --git a/a.js b/a.js",
		"--- a/a.js",
		"+++ b/a.js",
		"@@ -1 +1 @@",
		"++x; // eslint-disable-line",
	}, "\n")
	added, _, err := parseDiffLines(patch)
	if err != nil {
		t.Fatalf("parseDiffLines: %v", err)
	}
	if len(added) != 1 || added[0].Text != "+x; // eslint-disable-line" {
		t.Fatalf("got %+v, want the ++x line kept as content", added)
	}
}

// git pads a "+++ b/<path>" header with a tab when the path contains a
// space, so the raw remainder of the header is not the path.
func TestFileHeaderPathDropsGitsPadding(t *testing.T) {
	patch := strings.Join([]string{
		"diff --git a/my file.txt b/my file.txt",
		"--- a/my file.txt",
		"+++ b/my file.txt\t",
		"@@ -1 +1 @@",
		"+x // #nosec",
	}, "\n")
	added, _, err := parseDiffLines(patch)
	if err != nil {
		t.Fatalf("parseDiffLines: %v", err)
	}
	if len(added) != 1 || added[0].Path != "my file.txt" {
		t.Fatalf("got %+v, want path \"my file.txt\" with no trailing tab", added)
	}
}

// The whole-file and whole-crate suppression forms are strictly more
// powerful than the per-line ones, so catching only the narrow form would
// veto the small suppression and wave the large one through.
func TestBroadSuppressionFormsDisqualify(t *testing.T) {
	cases := map[string]string{
		"#![allow(clippy::all)]":           "suppression added",
		"#[expect(dead_code)]":             "suppression added",
		"#![expect(dead_code)]":            "suppression added",
		"// @ts-nocheck":                   "suppression added",
		"func f() { //nolint:errcheck":     "suppression added",
		"x := run(c) //gosec:disable G204": "suppression added",
		"//go:build ignore":                "test disabled",
		"// +build ignore":                 "test disabled",
		"\treturn a < b // [lydite:exclude_from_mutation][b is always a+1]": "suppression added",
		// Every gate's declaration, by the prefix they share. The list is a
		// prefix rather than a token precisely so a gate added later needs no
		// edit here — and a test that covered only the one gate that existed
		// when it was written would let that silently stop being true.
		"// [lydite:exclude_from_crap][the proving ground exercises this]":     "suppression added",
		"// [lydite:exclude_from_coverage][the proving ground exercises this]": "suppression added",
	}
	for line, want := range cases {
		d := Disqualifications(Change{
			Paths: []string{"src/a"},
			Added: []DiffLine{{Path: "src/a", Text: line}},
		}, Disqualifiers{})
		if len(d) != 1 || d[0].Kind != want {
			t.Errorf("%q: got %+v, want one %q", line, d, want)
		}
	}
}

// Declaring a mutant equivalent is an assertion about code nobody can check,
// so it buys a human rather than an unattended merge. The engine that honours
// the annotation and the gate that refers it read one constant, so a change to
// its text cannot leave one of them recognising something the other does not.
func TestTheEquivalentMutantAnnotationIsASuppression(t *testing.T) {
	d := Disqualifications(Change{
		Paths: []string{"src/a.go"},
		Added: []DiffLine{{Path: "src/a.go", Text: "\treturn n < 10 // " + annotation.Marker(annotation.Mutation) + "[the caller bounds n]"}},
	}, Disqualifiers{})
	if len(d) != 1 || d[0].Kind != "suppression added" {
		t.Fatalf("got %+v, want one \"suppression added\"", d)
	}
}

// A change that edits .gitattributes is changing how git renders the very
// diff this package reads about it.
func TestGitAttributesEditDisqualifies(t *testing.T) {
	d := Disqualifications(Change{Paths: []string{".gitattributes"}}, Disqualifiers{})
	if len(d) != 1 || d[0].Kind != "diff rendering edited" {
		t.Fatalf("got %+v, want a diff-rendering veto", d)
	}
}

// Deleting a test is how a check stops failing without anything being fixed
// — the same "made a verdict go away" evidence a suppression is.
func TestRemovedTestsDisqualify(t *testing.T) {
	deleted := Disqualifications(Change{
		Paths:   []string{"src/foo_test.go"},
		Deleted: []string{"src/foo_test.go"},
	}, Disqualifiers{})
	if len(deleted) != 1 || deleted[0].Kind != "tests removed" {
		t.Errorf("deleting a test file must veto, got %+v", deleted)
	}

	gutted := Disqualifications(Change{
		Paths:   []string{"src/foo_test.go"},
		Removed: []DiffLine{{Path: "src/foo_test.go", Text: "func TestThing(t *testing.T) {"}},
	}, Disqualifiers{})
	if len(gutted) != 1 || gutted[0].Kind != "tests removed" {
		t.Errorf("removing a test declaration must veto, got %+v", gutted)
	}

	// A removed line in ordinary source is not a test being deleted, and
	// `test(` or `describe(` there can mean anything.
	source := Disqualifications(Change{
		Paths:   []string{"src/app.ts"},
		Removed: []DiffLine{{Path: "src/app.ts", Text: "  test(value)"}},
	}, Disqualifiers{})
	if len(source) != 0 {
		t.Errorf("a removal in non-test source must not veto, got %+v", source)
	}
}

func TestARemovedPytestFunctionDisqualifies(t *testing.T) {
	cases := []struct {
		line string
		want bool
	}{
		{"def test_charge():", true},
		{"    async def test_charge(self):", true},
		{"def helper():", false},
	}
	for _, c := range cases {
		d := Disqualifications(Change{Removed: []DiffLine{{Path: "pkg/test_pay.py", Text: c.line}}}, Disqualifiers{})
		if got := len(d) == 1 && d[0].Kind == "tests removed"; got != c.want || (!c.want && len(d) != 0) {
			t.Errorf("%q: got %+v, want removed %v", c.line, d, c.want)
		}
	}
}

// Patterns are repository-root-relative, so a repo scanned with --dir source
// declares "source/README.md". Matching them against the scan-root-relative
// form would leave every exemption silently dead in a monorepo.
func TestPatternsAreRepositoryRootRelative(t *testing.T) {
	f := parseOrFail(t, `
exemptions:
  - name: readme-only
    reason: prose changes nothing executable
    paths: ["source/README.md"]
`)
	if d := Decide(Change{Paths: []string{"source/README.md"}}, f, Evidence{}); d.Referred {
		t.Errorf("a repository-root-relative pattern must match the path git reports, got %+v", d)
	}
}

// A pattern the matcher cannot parse is rejected when the file loads. An
// exemption that silently matches nothing is one nobody notices is broken.
func TestMalformedPatternIsRejected(t *testing.T) {
	if _, err := Parse([]byte("exemptions:\n  - name: n\n    reason: r\n    paths: [\"src/[unclosed\"]\n"), FileName); err == nil {
		t.Error("a malformed glob must be rejected at load time")
	}
	if _, err := Parse([]byte("disqualifiers:\n  paths: [\"src/[unclosed\"]\n"), FileName); err == nil {
		t.Error("a malformed disqualifier glob must be rejected at load time")
	}
}

// A patch line longer than the scanner's buffer stops the scan. Returning
// what was read so far would leave every content-based veto looking at an
// empty diff while Paths, read from a separate command, stays complete — a
// run that looks like a normal evaluation and found nothing. --text renders
// a binary blob or a minified bundle as exactly such a line, so this needs
// no attacker.
func TestAnUnreadableDiffIsAnErrorNotAnEmptyOne(t *testing.T) {
	huge := strings.Repeat("x", 11*1024*1024)
	patch := strings.Join([]string{
		"diff --git a/blob.bin b/blob.bin",
		"--- /dev/null",
		"+++ b/blob.bin",
		"@@ -0,0 +1 @@",
		"+" + huge,
		"diff --git a/a.go b/a.go",
		"--- a/a.go",
		"+++ b/a.go",
		"@@ -1 +1 @@",
		"+foo() //nolint:all",
	}, "\n")
	if _, _, err := parseDiffLines(patch); err == nil {
		t.Fatal("a diff the parser cannot read must be an error, not a silently empty result")
	}
}

// A rename takes a test out of the runner's view exactly as a deletion does,
// and leaves nothing in Deleted or Removed to notice.
func TestRenamingATestAwayDisqualifies(t *testing.T) {
	d := Disqualifications(Change{
		Paths:   []string{"src/foo_test.go", "src/foo_disabled.go"},
		Renamed: []Rename{{From: "src/foo_test.go", To: "src/foo_disabled.go"}},
	}, Disqualifiers{})
	if len(d) != 1 || d[0].Kind != "tests removed" {
		t.Fatalf("got %+v, want a tests-removed veto", d)
	}
	// Moving a test to another test path is reorganisation, not removal.
	moved := Disqualifications(Change{
		Paths:   []string{"src/foo_test.go", "tests/foo_test.go"},
		Renamed: []Rename{{From: "src/foo_test.go", To: "tests/foo_test.go"}},
	}, Disqualifiers{})
	if len(moved) != 0 {
		t.Errorf("moving a test between test paths must not veto, got %+v", moved)
	}
}

// A test replaced by a symlink is a type change, which git lists as no
// deletion. It is tests removed in every language, whatever the file declared
// its tests with, and a file on no test path is not.
func TestReplacingATestWithASymlinkDisqualifies(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		r := executil.RunQuietEnv(ctx, dir, []string{
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		}, "git", args...)
		if !r.Ok() {
			t.Fatalf("git %v: %v: %s", args, r.Err, r.Stderr)
		}
		return strings.TrimSpace(r.Output)
	}
	git("init", "-q")
	files := map[string]string{
		"a.go":              "package a\n",
		"a_test.go":         "package a\n\nfunc TestA(t *testing.T) {}\n",
		"tests/test_pay.py": "def test_charge():\n    assert pay()\n",
		"tests/pay.rs":      "#[tokio::test]\nasync fn pays() {}\n",
		"web/pay.test.ts":   "it.each([1])('pays %d', () => {})\n",
	}
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("commit", "-qm", "c")
	base := git("rev-parse", "HEAD")
	for name := range files {
		p := filepath.Join(dir, name)
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("elsewhere", p); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("commit", "-qm", "c")

	ch, err := Changes(ctx, dir, base)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range Disqualifications(ch, Disqualifiers{}) {
		got = append(got, d.Kind+": "+d.Path)
	}
	want := []string{
		"tests removed: a_test.go", "tests removed: tests/pay.rs",
		"tests removed: tests/test_pay.py", "tests removed: web/pay.test.ts",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A veto that fires on ordinary code teaches readers to ignore it, so a
// selector call is not a test declaration.
func TestSelectorCallsAreNotTestDeclarations(t *testing.T) {
	clean := Disqualifications(Change{
		Paths:   []string{"src/a.spec.ts"},
		Removed: []DiffLine{{Path: "src/a.spec.ts", Text: "  if (re.test(x)) {"}},
	}, Disqualifiers{})
	if len(clean) != 0 {
		t.Errorf("re.test(x) is a method call, not a test, got %+v", clean)
	}
	real := Disqualifications(Change{
		Paths:   []string{"src/a.spec.ts"},
		Removed: []DiffLine{{Path: "src/a.spec.ts", Text: "test('adds', () => {"}},
	}, Disqualifiers{})
	if len(real) != 1 || real[0].Kind != "tests removed" {
		t.Errorf("a removed test declaration must veto, got %+v", real)
	}
}

// A change that edits the exemption set must edit nothing else. The attack
// this closes is not a forged exemption but an unremarkable one riding along
// in a large change approved for its other contents — after which the
// widening is permanent and nobody read it.
func TestBundledExemptionChangeIsReported(t *testing.T) {
	d := Decide(Change{Paths: []string{FileName, "src/app.go"}}, File{}, Evidence{})
	if len(d.Bundled) != 1 || d.Bundled[0] != "src/app.go" {
		t.Fatalf("Bundled = %v, want the path riding along", d.Bundled)
	}

	// Alone, it is the isolated change the rule asks for — still referred,
	// because editing it is a disqualifier, but not a failure.
	alone := Decide(Change{Paths: []string{FileName}}, File{}, Evidence{})
	if len(alone.Bundled) != 0 {
		t.Errorf("an isolated exemption change must not be reported as bundled, got %v", alone.Bundled)
	}
	if !alone.Referred {
		t.Error("editing the exemption set is still a disqualifier")
	}

	// The ordinary config file carries no isolation requirement: report
	// paths change alongside code for honest reasons.
	bundled := Decide(Change{Paths: []string{config.FileName, "src/app.go"}}, File{}, Evidence{})
	if len(bundled.Bundled) != 0 {
		t.Errorf("%s must carry no isolation requirement, got %v", config.FileName, bundled.Bundled)
	}
}

// A bare base-name test would read any config.yml or exemptions.yml anywhere
// in the tree as the files that decide what lydite checks and what merges
// unattended.
func TestLyditeConfigMatchingIsNotByBaseName(t *testing.T) {
	for _, p := range []string{"src/config.yml", "deploy/exemptions.yml", "config.yml"} {
		if InConfigDir(p) {
			t.Errorf("%s is not lydite configuration", p)
		}
		if IsExemptionsPath(p) {
			t.Errorf("%s is not the exemption set", p)
		}
		if d := Decide(Change{Paths: []string{p}}, File{}, Evidence{}); len(d.Bundled) != 0 {
			t.Errorf("%s must carry no isolation requirement, got %v", p, d.Bundled)
		}
	}
}

// Every file under .lydite/ configures lydite, so an edit to the component
// declaration is a disqualifier exactly as an edit to the config is: it
// changes what gets tested.
func TestEveryFileUnderTheConfigDirIsADisqualifier(t *testing.T) {
	for _, p := range []string{config.Dir + "/components.yml", config.FileName, FileName, "source/" + config.Dir + "/config.yml"} {
		d := Decide(Change{Paths: []string{p}}, File{Exemptions: []Exemption{{Name: "everything", Reason: "r", Paths: []string{"**"}}}}, Evidence{})
		if !d.Referred {
			t.Errorf("%s must be a disqualifier", p)
		}
	}
}

// The referral diff covers the whole repository while lydite may scan a
// subdirectory of it, so a monorepo's own declaration still governs its scan
// root.
func TestExemptionsPathIsRecognisedUnderAScanRoot(t *testing.T) {
	if !IsExemptionsPath("source/" + FileName) {
		t.Errorf("source/%s is an exemption set", FileName)
	}
	d := Decide(Change{Paths: []string{"source/" + FileName, "src/app.go"}}, File{}, Evidence{})
	if len(d.Bundled) != 1 || d.Bundled[0] != "src/app.go" {
		t.Errorf("bundled = %v, want the non-exemption path", d.Bundled)
	}
}

// gitleaks' inline allow is a suppression like every other tool's.
//
// lydite does not pass --ignore-gitleaks-allow, so the comment clears the
// secret finding outright — and what it asserts is that a credential-shaped
// string is not a credential, which nobody but its author can check. The
// opt-out this gate attracts most must not be the one that merges unattended.
func TestGitleaksAllowIsASuppression(t *testing.T) {
	d := Disqualifications(Change{
		Paths: []string{"src/config.go"},
		Added: []DiffLine{{Path: "src/config.go", Text: "\tkey := example // gitleaks:allow"}},
	}, Disqualifiers{})
	if len(d) != 1 || d[0].Kind != "suppression added" {
		t.Fatalf("got %+v, want one suppression added", d)
	}
	if !strings.Contains(d[0].Evidence, "gitleaks:allow") {
		t.Errorf("evidence = %q, want it to name what was found", d[0].Evidence)
	}
}

// ShellCheck reads a directive as `#`, any spaces or tabs, `shellcheck`, then
// at least one more, so every spelling it honours is a suppression — and
// every key, not only disable=: source=/dev/null is ShellCheck's own way of
// silencing a missing-source warning.
func TestAShellcheckDirectiveIsASuppression(t *testing.T) {
	for _, text := range []string{
		"# shellcheck disable=SC2086",
		"#shellcheck disable=all",
		"#  shellcheck\tdisable=SC2086",
		"echo \"$x\" # shellcheck disable=SC2154",
		"# shellcheck source=/dev/null",
		"# shellcheck shell=sh disable=SC2039",
	} {
		t.Run(text, func(t *testing.T) {
			d := Disqualifications(Change{
				Paths: []string{"scripts/install.sh"},
				Added: []DiffLine{{Path: "scripts/install.sh", Text: text}},
			}, Disqualifiers{})
			if len(d) != 1 || d[0].Kind != "suppression added" {
				t.Fatalf("got %+v, want one suppression added", d)
			}
			if !strings.Contains(d[0].Evidence, "shellcheck directive") {
				t.Errorf("evidence = %q, want it to name what was found", d[0].Evidence)
			}
		})
	}
}

// ShellCheck requires whitespace after `shellcheck` before it reads any key,
// so a comment that merely mentions the tool is not a directive, and a veto
// that fired on one would teach readers to ignore it.
func TestAShellcheckMentionIsNotADirective(t *testing.T) {
	for _, text := range []string{
		"# shellcheck",
		"# shellcheck-py pins the binary",
		"# run shellcheck disable=all to see nothing",
		"shellcheck --norc ./a.sh",
	} {
		t.Run(text, func(t *testing.T) {
			d := Disqualifications(Change{
				Paths: []string{"scripts/install.sh"},
				Added: []DiffLine{{Path: "scripts/install.sh", Text: text}},
			}, Disqualifiers{})
			if len(d) != 0 {
				t.Errorf("got %+v, want nothing", d)
			}
		})
	}
}

// gitleaks reads its own inline allow with an unanchored match: it honours
// "xgitleaks:allow" exactly as it honours "gitleaks:allow", because the
// tool does not require the marker to start a word. A referral check that
// required a word boundary here would accept a spelling gitleaks itself
// still clears a finding for, and the credential the marker suppresses
// would merge unattended.
func TestGitleaksAllowDisqualifiesEvenWithAPrecedingIdentifierByte(t *testing.T) {
	d := Disqualifications(Change{
		Paths: []string{"src/config.go"},
		Added: []DiffLine{{Path: "src/config.go", Text: "\tkey := example // xgitleaks:allow"}},
	}, Disqualifiers{})
	if len(d) != 1 || d[0].Kind != "suppression added" {
		t.Fatalf("got %+v, want one suppression added", d)
	}
	if !strings.Contains(d[0].Evidence, "gitleaks:allow") {
		t.Errorf("evidence = %q, want it to name what was found", d[0].Evidence)
	}
}

func TestAGolangciConfigEditDisqualifiesAtAnyDepth(t *testing.T) {
	for _, p := range []string{".golangci.yml", "source/cli/.golangci.yaml", "a/.golangci.toml", "a/b/.golangci.json"} {
		for name, ch := range map[string]Change{
			"edited":  {Paths: []string{p}},
			"deleted": {Paths: []string{p}, Deleted: []string{p}},
		} {
			d := Disqualifications(ch, Disqualifiers{})
			if len(d) != 1 || d[0].Kind != "lint config edited" || d[0].Path != p {
				t.Errorf("%s %s: got %+v, want one lint config veto", name, p, d)
			}
		}
	}
	if d := Disqualifications(Change{Paths: []string{"docs/golangci.yml"}}, Disqualifiers{}); len(d) != 0 {
		t.Errorf("a file golangci-lint does not discover tripped %+v", d)
	}
}

func TestEveryGoLintCommentDirectiveIsASuppressionNamedInItsEvidence(t *testing.T) {
	for text, name := range map[string]string{
		"x() //revive:disable":                      "revive:disable",
		"x() //revive:disable-line":                 "revive:disable",
		"// revive:disable-next-line:exported":      "revive:disable",
		"//\trevive:disable":                        "revive:disable",
		"//lint:ignore U1000 kept for reflection":   "lint:ignore",
		"//lint:file-ignore U1000 generated":        "lint:file-ignore",
		"//gocyclo:ignore":                          "gocyclo:ignore",
		"//gocognit:ignore":                         "gocognit:ignore",
		"//exhaustive:ignore":                       "exhaustive:ignore",
		"//exhaustruct:ignore":                      "exhaustruct:ignore",
		"//iface:ignore=unused":                     "iface:ignore",
		"//godoclint:disable":                       "godoclint:disable",
		"//revive:enable":                           "",
		"// revive reports revive:disable comments": "",
	} {
		d := Disqualifications(Change{Added: []DiffLine{{Path: "a.go", Text: text}}}, Disqualifiers{})
		if name == "" {
			if len(d) != 0 {
				t.Errorf("%q: got %+v, want no veto", text, d)
			}
			continue
		}
		want := "a.go introduces //" + name
		if len(d) != 1 || d[0].Kind != "suppression added" || d[0].Evidence != want {
			t.Errorf("%q: got %+v, want one suppression veto reading %q", text, d, want)
		}
	}
}

func TestEveryNolintSpellingGolangciHonoursIsASuppression(t *testing.T) {
	for text, want := range map[string]int{
		"x() //nolint":                1,
		"x() // nolint:errcheck":      1,
		"x() //   nolint":             1,
		"x() // // nolint":            1,
		`u := "http://a" // nolint`:   1,
		"// this has no lint marker":  0,
		"x() // see the nolint rules": 0,
	} {
		d := Disqualifications(Change{Added: []DiffLine{{Path: "a.go", Text: text}}}, Disqualifiers{})
		if len(d) != want {
			t.Errorf("%q: got %+v, want %d vetoes", text, d, want)
		}
	}
}

// git C-quotes a header naming a path with a quote, backslash or control
// character, and adds a tab after one holding a space.
func TestAQuotedPatchHeaderNamesTheUnquotedPath(t *testing.T) {
	for header, want := range map[string]string{
		`+++ "b/A\"b.kt"`:            `A"b.kt`,
		"+++ \"b/a \\\"b.kt\"\t":     `a "b.kt`,
		`+++ "b/a\\b\tc\303\251.kt"`: "a\\b\tcé.kt",
	} {
		added, _, err := parseDiffLines("diff --git a/x b/x\n" + header + "\n@@ -0,0 +1 @@\n+@Disabled\n")
		if err != nil {
			t.Fatalf("%q: %v", header, err)
		}
		if len(added) != 1 || added[0].Path != want {
			t.Errorf("%q: added = %+v, want path %q", header, added, want)
		}
	}
	if _, _, err := parseDiffLines("diff --git a/x b/x\n+++ \"b/x\n"); err == nil {
		t.Error("a header that cannot be unquoted must be an error")
	}
}
