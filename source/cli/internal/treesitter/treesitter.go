// Package treesitter is the parse tables lydite reads Rust, TypeScript, TSX,
// Python and Kotlin with, and the questions both the coverage gates and the mutation
// engine ask of a syntax tree.
//
// Go is parsed with go/ast because the language ships its own parser and
// nothing could be more faithful. The others have no parser in the standard
// library and lydite must stay a single statically-linked CGO_ENABLED=0 binary
// for four platforms, which every C-backed tree-sitter binding rules out.
//
// It sits below internal/coverage and internal/mutation rather than inside
// either, and that placement is the whole reason it exists. internal/mutation
// imports internal/coverage — one edge, for whether a Go file is generated —
// so a parser called from coverage could not live in mutation without making
// the mutation engine a dependency of every coverage figure. Nothing here
// imports either of them.
//
// A build missing a `grammar_subset_<lang>` tag panics at that language's
// first parse. The release tags and the module's own test invocation carry all
// six.
package treesitter

import (
	"fmt"
	"path"
	"strings"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"

	"lydite/lydite/internal/runner"
)

// Grammar names one set of parse tables.
//
// It is the answer to "which tables read this file", asked once and shared, so
// that .ts and .tsx cannot be one language in one package and two in another.
type Grammar int

const (
	// Rust reads .rs.
	Rust Grammar = iota + 1
	// TypeScript reads the TypeScript family except .tsx.
	TypeScript
	// TSX reads .tsx, which the TypeScript tables cannot: `<T>(x) => x` is a
	// type assertion in one and an opening JSX tag in the other, so the two are
	// separate parse tables upstream and a .tsx file read by the TypeScript
	// tables produces a tree full of errors.
	TSX
	// Python reads .py.
	Python
	// Kotlin reads .kt. A .kts script is not Kotlin source to lydite.
	Kotlin
)

// GrammarFor picks the tables for one file.
//
// By extension and not by the component's language alone, because .ts and .tsx
// are one language to lydite and two grammars to tree-sitter. A language lydite
// has no tables for is reported as none rather than as an error, so each caller
// decides what that means: no mutants for one, no exclusion for the other.
func GrammarFor(lang runner.Lang, file string) (Grammar, bool) {
	switch lang {
	case runner.Rust:
		return Rust, true
	case runner.TypeScript:
		if strings.EqualFold(path.Ext(file), ".tsx") {
			return TSX, true
		}
		return TypeScript, true
	case runner.Python:
		return Python, true
	case runner.Kotlin:
		if !strings.EqualFold(path.Ext(file), ".kt") {
			return 0, false
		}
		return Kotlin, true
	default:
		return 0, false
	}
}

// Language loads the parse tables.
//
// Called per file rather than held, because the loader caches and a
// package-level value would be a global no test could reset.
func (g Grammar) Language() *gotreesitter.Language {
	switch g {
	case Rust:
		return grammars.RustLanguage()
	case TypeScript:
		return grammars.TypescriptLanguage()
	case TSX:
		return grammars.TsxLanguage()
	case Python:
		return grammars.PythonLanguage()
	case Kotlin:
		return grammars.KotlinLanguage()
	default:
		return nil
	}
}

// ErrUnparsed reports a file the grammar could not read.
//
// It is an error rather than an empty answer, because the two mean opposite
// things and a caller cannot tell them apart: nothing found is a file lydite
// read and had nothing to say about, and an unparsed file is source lydite
// examined nothing of. Which of the two a caller can live with is the caller's
// to decide — mutation reports it, coverage reads it as no exclusion — and
// neither can decide if the answers arrive spelled the same.
type ErrUnparsed struct {
	Path   string
	Reason string
}

func (e ErrUnparsed) Error() string {
	return fmt.Sprintf("%s: the grammar could not parse this file: %s", e.Path, e.Reason)
}

// ErrNoGrammar reports a language lydite holds no tree-sitter tables for.
type ErrNoGrammar struct {
	Lang runner.Lang
}

func (e ErrNoGrammar) Error() string {
	return fmt.Sprintf("no tree-sitter grammar for %q", e.Lang)
}

// Parse reads one file and answers with the root of its tree, together with the
// tables it was read under — every question about a node's type needs both.
//
// A tree carrying an error node is refused. It is a file the grammar did not
// understand — a syntax lydite's tables predate, or a file that does not
// compile — and the byte ranges and line spans read off it come from a
// misreading that nothing downstream can detect. So is one the Kotlin tables
// misread without an error: see misreadKotlin.
//
// It is the one answer to "could this file be read": a reader that asked
// anything less would report a refused file as one declaring nothing.
func (g Grammar) Parse(path string, src []byte) (*gotreesitter.Node, *gotreesitter.Language, error) {
	language := g.Language()
	if language == nil {
		return nil, nil, ErrUnparsed{Path: path, Reason: "the grammar tables did not load"}
	}
	tree, err := gotreesitter.NewParser(language).Parse(src)
	if err != nil {
		return nil, nil, ErrUnparsed{Path: path, Reason: err.Error()}
	}
	root := tree.RootNode()
	if root == nil {
		return nil, nil, ErrUnparsed{Path: path, Reason: "the parse produced no tree"}
	}
	if root.HasErrorOrMissing() {
		return nil, nil, ErrUnparsed{Path: path,
			Reason: "the tree carries a syntax error, so the byte ranges read off it cannot be trusted"}
	}
	if g == Kotlin && misreadKotlin(root, src, language) {
		return nil, nil, ErrUnparsed{Path: path,
			Reason: "a declaration was read as an expression or a statement, so what it declares is missing from the tree"}
	}
	return root, language, nil
}

// misreadKotlin reports whether a tree with no error node still lost a
// declaration.
//
// Where another declaration follows, the Kotlin tables read some modifiers as
// names: `@A`, then `private fun String.f() {}`, is an infix call, and
// `public actual abstract class C<T> {}` is a call taking a lambda. After a
// property with a bare `private set`, `private fun List<Int>.f() = 1` is an
// assignment. Every function inside is then absent with nothing reported. A
// .kt file holds only declarations at its top level, so an expression, an
// assignment or a loop statement there is always such a misreading. Only
// direct children are asked about those, since below them each is ordinary
// code.
//
// The misread kinds are named rather than the declarations, because a tree
// that lost nothing can hold a `simple_identifier`, `setter`, `getter` or
// `annotation` at its top level.
//
// A delegation takes the function after its class with it: `class C : I by x
// {}`, then `fun f() {}`, is one class delegating to the infix call `x {} fun
// f() {}`. `fun` is a hard keyword, so an infix call naming it is a misreading
// at any depth, and a function named `fun` in backticks keeps them. A lambda
// after the delegate is no sign of it: `by a + b {}` reads the class body as
// one and loses nothing, and `by x()` with no body loses `f` without one.
func misreadKotlin(root *gotreesitter.Node, src []byte, language *gotreesitter.Language) bool {
	for i := range root.ChildCount() {
		kind := root.Child(i).Type(language)
		if kind == "assignment" || strings.HasSuffix(kind, "_expression") || strings.HasSuffix(kind, "_statement") {
			return true
		}
	}
	misread := false
	gotreesitter.Walk(root, func(n *gotreesitter.Node, _ int) gotreesitter.WalkAction {
		if n.Type(language) != "infix_expression" {
			return gotreesitter.WalkContinue
		}
		for i := range n.ChildCount() {
			if c := n.Child(i); c.Type(language) == "simple_identifier" && c.Text(src) == "fun" {
				misread = true
				return gotreesitter.WalkStop
			}
		}
		return gotreesitter.WalkContinue
	})
	return misread
}
