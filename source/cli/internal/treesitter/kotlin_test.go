package treesitter

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/annotation"
	"lydite/lydite/internal/runner"
)

const kotlin = runner.Kotlin

// A .kts file is a script, not Kotlin source, so no tables read it.
func TestOnlyDotKtIsKotlin(t *testing.T) {
	for file, want := range map[string]bool{
		"src/A.kt": true, "src/A.KT": true,
		"build.gradle.kts": false, "src/A.java": false,
	} {
		g, ok := GrammarFor(kotlin, file)
		if ok != want || (ok && g != Kotlin) || (!ok && g != 0) {
			t.Errorf("GrammarFor(%q) = %v, %v", file, g, ok)
		}
	}
}

// A function is a unit with its annotations inside its span, qualified by the
// class or object declaring it and by the type it extends. A declaration with
// no body is no unit, and lambdas and anonymous functions fold.
func TestKotlinFunctionsAreEnumerated(t *testing.T) {
	src := `class Gate<T> {
    @Deprecated("old")
    @JvmStatic fun allow() {
        val f = { x: Int -> x }
        val g = fun(y: Int): Int { return y }
        fun inner() = 1
    }

    companion object {
        fun make() = 1
    }
}

object Registry {
    fun find() = 1
}

interface Port {
    fun open()
}

fun String?.orBlank(): String = ""

fun <T> List<T>.second(): T = this[1]
`
	funcs, _, err := ScoredFunctions(kotlin, "src/Gate.kt", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	assertUnits(t, "src/Gate.kt", funcs, []unit{
		{name: "Gate.allow", span: Span{First: 2, Last: 7}, nested: 1},
		{name: "inner", span: Span{First: 6, Last: 6}},
		{name: "Gate.make", span: Span{First: 10, Last: 10}},
		{name: "Registry.find", span: Span{First: 15, Last: 15}},
		{name: "String?.orBlank", span: Span{First: 22, Last: 22}},
		{name: "List<T>.second", span: Span{First: 24, Last: 24}},
	})
}

// A declaration covers the one function below it, its annotations included,
// whether the comment is first in a body or sits between two declarations.
func TestAKotlinDeclarationCoversTheFunctionBelowIt(t *testing.T) {
	for _, c := range []struct {
		name, src string
		want      Span
	}{
		{"annotated", declare + "\n@Test\n@JvmStatic\nfun f() {\n}\n", Span{First: 2, Last: 5}},
		{"first in a class", "class C {\n    " + declare + "\n    fun a() {\n    }\n    fun b() {\n    }\n}\n", Span{First: 3, Last: 4}},
		{"first in a function", "fun o() {\n    " + declare + "\n    fun a() {\n    }\n    fun b() {\n    }\n}\n", Span{First: 3, Last: 4}},
		{"first in a lambda", "fun o() {\n    run {\n        " + declare + "\n        fun a() {\n        }\n        fun b() {\n        }\n    }\n}\n", Span{First: 4, Last: 5}},
		{"annotated local", "fun o() {\n    val x = 1\n    " + declare + "\n    @Suppress(\"unused\")\n    fun a() {\n    }\n}\n", Span{First: 4, Last: 6}},
	} {
		if got := only(t, spans(t, kotlin, "A.kt", c.src)); got != c.want {
			t.Errorf("%s: span %+v, want %+v", c.name, got, c.want)
		}
	}
}

// A declaration above a class, or above a function with no body, names no
// function and is reported.
func TestAKotlinDeclarationAboveNoFunctionIsUnused(t *testing.T) {
	for _, src := range []string{
		declare + "\nclass C {\n    fun a() {\n    }\n}\n",
		"interface I {\n    " + declare + "\n    fun a()\n}\n",
	} {
		got, err := DeclaredExclusions(kotlin, "A.kt", []byte(src), annotation.Coverage)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Funcs) != 0 || len(got.Unused) != 1 {
			t.Errorf("%s: covered %v, unused %v, want one unused", strings.TrimSpace(src), got.Funcs, got.Unused)
		}
	}
}

// Every Kotlin reader refuses a file it could not read, naming it, whether the
// tree carries an error, holds an expression or a statement at its top level, or
// delegates a class to an infix call named by the `fun` of the next function.
func TestAKotlinFileThatCouldNotBeReadIsRefusedByEveryReader(t *testing.T) {
	for name, src := range map[string]string{
		"syntax error":     "fun f() {\n",
		"one-line body":    "class A { val x = 1 }\n",
		"infix expression": "@A\nprivate fun String.f() {\n    g()\n}\n\nfun g() = 1\n",
		"call expression":  "public actual abstract class C<T> {\n    fun f() {\n    }\n}\n\nfun g() = 1\n",
		"assignment":       "var hits = 0\n    private set\n\nprivate fun List<Int>.total() = 1\n",
		"loop statement":   "while (true) {\n    g()\n}\n",

		"delegation with a body":           "class C : I by x {\n    fun a() {}\n}\n\nfun after() {\n}\n",
		"delegation to a call, no body":    "class C : I by create()\n\nfun after() {\n}\n",
		"delegation to a call with a body": "class C(a: A) : J(), I<A> by Impl(a) {\n    fun a() {}\n}\n\nfun after() {\n}\n",
		"delegation of an object":          "object O : I by x {\n    fun a() {}\n}\n\n/** d */\nfun String.after() {\n}\n",
		"delegation of a local class":      "fun o() {\n    class C : I by x {\n        fun a() {}\n    }\n\n    fun after() {\n    }\n}\n",
	} {
		_, _, scored := ScoredFunctions(kotlin, "src/A.kt", []byte(src))
		_, excluded := DeclaredExclusions(kotlin, "src/A.kt", []byte(src), annotation.Coverage)
		_, tests := DeclaredTests(kotlin, "src/A.kt", []byte(src))
		for reader, err := range map[string]error{
			"ScoredFunctions": scored, "DeclaredExclusions": excluded, "DeclaredTests": tests,
		} {
			var unparsed ErrUnparsed
			if !errors.As(err, &unparsed) || unparsed.Path != "src/A.kt" {
				t.Errorf("%s: %s: err = %v, want ErrUnparsed naming the file", name, reader, err)
			}
		}
	}
}

// A delegation the tables read whole keeps every function, the one after the
// class included, even where the class body is read as a lambda of the delegate.
func TestAKotlinDelegationReadWholeIsNotRefused(t *testing.T) {
	const body = " {\n    fun a() {}\n}\n"
	for src, want := range map[string][]string{
		"class C : I by x" + body:                                                    {"C.a"},
		"class C : I by x\n\nfun after() {\n}\n":                                     {"after"},
		"class C : I by create()" + body + "\nfun after() = 1\n":                     {"C.a", "after"},
		"class C : I by x" + body + "\nprivate fun after() {\n}\n":                   {"C.a", "after"},
		"class C : I by x, J" + body + "\nfun after() {\n}\n":                        {"C.a", "after"},
		"class C : I by a + b" + body + "\nfun after() {\n}\n":                       {"C.a", "after"},
		"class C : I by a or b" + body + "\nfun after() {\n}\n":                      {"C.a", "after"},
		"class C : I by a `fun` b\n\nfun after() {\n}\n":                             {"after"},
		"object O : I<T> by x" + body + "\nclass D {\n    fun after() {\n    }\n}\n": {"O.a", "D.after"},
	} {
		funcs, _, err := ScoredFunctions(kotlin, "src/A.kt", []byte(src))
		if err != nil {
			t.Errorf("%q: %v", src, err)
			continue
		}
		var got []string
		for _, f := range funcs {
			got = append(got, f.Name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: scored %v, want %v", src, got, want)
		}
	}
}

// A file with nothing in it, one whose expressions and statements all sit
// inside declarations, and one with a property accessor are read.
func TestAReadableKotlinFileIsNotRefused(t *testing.T) {
	for _, src := range []string{
		"",
		"// nothing\n",
		"package a\n\nimport b.c\n",
		"@A\nprivate fun String.f(): Int = 1\n",
		"@A\nprivate\nfun String.f() {\n}\n",
		"val x = 1 to 2\n\nfun f() {\n    1 to 2\n    x.run {\n    }\n}\n",
		"fun f() {\n    var i = 0\n    while (i < 3) {\n        i = i + 1\n    }\n}\n",
		"var hits = 0\n    private set\n\nfun f() = 1\n",
		"val hits: Int\n    get() = 1\n\nfun f() = 1\n",
	} {
		if _, _, err := Kotlin.Parse("src/A.kt", []byte(src)); err != nil {
			t.Errorf("%q: %v", src, err)
		}
	}
}
