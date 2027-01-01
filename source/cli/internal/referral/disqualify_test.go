package referral

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/annotation"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/treesitter"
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

// Every single-line spelling of a disabling annotation refers a Kotlin file, and
// no look-alike name does. The imports decide it and the
// path does not, since Room spells a production annotation the same way.
func TestAnAddedKotlinDisablingAnnotationIsATestDisabled(t *testing.T) {
	const (
		junit = "import org.junit.*\nimport org.junit.jupiter.api.*\n"
		room  = "import androidx.room.*\n"
	)
	cases := []struct {
		path, imports, text string
		want                bool
	}{
		{"A.kt", junit, "@Disabled", true},
		{"src/test/kotlin/A.kt", junit, `    @Ignore("flaky")`, true},
		{"A.kt", junit, `@org.junit.jupiter.api.Disabled("x") class ShipsTest {`, true},
		{"src/test/kotlin/A.kt", junit, "@org.junit.Ignore", true},
		{"src/test/kotlin/A.kt", junit, "@file:Ignore", true},
		{"src/test/kotlin/A.kt", junit, "@[Ignore Test]", true},
		{"src/test/kotlin/A.kt", junit, `@[Tags(["a"]) org.junit.Ignore]`, true},
		{"src/main/kotlin/User.kt", room, "@Ignore val avatar: Bitmap? = null", false},
		{"src/test/kotlin/User.kt", room, "@Ignore val avatar: Bitmap? = null", false},
		{"src/test/kotlin/User.kt", junit, "@androidx.room.Ignore val avatar: Bitmap? = null", false},
		{"src/smoke/kotlin/A.kt", junit, "@Ignore", true},
		{"A.kt", junit, "@androidx.room.Ignore @Ignore", true},
		{"A.kt", junit, "@[androidx.room.Ignore Ignore]", true},
		{"src/main/kotlin/A.kt", junit, "@Ignore @Disabled", true},
		{"A.kt", room, "typealias Slow = org.junit.jupiter.api.Disabled", true},
		{"A.kt", junit, "internal typealias Slow = Ignore", true},
		{"A.kt", room, "typealias Slow = Ignore", false},
		{"A.kt", junit, "@DisabledOnOs(OS.LINUX)", false},
		{"A.kt", "import org.junit.jupiter.api.condition.*\n", "@DisabledOnOs(OS.LINUX)", true},
		{"A.kt", junit, `@org.junit.jupiter.api.condition.EnabledIf("never")`, true},
		{"A.kt", junit, "val Disabled = 1", false},
		{"A.kt", junit, "@`Ignore`", true},
		{"A.kt", junit, "@org . `junit` . Ignore", true},
		{"A.kt", junit, "@file : `Ignore`", true},
		{"A.kt", junit, "@[Test `Ignore`]", true},
		{"A.kt", junit, "@[Test org . junit . Ignore]", true},
		{"A.kt", junit, "@[androidx . room . Ignore]", false},
		{"A.kt", "import org.junit.Ignore as Übé\n", "@Übé", true},
		{"A.kt", "import org.junit.Ignore as Übé\n", "@[Übé]", true},
		{"A.kt", "import org.junit.Ignore as Übé\n", "@Übéx", false},
		{"A.kt", "import org.junit.Ignore as `not now`\n", "@`not now` fun f() {}", true},
		{"A.kt", junit, "@Tag(\"@`\") @Ignore fun `f g`() {}", true},
		{"A.kt", junit, "@[Tag(\"`\") Ignore] fun `f g`() {}", true},
		{"A.kt", junit, "@[Tag(\"a.`\") Ignore] fun `f g`() {}", true},
		{"A.kt", room, "typealias `Slow = r` = org . junit . `Ignore`", true},
		{"A.kt", room, "typealias`Slow`=org.junit.Ignore", true},
		{"A.kt", room, "typealias Lángsam = org.junit.Ignore", true},
	}
	for _, c := range cases {
		_, scope, err := treesitter.KotlinAnnotations("A.kt", []byte(c.imports))
		if err != nil {
			t.Fatal(err)
		}
		d := Disqualifications(Change{
			Added:        []DiffLine{{Path: c.path, Text: c.text}},
			KotlinScopes: map[string]treesitter.KotlinScope{c.path: scope},
		}, Disqualifiers{})
		if got := len(d) == 1 && d[0].Kind == "test disabled"; got != c.want || (!c.want && len(d) != 0) {
			t.Errorf("%s %q: got %+v, want disabled %v", c.path, c.text, d, c.want)
		}
	}
}

// No import is read for Java, so a test path is what makes a disabling name a
// test's, and a qualified name known to be a production annotation's is none.
func TestAnAddedJavaDisablingAnnotationOnATestPathIsATestDisabled(t *testing.T) {
	for _, c := range []struct {
		path, text string
		want       bool
	}{
		{"src/test/java/A.java", "    @Disabled", true},
		{"src/test/java/A.java", `@Ignore("flaky") @Test public void pays() {`, true},
		{"src/test/java/A.java", "@org.junit.jupiter.api.Disabled", true},
		{"src/test/java/A.java", "@DisabledOnOs(OS.LINUX)", true},
		{"src/test/java/A.java", "@androidx.room.Ignore", false},
		{"src/test/java/A.java", "@Test", false},
		{"src/test/java/A.java", "import org.junit.Ignore;", false},
		{"src/main/java/User.java", "@Ignore", false},
		{"src/main/java/User.java", "@Disabled", false},
		{"src/test/resources/a.txt", "@Disabled", false},
	} {
		d := Disqualifications(Change{Added: []DiffLine{{Path: c.path, Text: c.text}}}, Disqualifiers{})
		if got := len(d) == 1 && d[0].Kind == "test disabled"; got != c.want || (!c.want && len(d) != 0) {
			t.Errorf("%s %q: got %+v, want disabled %v", c.path, c.text, d, c.want)
		}
	}
}

// A test directory does not keep a file in the suite once its name is not
// Kotlin's.
func TestAKotlinTestRenamedOutOfKotlinIsATestRemoved(t *testing.T) {
	cases := []struct {
		to   string
		want bool
	}{
		{"src/test/kotlin/PayTest.kt.txt", true},
		{"src/test/kotlin/PaymentTest.kt", false},
	}
	for _, c := range cases {
		d := Disqualifications(Change{Renamed: []Rename{{From: "src/test/kotlin/PayTest.kt", To: c.to}}}, Disqualifiers{})
		if got := len(d) == 1 && d[0].Kind == "tests removed"; got != c.want || (!c.want && len(d) != 0) {
			t.Errorf("%s: got %+v, want removed %v", c.to, d, c.want)
		}
	}
}

// A test directory keeps the path a test path, while pytest and `go test`
// collect by the file's name.
func TestAPythonOrGoTestRenamedOutOfItsTestNameIsATestRemoved(t *testing.T) {
	cases := []struct {
		from, to string
		want     bool
	}{
		{"tests/test_pay.py", "tests/pay.py", true},
		{"tests/test_pay.py", "tests/test_payment.py", false},
		{"tests/pay_test.go", "tests/pay.go", true},
	}
	for _, c := range cases {
		d := Disqualifications(Change{Renamed: []Rename{{From: c.from, To: c.to}}}, Disqualifiers{})
		if got := len(d) == 1 && d[0].Kind == "tests removed"; got != c.want || (!c.want && len(d) != 0) {
			t.Errorf("%s -> %s: got %+v, want removed %v", c.from, c.to, d, c.want)
		}
	}
}

// A package directory named `test` does not keep a file in the suite once it
// has left every test source set.
func TestAKotlinTestMovedOutOfItsTestSourceSetIsATestRemoved(t *testing.T) {
	cases := []struct {
		to   string
		want bool
	}{
		{"src/testFixtures/kotlin/com/acme/test/PayTest.kt", true},
		{"src/integrationTest/kotlin/com/acme/test/PayTest.kt", false},
	}
	for _, c := range cases {
		d := Disqualifications(Change{Renamed: []Rename{{From: "src/test/kotlin/com/acme/test/PayTest.kt", To: c.to}}}, Disqualifiers{})
		if got := len(d) == 1 && d[0].Kind == "tests removed"; got != c.want || (!c.want && len(d) != 0) {
			t.Errorf("%s: got %+v, want removed %v", c.to, d, c.want)
		}
	}
}

// Adding an alias of a test annotation outside a test path takes no test away, and
// whatever later stops it standing for one does.
func TestLosingATestTypealiasRefersWhereverItsFileIs(t *testing.T) {
	const name = "src/testFixtures/kotlin/Aliases.kt"
	dir, git, write, commit := kotlinRepo(t)
	kinds := func(base string) []string {
		t.Helper()
		ch, err := Changes(context.Background(), dir, base)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, d := range Disqualifications(ch, Disqualifiers{}) {
			out = append(out, d.Kind+" "+d.Path)
		}
		return out
	}
	filler := strings.Repeat("// shared by every test\n", 20)
	write("src/test/kotlin/PayTest.kt", "class PayTest {\n    @Case\n    fun pays() {}\n}\n")
	commit()
	start := git("rev-parse", "HEAD")

	write(name, "typealias Case = org.junit.Test\n"+filler)
	commit()
	added := git("rev-parse", "HEAD")
	if got := kinds(start); len(got) != 0 {
		t.Errorf("alias added: got %q, want none", got)
	}

	want := []string{"tests removed " + name}
	write(name, "typealias Case = com.acme.Nop\n"+filler)
	commit()
	if got := kinds(added); !slices.Equal(got, want) {
		t.Errorf("alias repointed: got %q, want %q", got, want)
	}

	git("reset", "-q", "--hard", added)
	git("mv", name, name+".txt")
	commit()
	if got := kinds(added); !slices.Equal(got, want) {
		t.Errorf("alias renamed out of Kotlin: got %q, want %q", got, want)
	}
}

func TestARemovedTestAnnotationIsATestRemoved(t *testing.T) {
	cases := []struct {
		path, text string
		want       bool
	}{
		{"src/test/kotlin/A.kt", "    @Test", true},
		{"src/test/kotlin/A.kt", "@org.junit.jupiter.api.Test fun ships() {", true},
		{"src/test/kotlin/A.kt", "@[JvmStatic Test]", true},
		{"src/test/kotlin/A.kt", "@ParameterizedTest", true},
		{"src/test/kotlin/A.kt", "@RepeatedTest(3)", true},
		{"src/test/kotlin/A.kt", "@TestFactory", true},
		{"src/test/kotlin/A.kt", "@org.junit.jupiter.api.TestTemplate", true},
		{"src/test/kotlin/A.kt", "@TestOnly", false},
		{"src/main/kotlin/A.kt", "@Test", false},
		{"src/test/java/A.java", "@Test", true},
		{"src/test/java/A.java", "@org.junit.jupiter.api.Test", true},
		{"src/test/java/A.java", "@Override", false},
		{"src/main/java/A.java", "@Test", false},
	}
	for _, c := range cases {
		d := Disqualifications(Change{Removed: []DiffLine{{Path: c.path, Text: c.text}}}, Disqualifiers{})
		if got := len(d) == 1 && d[0].Kind == "tests removed"; got != c.want || (!c.want && len(d) != 0) {
			t.Errorf("%s %q: got %+v, want removed %v", c.path, c.text, d, c.want)
		}
	}
}

// A value, an argument or a comment in a declaration can be a credential, so the
// evidence stops at the end of the words that name it.
func TestTheEvidenceQuotesOnlyTheNameOfADeclaration(t *testing.T) {
	const imports, group = "import org.junit.Ignore as Skip\n\nclass A {\n", "    @[\n        Skip\n    ]\n"
	for declaration, want := range map[string]string{
		`val key = "s3cret"`:                             "val key",
		`fun f(key: String = "s3cret") {}`:               "fun f",
		`class B(val i: Int) : Base("s3cret") {}`:        "class B",
		`fun f() { @Skip "s3cret" }`:                     "fun f",
		`fun login() /* pw: s3cret */ { g() }`:           "fun login",
		`class T : Base(s3cret)`:                         "class T",
		`class T : Base(4815)`:                           "class T",
		"fun `pays s_2`() {}":                            "fun `pays s_2`",
		"fun String.é() {}":                              "fun String.é",
		"fun f() {\n    @[\n    Skip]\n    \"s3cret\" }": "",
	} {
		annotated := group
		if want == "" {
			annotated, want = "", "an expression"
		}
		src := imports + annotated + "    " + declaration + "\n}\n"
		found, _, err := treesitter.KotlinAnnotations("A.kt", []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		deltas := annotationDeltas("A.kt", nil, found)
		for _, a := range deltas {
			// One kind is reported once per file, so each is asked alone.
			d := Disqualifications(Change{Annotations: []AnnotationDelta{a}}, Disqualifiers{})
			if len(d) != 1 || strings.Contains(d[0].Evidence, "s3cret") {
				t.Errorf("%s: got %+v, want one with no value", declaration, d)
			}
		}
		if d := Disqualifications(Change{Annotations: deltas}, Disqualifiers{}); len(d) != 1 || d[0].Evidence != "A.kt introduces the annotation Ignore on "+want {
			t.Errorf("%s: got %+v, want it on %q", declaration, d, want)
		}
	}
}

// An annotation with no declaration of its own is on the file.
func TestTheEvidenceSaysAFileAnnotationIsOnTheFile(t *testing.T) {
	found, _, err := treesitter.KotlinAnnotations("A.kt", []byte("@file:Ignore\n\nimport org.junit.Ignore\n\nclass A\n"))
	if err != nil {
		t.Fatal(err)
	}
	d := Disqualifications(Change{Annotations: annotationDeltas("A.kt", nil, found)}, Disqualifiers{})
	if len(d) != 1 || d[0].Evidence != "A.kt introduces the annotation Ignore on the file" {
		t.Errorf("got %+v, want it on the file", d)
	}
}

// An alias in backticks can spell a mention or a link, and the evidence is
// rendered as markdown.
func TestTheEvidenceKeepsMarkdownOutOfAnAnnotationName(t *testing.T) {
	for alias, want := range map[string]string{
		"@octocat":           "(name withheld)",
		"[x](http://evil)":   "(name withheld)",
		"see [x](http://ev)": "see",
	} {
		imports := "import org.junit.Ignore as `" + alias + "`\nimport org.junit.Test as `" + alias + "2`\n"
		_, scope, err := treesitter.KotlinAnnotations("A.kt", []byte(imports))
		if err != nil {
			t.Fatal(err)
		}
		scopes := map[string]treesitter.KotlinScope{"src/test/kotlin/A.kt": scope}
		line := func(name string) []DiffLine {
			return []DiffLine{{Path: "src/test/kotlin/A.kt", Text: "@`" + name + "`"}}
		}
		// A delta carries the name as written where the file does not settle it.
		delta := func(by int, standing treesitter.KotlinStanding) Change {
			standing.Name = alias
			return Change{Annotations: []AnnotationDelta{{
				Path: "src/test/kotlin/A.kt", Delta: by,
				KotlinAnnotation: treesitter.KotlinAnnotation{Declaration: "fun f", KotlinStanding: standing},
			}}}
		}
		sure := treesitter.KotlinStanding{Test: treesitter.KotlinSureTest}
		for evidence, ch := range map[string]Change{
			"introduces the annotation " + want:               {Added: line(alias), KotlinScopes: scopes},
			"drops the annotation " + want:                    {Removed: line(alias + "2"), KotlinScopes: scopes},
			"introduces the annotation " + want + " on fun f": delta(1, treesitter.KotlinStanding{Disables: true}),
			"drops the annotation " + want + " on fun f":      delta(-1, sure),
		} {
			evidence = "src/test/kotlin/A.kt " + evidence
			d := Disqualifications(ch, Disqualifiers{})
			if len(d) != 1 || d[0].Evidence != evidence {
				t.Errorf("%q: got %+v, want %q", alias, d, evidence)
			}
		}
	}
}

// A lost test annotation is kept only by the same one in its own file, and the
// vetoes follow the order of the change's deltas, with those of two files mixed.
func TestALostAnnotationIsKeptOnlyByItsOwnFile(t *testing.T) {
	const a, b, c = "src/test/kotlin/A.kt", "src/test/kotlin/B.kt", "src/test/kotlin/C.kt"
	delta := func(p string, by int, test treesitter.KotlinTest) AnnotationDelta {
		return AnnotationDelta{Path: p, Delta: by, KotlinAnnotation: treesitter.KotlinAnnotation{
			Declaration: "fun f", KotlinStanding: treesitter.KotlinStanding{Name: "Test", Test: test},
		}}
	}
	d := Disqualifications(Change{Annotations: []AnnotationDelta{
		delta(c, -1, treesitter.KotlinSureTest),
		delta(a, -1, treesitter.KotlinSureTest),
		delta(b, 1, treesitter.KotlinSureTest),
		delta(a, 1, treesitter.KotlinNoTest),
	}}, Disqualifiers{})
	want := []Disqualification{
		{Kind: "tests removed", Path: c, Evidence: c + " drops the annotation Test on fun f"},
		{Kind: "tests removed", Path: a, Evidence: a + " changes what the annotation Test on fun f stands for"},
	}
	if !slices.Equal(d, want) {
		t.Errorf("got %+v, want %+v", d, want)
	}
}

// kotlinRepo is an empty git repository in a temporary directory, with the ways
// a test runs git in it, writes a file and commits everything.
func kotlinRepo(t *testing.T) (dir string, git func(...string) string, write func(name, src string), commit func()) {
	t.Helper()
	dir = t.TempDir()
	git = func(args ...string) string {
		t.Helper()
		r := executil.RunQuietEnv(context.Background(), dir, []string{
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		}, "git", args...)
		if !r.Ok() {
			t.Fatalf("git %v: %v: %s", args, r.Err, r.Stderr)
		}
		return strings.TrimSpace(r.Output)
	}
	write = func(name, src string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	commit = func() {
		t.Helper()
		git("add", "-A")
		git("commit", "-qm", "c")
	}
	git("init", "-q")
	return dir, git, write, commit
}

// A Kotlin file whose name git quotes is still Kotlin to every content veto,
// whether it is edited or renamed to that name.
func TestAQuotedFileNameDoesNotEscapeTheContentVetoes(t *testing.T) {
	const body = "package a\n\nimport org.junit.jupiter.api.Disabled\n\nclass T {\n    @Test\n    fun a() {\n        g()\n    }\n\n    fun b() {\n        g()\n    }\n}\n"
	dir, git, write, commit := kotlinRepo(t)
	edited, renamed := `src/test/kotlin/A"b.kt`, `src/test/kotlin/C "d.kt`

	write(edited, body)
	write("src/test/kotlin/Old.kt", body+"// old\n")
	commit()
	base := git("rev-parse", "HEAD")
	git("mv", "src/test/kotlin/Old.kt", renamed)
	changed := strings.Replace(body, "@Test", "@Disabled", 1)
	write(edited, changed)
	write(renamed, changed+"// old\n")
	commit()

	ch, err := Changes(context.Background(), dir, base)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Rename{{From: "src/test/kotlin/Old.kt", To: renamed}}; !slices.Equal(ch.Renamed, want) {
		t.Fatalf("Renamed = %+v, want %+v", ch.Renamed, want)
	}
	got := map[string]bool{}
	for _, dq := range Disqualifications(ch, Disqualifiers{}) {
		got[dq.Kind+" "+dq.Path] = true
	}
	for _, p := range []string{edited, renamed} {
		for _, kind := range []string{"test disabled", "tests removed"} {
			if !got[kind+" "+p] {
				t.Errorf("no %q veto for %s, got %v", kind, p, got)
			}
		}
	}
}

// A name holding a byte that is not UTF-8, inside the quotes git puts around it,
// is read back byte for byte, so its lines are matched and its evidence names it.
func TestAFileNameThatIsNotUTF8DoesNotEscapeTheContentVetoes(t *testing.T) {
	const p = "src/test/kotlin/A\"\xff.kt"
	dir, git, write, commit := kotlinRepo(t)
	if err := os.MkdirAll(filepath.Join(dir, "src/test/kotlin"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, p), []byte("class T\n"), 0o600); err != nil {
		t.Skipf("the filesystem refuses a name that is not UTF-8: %v", err)
	}
	commit()
	base := git("rev-parse", "HEAD")
	write(p, "class T\n// nolint\n")
	commit()

	ch, err := Changes(context.Background(), dir, base)
	if err != nil {
		t.Fatal(err)
	}
	if want := []DiffLine{{Path: p, Text: "// nolint"}}; !slices.Equal(ch.Added, want) {
		t.Errorf("Added = %q, want %q", ch.Added, want)
	}
}

// Rewriting a line that carries a test annotation refers, an edit to the body
// written on that line included.
func TestEditingTheBodyOfAOneLineKotlinTestIsReferred(t *testing.T) {
	const p = "src/test/kotlin/A.kt"
	body := func(n string) string {
		return "import org.junit.jupiter.api.Test\n\nclass T {\n    @Test fun pays() = check(" + n + ")\n}\n"
	}
	dir, git, write, commit := kotlinRepo(t)
	write(p, body("1"))
	commit()
	base := git("rev-parse", "HEAD")
	write(p, body("2"))
	commit()

	ch, err := Changes(context.Background(), dir, base)
	if err != nil {
		t.Fatal(err)
	}
	got := Disqualifications(ch, Disqualifiers{})
	if len(got) != 1 || got[0].Kind != "tests removed" || got[0].Path != p {
		t.Errorf("disqualifications = %q, want one tests removed for %s", got, p)
	}
}

// Path is matched as a path; Evidence is shown to a reader.
func TestAFileNameDrawsNoLineOfItsOwnInEvidence(t *testing.T) {
	name := "a\n✓ referral_test.go"
	got := Disqualifications(Change{Deleted: []string{name}}, Disqualifiers{})
	if len(got) != 1 || got[0].Path != name || strings.Contains(got[0].Evidence, "\n") {
		t.Errorf("disqualifications = %q, want the raw path and evidence with no line break", got)
	}
}

func TestAGradleBuildOrWrapperChangeDisqualifiesAtAnyDepth(t *testing.T) {
	for _, p := range []string{
		"build.gradle", "app/build.gradle.kts", "settings.gradle.kts",
		"gradle.properties", "a/b/gradle.properties",
		"buildSrc/src/main/kotlin/Deps.kt", "a/buildSrc/notes.txt",
		"gradle/wrapper/gradle-wrapper.jar", "a/gradle/wrapper/gradle-wrapper.properties",
		"gradlew", "a/gradlew.bat",
		"build-logic/convention/src/main/kotlin/TestPlugin.kt", "a/build-logic/notes.txt",
		"gradle/verification-metadata.xml", "a/gradle/verification-metadata.xml",
		"gradle/libs.versions.toml", "a/gradle/tools.versions.toml",
		"gradle/gradle-daemon-jvm.properties", "a/gradle/gradle-daemon-jvm.properties",
		"local.properties", "a/local.properties",
		"gradle/verification-keyring.keys", "a/gradle/verification-keyring.keys",
		"gradle/verification-keyring.gpg", "a/gradle/verification-keyring.gpg",
	} {
		d := Disqualifications(Change{Paths: []string{p}}, Disqualifiers{})
		if len(d) != 1 || d[0].Kind != "gradle build edited" || d[0].Path != p {
			t.Errorf("%s: got %+v, want one gradle build veto", p, d)
		}
	}
	for _, p := range []string{"docs/versions.toml", "docs/buildSrc.md", "mygradle/wrapper/x", "src/gradle.kt",
		"my-build-logic/src/Plugin.kt", "docs/verification-metadata.xml", "docs/verification-keyring.keys"} {
		if d := Disqualifications(Change{Paths: []string{p}}, Disqualifiers{}); len(d) != 0 {
			t.Errorf("%s tripped %+v", p, d)
		}
	}
}
