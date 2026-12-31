package treesitter

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lydite/lydite/internal/fixture"
	"lydite/lydite/internal/runner"
)

// declared enumerates one file of a materialised probe tree. The path handed
// to the enumerator is relative to the probe's own root, because that is what
// the test-code conventions read.
func declared(t *testing.T, lang runner.Lang, tree, rel string) []DeclaredTest {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(tree, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	tests, err := DeclaredTests(lang, rel, src)
	if err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	return tests
}

func assertDeclared(t *testing.T, rel string, got, want []DeclaredTest) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d test(s), want %d: %+v", rel, len(got), len(want), got)
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("%s: test %d is %+v, want %+v", rel, i, got[i], w)
		}
	}
}

// The names cargo-nextest reports for this probe, cross-checked against
// internal/junit/testdata/nextest-suite.xml: a unit test is qualified by every
// module it is written in, `#[cfg(test)] mod tests` included, and an
// integration test by the modules inside its own file alone.
func TestTheNextestProbeDeclaresTheNamesNextestReports(t *testing.T) {
	tree := fixture.Tree(t, filepath.Join("..", "flaky", "testdata", "nextestprobe"))
	assertDeclared(t, "src/lib.rs", declared(t, runner.Rust, tree, "src/lib.rs"), []DeclaredTest{
		{Name: "tests::doubles", Line: 10},
		{Name: "tests::nested::doubles_deeper", Line: 18},
	})
	assertDeclared(t, "tests/a.rs", declared(t, runner.Rust, tree, "tests/a.rs"), []DeclaredTest{
		{Name: "shared_name", Line: 2},
		{Name: "inner::only_in_a", Line: 8},
	})
	assertDeclared(t, "tests/b.rs", declared(t, runner.Rust, tree, "tests/b.rs"), []DeclaredTest{
		{Name: "shared_name", Line: 2},
	})
}

// `#[test] #[ignore] fn` leaves `#[ignore]` as the function's immediate
// preceding sibling, so a check of that one sibling alone reads a test as no
// test. The whole run of attributes above the function is read.
//
// It is enumerated whether or not it runs: an ignored test is declared, and
// what became of it is the report's answer rather than the parser's.
func TestATestBehindASecondAttributeIsStillDeclared(t *testing.T) {
	tree := fixture.Tree(t, filepath.Join("..", "flaky", "testdata", "nextestprobe"))
	assertDeclared(t, "tests/c.rs", declared(t, runner.Rust, tree, "tests/c.rs"), []DeclaredTest{
		{Name: "async_cases::awaits_and_agrees", Line: 3},
		{Name: "ignored_by_attribute", Line: 10},
	})
}

// An attribute macro lydite does not recognise names the tests it generates
// itself, so a function carrying one inside test code is declared with its
// name unreadable rather than assumed inert. A function with no attribute at
// all is a helper no runner names, and an attribute on shipped code says
// nothing about tests. A recognised attribute carrying its own arguments —
// `#[tokio::test(flavor = "multi_thread")]` — is still recognised: the
// arguments configure the runtime, not which attribute it is.
func TestAnUnrecognisedRustAttributeIsDeclaredUnreadable(t *testing.T) {
	tree := fixture.Tree(t, filepath.Join("testdata", "attributeprobe"))
	assertDeclared(t, "src/lib.rs", declared(t, runner.Rust, tree, "src/lib.rs"), []DeclaredTest{
		{Name: "tests::doubles", Line: 12},
		{Line: 18, Unreadable: true},
		{Name: "tests::doubles_on_multi_thread", Line: 23},
	})
}

// The titles vitest reports for this probe, cross-checked against
// internal/junit/testdata/vitest-probe-suite.xml: every enclosing describe's
// title joined to the test's own with " > ", and a title containing regex
// metacharacters read as the text it is.
func TestTheVitestProbeDeclaresTheTitlesVitestReports(t *testing.T) {
	tree := fixture.Tree(t, filepath.Join("..", "flaky", "testdata", "vitestprobe"))
	assertDeclared(t, "src/one.test.ts", declared(t, runner.TypeScript, tree, "src/one.test.ts"), []DeclaredTest{
		{Name: "outer > inner > holds a title two describes deep", Line: 5},
		{Name: "outer > holds a title one describe deep", Line: 10},
		{Name: "shared title", Line: 15},
		{Name: "matches ^a (b) [c] + d$", Line: 19},
		{Line: 24, Unreadable: true},
		{Line: 28, Unreadable: true},
	})
	assertDeclared(t, "src/two.test.ts", declared(t, runner.TypeScript, tree, "src/two.test.ts"), []DeclaredTest{
		{Name: "shared title", Line: 3},
	})
}

// A template literal and a `test.each` row are named only once the file has
// run. Each is declared at its line with no name, never skipped and never
// guessed at: a guess gives the rerun a filter matching nothing, and a skip
// gives a green row for a test nothing looked at.
func TestATitleOnlyARunCanProduceIsDeclaredUnreadable(t *testing.T) {
	tree := fixture.Tree(t, filepath.Join("..", "flaky", "testdata", "vitestprobe"))
	for _, test := range declared(t, runner.TypeScript, tree, "src/one.test.ts") {
		if (test.Line == 24 || test.Line == 28) && (!test.Unreadable || test.Name != "") {
			t.Errorf("line %d declared %+v, want a test with no readable name", test.Line, test)
		}
	}
}

// `.skip` and `.only` select how a test runs without changing what it is
// called, however many of them are stacked; `.each` expands its title per
// row, and takes the tests written inside it with it — whether it is reached
// directly or through another modifier first. Any other modifier that returns
// a function before the title, such as `.skipIf(cond)`, is recognised as one
// by its shape and not by its name, and loses its title the same way `.each`
// does.
//
// A call this table does not recognise is not a test itself, but the walk
// still descends into it: a test declared inside a plain wrapper function is
// found exactly as one declared inside a describe is. A test nested inside
// another test's own callback is found the same way — an unusual shape, but
// the walk does not stop descending just because it is already inside one
// call it recognised. An empty title is a title: the shortest string literal
// there is, and still readable.
func TestATypeScriptModifierKeepsTheTitleAndEachLosesIt(t *testing.T) {
	tree := fixture.Tree(t, filepath.Join("testdata", "attributeprobe"))
	rel := "src/modifiers.test.ts"
	assertDeclared(t, rel, declared(t, runner.TypeScript, tree, rel), []DeclaredTest{
		{Name: "selected > is named the same as an unskipped one", Line: 4},
		{Line: 10, Unreadable: true},
		{Line: 15, Unreadable: true},
		{Name: "two stacked modifiers still name it", Line: 19},
		{Line: 23, Unreadable: true},
		{Line: 27, Unreadable: true},
		{Name: "nested inside a call this table does not recognise", Line: 32},
		{Name: "outer test", Line: 37},
		{Name: "nested inside another test's callback", Line: 38},
		{Name: "", Line: 43},
	})
}

// A file the grammar could not read is an error and never an empty answer: a
// parse failure is not a file declaring no tests, and a gate reading it as one
// goes green on the change that broke the parser.
func TestAFileTheGrammarCannotReadIsAnError(t *testing.T) {
	for _, c := range []struct {
		lang runner.Lang
		rel  string
		src  string
	}{
		{runner.Rust, "tests/broken.rs", "#[test]\nfn unbalanced( {\n"},
		{runner.TypeScript, "src/broken.test.ts", "it(\"unbalanced\", () => {\n"},
	} {
		got, err := DeclaredTests(c.lang, c.rel, []byte(c.src))
		var unparsed ErrUnparsed
		if !errors.As(err, &unparsed) {
			t.Errorf("%s: %d test(s) and error %v, want ErrUnparsed", c.rel, len(got), err)
		}
	}
}

// A language lydite holds no tree-sitter tables for is named rather than
// reported as a file declaring nothing.
func TestDeclaredTestsRefusesALanguageWithNoGrammar(t *testing.T) {
	_, err := DeclaredTests(runner.Go, "pkg/thing_test.go", []byte("package pkg\n"))
	var noGrammar ErrNoGrammar
	if !errors.As(err, &noGrammar) {
		t.Fatalf("Go came back with %v, want ErrNoGrammar", err)
	}
}

// So is a language lydite parses and enumerates no tests for. The tables alone
// are not the enumeration, and a file answered with an empty slice is a file
// declaring no test — which makes every test in it new at neither revision and
// the gate over it green without having looked.
func TestDeclaredTestsRefusesAParsedLanguageItCannotEnumerate(t *testing.T) {
	src := "def test_it_ships():\n    assert ships() == 1\n"
	got, err := DeclaredTests(runner.Python, "tests/test_ships.py", []byte(src))
	var noGrammar ErrNoGrammar
	if !errors.As(err, &noGrammar) {
		t.Fatalf("Python came back with %d test(s) and error %v, want ErrNoGrammar", len(got), err)
	}
}

// pytest collects a file by a `test_` prefix, a `_test` suffix or a `tests`
// directory, and lydite scores none of what it collects. A file matching none
// of them is code under test, `conftest.py` included: it holds fixtures rather
// than tests, and an unrecognised form is scored — and so visible — rather
// than silently left out.
func TestThePythonTestConventionsCoverWhatPytestCollects(t *testing.T) {
	for _, c := range []struct {
		path string
		want bool
	}{
		{"src/test_probe.py", true},
		{"src/gate_test.py", true},
		{"tests/helpers.py", true},
		{"src/tests/helpers.py", true},
		{"src/probe.py", false},
		{"src/conftest.py", false},
		{"src/contest_helpers.py", false},
		{"src/latest.py", false},
	} {
		if got := Python.TestFile(c.path); got != c.want {
			t.Errorf("TestFile(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}

// A Kotlin test is a function carrying a test annotation, however the
// annotation is written, qualified by every named class and object around it. A
// `fun` inside another is no test, and an annotation whose runs are named from
// arguments declares a test with no readable name.
func TestKotlinTestsAreDeclared(t *testing.T) {
	src := `class ShipsTest {
    @Test
    fun ships() {
        @Test
        fun local() {
        }
    }

    @org.junit.jupiter.api.Test
    fun ` + "`ships twice`" + `() {
    }

    @Test(timeout = 1)
    private suspend fun timed() {
    }

    @[Ignore Test]
    fun grouped() {
    }

    @ParameterizedTest
    @ValueSource(ints = [1])
    fun each(i: Int) {
    }

    @BeforeEach
    fun setUp() {
    }

    fun helper() {
    }

    class Inner {
        @Test
        fun nested() {
        }
    }

    companion object {
        @Test
        fun shared() {
        }
    }
}

@Test
fun topLevel() {
}
`
	rel := "src/test/kotlin/ShipsTest.kt"
	got, err := DeclaredTests(runner.Kotlin, rel, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	assertDeclared(t, rel, got, []DeclaredTest{
		{Name: "ShipsTest.ships", Line: 2},
		{Name: "ShipsTest.ships twice", Line: 9},
		{Name: "ShipsTest.timed", Line: 13},
		{Name: "ShipsTest.grouped", Line: 17},
		{Line: 21, Unreadable: true},
		{Name: "ShipsTest.Inner.nested", Line: 34},
		{Name: "ShipsTest.shared", Line: 40},
		{Name: "topLevel", Line: 46},
	})
}

// Every annotation is counted on the declaration carrying it as written, under
// the name it stands for, however it is spelled.
func TestKotlinAnnotationsAreCountedPerDeclaration(t *testing.T) {
	src := `@file:Slow

package a

import org.junit.jupiter.api.Disabled as Slow
import org.junit.` + "`Ignore` as `not now`" + `
import org.junit.Test

@Slow
class A {
    @[
        Test
        ` + "`not now`" + `("x")
    ]
    fun f() {
    }

    @org . junit . Test
    @org.Slow
    fun ` + "`g h`" + `() {
    }

    @get:Slow
    val x = 1

    @get:Slow
    val y = 1

    object B {
        @` + "`Test`" + `
        fun f() {
        }
    }
}
`
	got, _, err := KotlinAnnotations("src/test/kotlin/A.kt", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	const inA = "source_file > class_declaration A > class_body"
	disabled := KotlinStanding{Name: "Disabled", Disables: true}
	test := KotlinStanding{Name: "Test", Test: KotlinSureTest}
	on := func(scope, declaration string, standing KotlinStanding) KotlinAnnotation {
		return KotlinAnnotation{Scope: scope, Declaration: declaration, KotlinStanding: standing}
	}
	want := map[KotlinAnnotation]int{
		on("", "", disabled):                   1,
		on("source_file", "class A", disabled): 1,
		on(inA, "fun f()", test):               1,
		on(inA, "fun f()", KotlinStanding{Name: "Ignore", Disables: true}): 1,
		on(inA, "fun `g h`()", test):                                       1,
		on(inA, "fun `g h`()", KotlinStanding{Name: "Slow"}):               1,
		on(inA, "val x = 1", disabled):                                     1,
		on(inA, "val y = 1", disabled):                                     1,
		on(inA+" > object_declaration B > class_body", "fun f()", test):    1,
	}
	if !maps.Equal(got, want) {
		t.Errorf("KotlinAnnotations = %v, want %v", got, want)
	}

	var unparsed ErrUnparsed
	if _, _, err := KotlinAnnotations("A.kt", []byte("fun f( {\n")); !errors.As(err, &unparsed) {
		t.Errorf("error %v, want ErrUnparsed", err)
	}
}

// Only an annotation class can take a test annotation's name from it. A class with
// any other modifier annotates nothing.
func TestOnlyAKotlinAnnotationClassHidesATestAnnotation(t *testing.T) {
	for declaration, want := range map[string]bool{
		"annotation class Test":         true,
		"private annotation class Test": true,
		"private class Test":            false,
		"data class Test(val x: Int)":   false,
		"class Test":                    false,
	} {
		got, _, err := KotlinAnnotations("A.kt", []byte(declaration+"\n"))
		if err != nil {
			t.Fatal(err)
		}
		hides := false
		for a := range got {
			hides = hides || a.Hides
		}
		if hides != want {
			t.Errorf("%q hides = %v, want %v", declaration, hides, want)
		}
	}
}

// What an annotation is on starts right after it, with or without a space.
func TestAKotlinAnnotationTouchingWhatItIsOnKeepsIt(t *testing.T) {
	src := "import org.junit.Ignore\n\nfun f() {\n    @[Ignore]g()\n}\n"
	got, _, err := KotlinAnnotations("A.kt", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for a := range got {
		if a.Declaration != "g()" {
			t.Errorf("Declaration = %q, want %q", a.Declaration, "g()")
		}
	}
	if len(got) != 1 {
		t.Errorf("KotlinAnnotations = %v, want one", got)
	}
}

// A test annotation whose `enabled` argument is not a literal `true` disables its
// test and declares none. The argument means nothing to any other annotation.
func TestAKotlinTestSwitchedOffByItsArgumentIsDisabled(t *testing.T) {
	sure := KotlinStanding{Name: "Test", Test: KotlinSureTest}
	off := KotlinStanding{Name: "Test", Disables: true}
	for annotation, want := range map[string]KotlinStanding{
		"@Test":                                  sure,
		"@Test()":                                sure,
		"@Test(enabled = true)":                  sure,
		"@Test(groups = [\"enabled\"])":          sure,
		"@Test(priority = 1, enabled = false)":   off,
		"@Test(\n    `enabled` = false,\n)":      off,
		"@Test(enabled = ON)":                    off,
		"@Test(enabled = !true)":                 off,
		"@Tag(enabled = false)":                  {Name: "Tag"},
		"@Test(enabled)":                         sure,
		"@Test(enabled = true, enabled = false)": off,
	} {
		src := "import org.testng.annotations.Test\n\n" + annotation + "\nfun f() {\n}\n"
		got, _, err := KotlinAnnotations("A.kt", []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if on := (KotlinAnnotation{Scope: "source_file", Declaration: "fun f()", KotlinStanding: want}); len(got) != 1 || got[on] != 1 {
			t.Errorf("%s: got %+v, want %+v", annotation, got, on)
		}
	}
}

// An annotation stops a test when the file's package, imports and aliases can
// make its name a test framework's. Only an import of a known class hides a
// package's name, since any other can be a function's. An error in a declaration
// leaves the imports readable.
func TestAKotlinNameDisablesATestByWhatItResolvesTo(t *testing.T) {
	for _, c := range []struct {
		header, name string
		want         bool
	}{
		{"import org.junit.Ignore", "Ignore", true},
		{"import kotlin.test.Ignore", "Ignore", true},
		{"import org.testng.annotations.Ignore", "Ignore", true},
		{"import org.junit.jupiter.api.Disabled", "Disabled", true},
		{"import kotlin.test.*", "Ignore", true},
		{"package org.junit", "Ignore", true},
		{"import org.junit.Ignore as Skip", "Skip", true},
		{"import org.junit.Ignore as Skip", "Ignore", false},
		{"import org . `junit` . Ignore", "Ignore", true},
		{"import org.junit.Ignore\nimport a.Ignore", "Ignore", true},
		{"import androidx.room.*\nimport org.junit.*", "Ignore", true},
		{"import androidx.room.Ignore\nimport org.junit.*", "Ignore", false},
		{"import androidx.room.Ignore", "org.junit.Ignore", true},
		{"import org.junit.Ignore", "androidx.room.Ignore", false},
		{"import androidx.room.*", "Ignore", false},
		{"import io.realm.annotations.Ignore", "Ignore", false},
		{"import a.Disabled", "Disabled", false},
		{"import a.Ignore\nimport org.junit.*", "Ignore", true},
		{"import androidx.room.Ignore\nimport a.Ignore\nimport org.junit.*", "Ignore", false},
		{"import io.realm.annotations.Ignore\nimport org.junit.*", "Ignore", false},
		{"typealias Slow = org.junit.jupiter.api.Disabled", "Slow", true},
		{"import org.junit.*\ntypealias Slow = Ignore\ntypealias Slower = Slow", "Slower", true},
		{"import androidx.room.*\nimport org.junit.*\ntypealias Slow = Ignore", "Slow", true},
		{"import org.junit.*\ntypealias Slower = Slow\ntypealias Slow = Ignore", "Slower", true},
		{"typealias Slowest = Slower\ntypealias Slower = Slow\ntypealias Slow = org.junit.Ignore", "Slowest", true},
		{"package a\ntypealias A = B\ntypealias B = A\ntypealias B = org.junit.Ignore", "A", true},
		{"package a\ntypealias A = B\ntypealias B = A", "A", false},
		{"import org.junit.*\ntypealias Slow = Test\ntypealias Test = org.junit.Ignore", "Slow", true},
		{"typealias Slow = a.Tag", "Slow", false},
		{"// import org.junit.Ignore", "Ignore", false},
		{"", "Ignore", false},
	} {
		for _, body := range []string{"class A\n", "class A { val x = 1 }\nfun f( {\n"} {
			src := []byte(c.header + "\n\n" + body)
			_, scope, _ := KotlinAnnotations("A.kt", src)
			if got := scope.Standing(c.name).Disables; got != c.want {
				t.Errorf("%q: %q disables = %v, want %v", src, c.name, got, c.want)
			}
		}
	}
}

// A JUnit condition can stop its test on every run, however the file names it.
func TestAKotlinTestUnderAJUnitConditionIsDisabled(t *testing.T) {
	const pkg = "org.junit.jupiter.api.condition."
	for _, on := range []string{
		"ForJreRange", "If", "IfEnvironmentVariable", "IfEnvironmentVariables", "IfSystemProperties", "IfSystemProperty",
		"InNativeImage", "OnJre", "OnOs",
	} {
		for _, name := range []string{"Disabled" + on, "Enabled" + on} {
			for _, c := range []struct {
				header, written string
				want            bool
			}{
				{"import " + pkg + name, name, true},
				{"import " + pkg + "*", name, true},
				{"", pkg + name, true},
				{"import a." + name, name, false},
			} {
				_, scope, err := KotlinAnnotations("A.kt", []byte(c.header+"\n\nclass A\n"))
				if err != nil {
					t.Fatal(err)
				}
				if got := scope.Standing(c.written).Disables; got != c.want {
					t.Errorf("%q: %q disables = %v, want %v", c.header, c.written, got, c.want)
				}
			}
		}
	}
}

// Resolving a name costs no more for an alias declared again and again. Following
// one through every declaration doubles the work at each, and never finishes here.
func TestAKotlinAliasDeclaredManyTimesResolvesOnce(t *testing.T) {
	var chain strings.Builder
	for i := range 40 {
		fmt.Fprintf(&chain, "typealias A%d = A%d\ntypealias A%d = A%d\n", i, i+1, i, i+1)
	}
	for _, c := range []struct{ src, name string }{
		{"package a\ntypealias A = org.junit.Ignore\n" + strings.Repeat("typealias A = A\n", 40), "A"},
		{"package a\n" + chain.String() + "typealias A40 = org.junit.Ignore\n", "A0"},
	} {
		for _, body := range []string{"class A\n", "class A { val x = 1 }\nfun f( {\n"} {
			_, scope, _ := KotlinAnnotations("A.kt", []byte(c.src+"\n"+body))
			if got := scope.Standing(c.name); !got.Disables || got.Name != "Ignore" {
				t.Errorf("%q in %q = %+v, want Ignore, which disables", c.name, c.src, got)
			}
		}
	}
}

// A file whose header the parser lost does not read as one with no imports: a
// name that can be a lost import's disables, unless a known class settles it.
func TestAKotlinImportTheParserLostIsNotAnAbsentOne(t *testing.T) {
	for _, c := range []struct {
		header, name string
		want         bool
	}{
		{"@file:Foo(\nimport org.junit.Ignore", "Ignore", true},
		{"@@file\npackage a\nimport org.junit.Ignore", "Ignore", true},
		{"package a.\nimport org.junit.Ignore as\nimport org.junit.Test", "Ignore", true},
		{"@file:Foo(\nimport org.junit.Ignore as Skip", "Skip", true},
		{"@file:Foo(\nimport org.junit.Ignore as `Skip`", "Skip", true},
		{"@file:Foo(\nimport org.junit.Ignore as Übé", "Übé", true},
		{"@file:Foo(\nimport org.junit.Ignore as`not now`", "not now", true},
		{"@file:Foo(\nimport org.junit.Ignore as Übéx", "Übé", false},
		{"@file:Foo(\nimport org.junit.Ignore as `a\xff\xfeb`", "a\xff\xfeb", true},
		{"import org.junit.1x\nimport a.B", "Disabled", true},
		{"@file:Foo(\nimport org.junit.Ignore as Skip", "BeforeEach", false},
		{"import org.junit.1x\nimport androidx.room.Ignore", "Ignore", false},
		{"@@file\n/* c */import org.junit.Ignore", "Ignore", true},
		{"@@file\n// import org.junit.Ignore\n/* import org.junit.Ignore */", "Ignore", false},
	} {
		src := []byte(c.header + "\n\nclass A\n")
		_, scope, err := KotlinAnnotations("A.kt", src)
		if err == nil {
			t.Fatalf("%q was read, want a file the parser refuses", src)
		}
		if got := scope.Standing(c.name).Disables; got != c.want {
			t.Errorf("%q: %q disables = %v, want %v", src, c.name, got, c.want)
		}
	}
}

// How surely a name declares a test falls as the file ties it less to a known
// framework, and a name nothing ties to one is still named like a test.
func TestAKotlinNameDeclaresATestAsSurelyAsItsImportsSay(t *testing.T) {
	for _, c := range []struct {
		header, name string
		want         KotlinTest
	}{
		{"import org.junit.Test", "Test", KotlinSureTest},
		{"import org.junit.jupiter.api.Test", "Test", KotlinSureTest},
		{"import org.junit.jupiter.params.ParameterizedTest", "ParameterizedTest", KotlinSureTest},
		{"import a.Case\nimport org.junit.Test as Case", "Case", KotlinSureTest},
		{"", "org.testng.annotations.Test", KotlinSureTest},
		{"typealias Case = kotlin.test.Test", "Case", KotlinSureTest},
		{"typealias Case = Check\ntypealias Check = kotlin.test.Test", "Case", KotlinSureTest},
		{"import org.junit.*\ntypealias Case = Check\ntypealias Check = Test", "Case", KotlinSureTest},
		{"typealias Case = Check\ntypealias Check = a.Test", "Case", KotlinNamedLikeTest},
		{"package a\nimport org.junit.jupiter.api.*", "TestFactory", KotlinPackageTest},
		{"import a.Test\nimport org.junit.*", "Test", KotlinNamedLikeTest},
		{"import a.Test", "Test", KotlinNamedLikeTest},
		{"", "Test", KotlinNamedLikeTest},
		{"@file:Foo(\nimport org.junit.Test as Case", "Case", KotlinNamedLikeTest},
		{"import org.junit.Test as Case\nimport a.Tag as Test", "Test", KotlinNoTest},
		{"import org.junit.*", "BeforeEach", KotlinNoTest},
	} {
		_, scope, _ := KotlinAnnotations("A.kt", []byte(c.header+"\n\nclass A\n"))
		got := scope.Standing(c.name)
		if got.Test != c.want || got.Disables && c.name != "Case" {
			t.Errorf("%q: %q = %+v, want test %v", c.header, c.name, got, c.want)
		}
	}
}

// What an unsure answer hangs on names the bare type an alias ends at when the
// file neither imports nor aliases it, so aliasing to another one changes it.
func TestAnUnsureKotlinAnswerNamesTheBareTypeItsAliasEndsAt(t *testing.T) {
	_, scope, _ := KotlinAnnotations("A.kt", []byte("typealias Case = Test\n\nclass A\n"))
	if got := scope.Standing("Case"); got.Unsure != "Test *" {
		t.Errorf("Case = %+v, want it to hang on Test", got)
	}
}

func TestAnUnreadableKotlinFileIsAnError(t *testing.T) {
	src := "class ShipsTest {\n    @Test\n    fun ships( {\n}\n"
	got, err := DeclaredTests(runner.Kotlin, "src/test/kotlin/ShipsTest.kt", []byte(src))
	var unparsed ErrUnparsed
	if !errors.As(err, &unparsed) {
		t.Fatalf("%d test(s) and error %v, want ErrUnparsed", len(got), err)
	}
}

func TestKotlinTestCodeIsAGradleTestSourceSet(t *testing.T) {
	for p, want := range map[string]bool{
		"src/test/kotlin/A.kt":             true,
		"app/src/androidTest/kotlin/A.kt":  true,
		"src/jvmTest/kotlin/A.kt":          true,
		"src/commonTest/kotlin/A.kt":       true,
		"src/testDebug/kotlin/A.kt":        true,
		"src/testRelease/kotlin/A.kt":      true,
		"src/androidTestDebug/A.kt":        true,
		"src/androidUnitTestDebug/A.kt":    true,
		"src/integrationTests/A.kt":        true,
		"src/unitTests/A.kt":               true,
		"src/integration-test/A.kt":        true,
		"src/test-fixtures/A.kt":           false,
		"src/main/kotlin/A.kt":             false,
		"src/latestDebug/kotlin/A.kt":      false,
		"src/testFixtures/kotlin/A.kt":     false,
		"src/testFixturesDebug/A.kt":       false,
		"src/testFixturesFreeRelease/A.kt": false,
		"src/main/kotlin/test/A.kt":        false,
		"jvmTest/A.kt":                     false,
		"src/SmokeTest.kt":                 false,
		"src/test":                         false,
	} {
		if got := Kotlin.TestFile(p); got != want {
			t.Errorf("TestFile(%q) = %v, want %v", p, got, want)
		}
	}
}
