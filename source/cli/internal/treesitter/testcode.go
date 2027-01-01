package treesitter

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/odvcencio/gotreesitter"

	"lydite/lydite/internal/runner"
)

// testCode is how one grammar's test code is told from the code it tests.
//
// It lives beside the parse tables rather than in one gate, because "this is
// the suite" is the same question whichever gate asks it: mutating an
// assertion asks whether a suite notices its own tests changing, and scoring
// one reports a complexity figure about code that ships nothing. Two copies of
// the rule would agree until one of them was edited for one gate's reason.
type testCode struct {
	// file reports whether a whole path is the suite.
	file func(path string) bool
	// module is the node type of a module whose contents are the suite, or
	// empty for a language that puts none inside the file it tests.
	//
	// Rust needs it and the others do not: `#[cfg(test)] mod tests` sits
	// inside the file under test, so no path rule can see it.
	module string
	// attribute is the attribute, whitespace removed, that marks such a
	// module. It is a preceding sibling of the module rather than a child.
	attribute string
}

var testConventions = map[Grammar]testCode{
	Rust: {
		file:      rustTestFile,
		module:    "mod_item",
		attribute: "#[cfg(test)]",
	},
	TypeScript: {
		file: typeScriptTestFile,
	},
	Python: {
		file: pythonTestFile,
	},
	Kotlin: {
		file: kotlinTestFile,
	},
}

// TestFile reports whether a whole file is the suite rather than the code
// under test.
func (g Grammar) TestFile(p string) bool {
	convention, ok := testConventions[g.tables()]
	return ok && convention.file != nil && convention.file(p)
}

// TestModule reports whether n is a module whose contents are the suite.
//
// The attribute is a *preceding sibling* of the module rather than a child, so
// this reads the tree's own order rather than looking inside the module. The
// comparison is against the attribute with its whitespace removed, so
// `#[cfg( test )]` is recognised and `#[cfg(feature = "test")]` is not.
//
// A module reached only through a broader condition — `#[cfg(all(test,
// unix))]` — is not recognised, and is mutated and scored. That is the
// direction the rule has to fail in: a form this does not know about produces
// findings an author can see and answer, where a looser match would silently
// stop examining code that ships.
func (g Grammar) TestModule(n *gotreesitter.Node, src []byte, language *gotreesitter.Language) bool {
	convention := testConventions[g.tables()]
	if n == nil || convention.module == "" || convention.attribute == "" {
		return false
	}
	if n.Type(language) != convention.module {
		return false
	}
	prev := n.PrevSibling()
	return prev != nil && strings.EqualFold(compact(prev.Text(src)), convention.attribute)
}

// rustTestAttributes are the attributes under which a test carries the name
// its own function is written with.
//
// The first is the language's own and the other two are how the two async
// runtimes in wide use spell it; nextest names the function either marks
// exactly as it names a plain one. Anything else — `#[rstest]`,
// `#[wasm_bindgen_test]`, a proc-macro nobody has seen — generates names its
// own arguments decide, which is a test that exists and whose name lydite
// cannot produce.
var rustTestAttributes = map[string]bool{
	"#[test]":            true,
	"#[tokio::test]":     true,
	"#[async_std::test]": true,
}

// kotlinTestAnnotations are the annotations that declare a test, by the last
// segment of the annotation's name, and whether the test carries the name its
// function is written with. JUnit names each run of the others from arguments
// or a factory's result, which is a test whose name no parser can state.
var kotlinTestAnnotations = map[string]bool{
	"Test":              true,
	"ParameterizedTest": false,
	"RepeatedTest":      false,
	"TestFactory":       false,
	"TestTemplate":      false,
}

// typeScriptSuites are the calls whose title qualifies the tests written
// inside them, and typeScriptCases the calls that declare a test of their own.
var (
	typeScriptSuites = map[string]bool{"describe": true, "suite": true}
	typeScriptCases  = map[string]bool{"it": true, "test": true}
)

// typeScriptModifiers are the properties that select how a suite or a case
// runs without changing what it is called: `it.skip("t")` is reported under
// `t`, the same as `it("t")`. `each` is deliberately absent — it takes the
// title as a format string and expands it per row, so the name in the report
// is one no reader of the source can produce.
var typeScriptModifiers = map[string]bool{
	"skip": true, "only": true, "todo": true,
	"concurrent": true, "sequential": true, "failing": true,
}

// titleSeparator is what vitest writes between an enclosing describe's title
// and the title inside it: a literal space, greater-than, space.
const titleSeparator = " > "

// callKind is what one TypeScript call declares.
type callKind int

const (
	// notATest is every call that declares no test: an assertion, a helper, a
	// `foo()()` that only looks like a chained one.
	notATest callKind = iota
	// suite is a call whose title qualifies the tests inside it.
	suite
	// testCase is a call that declares a test of its own.
	testCase
)

// DeclaredTest is one test a file declares, read off the grammar rather than
// off a run.
type DeclaredTest struct {
	// Name is the test as its runner reports it: a Rust function qualified by
	// every enclosing module with `::`, a vitest title qualified by every
	// enclosing describe with " > ", a Kotlin function qualified by every
	// enclosing named class and object with ".". It is empty when Unreadable.
	Name string
	// Line is the 1-indexed line the declaration begins on, which is all there
	// is to identify an unreadable one by.
	Line int
	// Unreadable says a test is declared here whose name no parser can state.
	//
	// A template-literal title, a `test.each` row, a title built from a
	// variable, a Rust function behind an attribute macro that generates its
	// own names: the node says a test exists and nothing a parser reads says
	// what it will be called. It is returned rather than skipped because the
	// two answers are opposite — a caller counts this towards the tests it went
	// unable to examine, where dropping it silently reports the file as holding
	// one test fewer than it does.
	Unreadable bool
}

// DeclaredTests is every test one file declares, in the order the tree
// declares them.
//
// It answers for Rust, TypeScript and Kotlin the question go/ast answers for Go, and
// it answers it statically: "new" is a set difference of declared names at two
// revisions, so the enumeration has to hold whether or not anything ran.
//
// A file the grammar could not read is ErrUnparsed and never an empty answer.
// A parse failure is not a file that declares no tests, and a gate reading it
// as one goes green on the change that broke the parser. A language lydite
// parses but enumerates no tests for — Python — is ErrNoGrammar for the
// same reason, spelled out at the switch's default.
func DeclaredTests(lang runner.Lang, p string, src []byte) ([]DeclaredTest, error) {
	g, ok := GrammarFor(lang, p)
	if !ok {
		return nil, ErrNoGrammar{Lang: lang}
	}
	root, language, err := g.Parse(p, src)
	if err != nil {
		return nil, err
	}
	w := &testWalk{g: g, language: language, src: src}
	switch g.tables() {
	case Rust:
		w.rust(root, nil, g.TestFile(p))
	case TypeScript:
		w.typeScript(root, "", false)
	case Kotlin:
		w.scope = w.kotlinScope(root)
		w.kotlin(root, nil)
	default:
		// A grammar with tables but no enumeration of its own is refused, not
		// answered with nothing. The two are opposite answers a caller cannot
		// tell apart, and the wrong one is silently green: "new" is a set
		// difference of declared names, so a language reported as declaring no
		// test at either revision has no new test at either, and the gate over
		// it passes without having looked.
		return nil, ErrNoGrammar{Lang: lang}
	}
	return w.out, nil
}

// testWalk carries one file's parse through the enumeration.
type testWalk struct {
	g        Grammar
	language *gotreesitter.Language
	src      []byte
	out      []DeclaredTest
	// scope is what the names in a Kotlin file stand for.
	scope KotlinScope
}

// rust enumerates the tests under n, qualified by mods — every enclosing
// module's name, outermost first.
//
// inTest says whether n already sits in code the conventions call the suite: a
// `tests/` file, or a `#[cfg(test)]` module. It is what decides an
// unrecognised attribute's meaning, since `#[inline]` on shipped code says
// nothing about tests and `#[rstest]` inside a test module is a test whose
// names come from the macro.
func (w *testWalk) rust(n *gotreesitter.Node, mods []string, inTest bool) {
	for i := range n.ChildCount() {
		c := n.Child(i)
		switch c.Type(w.language) {
		case "mod_item":
			name := w.text(c.ChildByFieldName("name", w.language))
			inner := mods
			if name != "" {
				inner = append(mods[:len(mods):len(mods)], name)
			}
			w.rust(c, inner, inTest || w.g.TestModule(c, w.src, w.language))
		case "function_item":
			w.rustFunction(c, mods, inTest)
		default:
			w.rust(c, mods, inTest)
		}
	}
}

// rustFunction records what the attributes stacked above n say about it.
//
// A function is not descended into: a `fn` written inside a test is a helper
// that no runner names, whatever it is attributed with.
func (w *testWalk) rustFunction(n *gotreesitter.Node, mods []string, inTest bool) {
	recognised, attributed := w.rustAttributes(n)
	switch {
	case recognised:
		name := w.text(n.ChildByFieldName("name", w.language))
		w.out = append(w.out, DeclaredTest{Name: qualify(mods, name, "::"), Line: line(n)})
	case attributed && inTest:
		w.out = append(w.out, DeclaredTest{Line: line(n), Unreadable: true})
	}
}

// rustAttributes reads the whole run of attributes immediately above n, and
// answers whether any is a recognised test attribute and whether there was any
// at all.
//
// The run and not the nearest one: `#[test]` followed by `#[ignore]` leaves
// `#[ignore]` as the function's immediate preceding sibling, and a check that
// looked there alone would read a test carrying two attributes as no test.
// Comments are stepped over — both grammars mark them extra, so the parser
// itself says they are not the next thing.
func (w *testWalk) rustAttributes(n *gotreesitter.Node) (recognised, attributed bool) {
	for p := n.PrevSibling(); p != nil; p = p.PrevSibling() {
		if p.IsExtra() {
			continue
		}
		if p.Type(w.language) != "attribute_item" {
			return recognised, attributed
		}
		attributed = true
		if rustTestAttributes[strings.ToLower(attributePath(compact(p.Text(w.src))))] {
			recognised = true
		}
	}
	return recognised, attributed
}

// attributePath is an attribute's path with any argument list dropped:
// `#[tokio::test(flavor="multi_thread")]` names the same attribute as
// `#[tokio::test]` — the arguments configure the runtime, not which attribute
// it is — so a comparison against rustTestAttributes must not see them.
func attributePath(compact string) string {
	if i := strings.IndexByte(compact, '('); i != -1 && strings.HasSuffix(compact, ")]") {
		return compact[:i] + "]"
	}
	return compact
}

// kotlin enumerates the tests under n, qualified by scopes — every enclosing
// class and object's name, outermost first.
//
// A function is not descended into: no runner names a `fun` written inside
// another.
func (w *testWalk) kotlin(n *gotreesitter.Node, scopes []string) {
	for i := range n.ChildCount() {
		c := n.Child(i)
		kind := c.Type(w.language)
		name := strings.Trim(w.text(childOfType(c, unfieldedNames[Kotlin][kind], w.language)), "`")
		switch kind {
		case "function_declaration":
			w.kotlinFunction(c, scopes, name)
		case "class_declaration", "object_declaration":
			w.kotlin(c, append(scopes[:len(scopes):len(scopes)], name))
		default:
			w.kotlin(c, scopes)
		}
	}
}

// kotlinFunction records what the annotations in n's modifiers say about it.
func (w *testWalk) kotlinFunction(n *gotreesitter.Node, scopes []string, name string) {
	modifiers := childOfType(n, "modifiers", w.language)
	if modifiers == nil {
		return
	}
	for i := range modifiers.ChildCount() {
		annotation := modifiers.Child(i)
		if annotation.Type(w.language) != "annotation" {
			continue
		}
		// `@[A B]` is one annotation node holding several.
		for j := range annotation.ChildCount() {
			on := w.scope.Standing(w.kotlinWrittenName(annotation.Child(j)))
			if on.Test == KotlinNoTest {
				continue
			}
			if kotlinTestAnnotations[on.Name] {
				w.out = append(w.out, DeclaredTest{Name: qualify(scopes, name, "."), Line: line(n)})
			} else {
				w.out = append(w.out, DeclaredTest{Line: line(n), Unreadable: true})
			}
			return
		}
	}
}

// kotlinWrittenName is the whole name of the type n names, as the source
// qualifies it, without backticks or spaces. n is a `user_type` or the
// `constructor_invocation` of an annotation with arguments, and any other node
// has no name.
func (w *testWalk) kotlinWrittenName(n *gotreesitter.Node) string {
	if n.Type(w.language) == "constructor_invocation" {
		n = childOfType(n, "user_type", w.language)
	}
	if n == nil || n.Type(w.language) != "user_type" {
		return ""
	}
	return w.kotlinDotted(n, "type_identifier")
}

// kotlinDotted joins the children of n that are of the given kind with dots.
func (w *testWalk) kotlinDotted(n *gotreesitter.Node, kind string) string {
	var segments []string
	for i := range n.ChildCount() {
		if c := n.Child(i); c.Type(w.language) == kind {
			segments = append(segments, strings.Trim(c.Text(w.src), "`"))
		}
	}
	return strings.Join(segments, ".")
}

// KotlinTest is how sure it is that an annotation declares a test. A greater one
// is surer.
type KotlinTest int

const (
	// KotlinNoTest is an annotation that declares none.
	KotlinNoTest KotlinTest = iota
	// KotlinNamedLikeTest is one with a test annotation's name that nothing in the
	// file ties to a test framework.
	KotlinNamedLikeTest
	// KotlinPackageTest is one a `*` import can take from a framework. A type of
	// the same name in the file's own package hides it.
	KotlinPackageTest
	// KotlinSureTest is one the file names a framework's by an explicit import or
	// a qualified name.
	KotlinSureTest
)

// KotlinStanding is what a name written in a Kotlin file stands for, as an
// annotation.
type KotlinStanding struct {
	// Name is the last segment of the annotation's name, which for a name an
	// `import ... as` binds is the last segment of what it imports.
	Name string
	// Disables says the annotation can be a test framework's that stops a test
	// from running, by its name or by an argument it is written with.
	Disables bool
	// Test is how sure it is that the annotation declares a test.
	Test KotlinTest
	// Unsure is what the answer hangs on where the file does not settle it, and is
	// empty where it does. Two that differ can be two annotations.
	Unsure string
}

// KotlinAnnotation is an annotation, and the declaration that carries it as the
// source writes it. Two declarations a compiler accepts in one scope differ
// somewhere in what they write before their body, so no two share a value.
//
// A type declaration that changes what an annotation's name stands for has one
// too: a `typealias` that names a test or a disabling annotation carries what it
// stands for, and a type that takes a test annotation's name carries Hides.
type KotlinAnnotation struct {
	// Scope is where the declaration sits: the type of every node around it,
	// outermost first, with the name of each that is a class, object or function.
	Scope string
	// Declaration is the declaration's text between its modifiers and its body,
	// verbatim. It is empty for a file annotation, and holds the new name alone
	// for a `typealias`.
	Declaration string
	KotlinStanding
	// Hides says the declaration gives a type of the file's own a test
	// annotation's name, so `@Test` in its scope or package can stand for it.
	Hides bool
	// Aliases says the declaration is a `typealias`, and the standing is that of
	// the name it declares.
	Aliases bool
}

// KotlinAnnotations counts every annotation in a Kotlin file, and answers with
// the scope they were read in. A file the grammar could not read is ErrUnparsed,
// and its scope is still answered.
func KotlinAnnotations(p string, src []byte) (map[KotlinAnnotation]int, KotlinScope, error) {
	root, language, err := Kotlin.Parse(p, src)
	if err != nil {
		return nil, refusedKotlinScope(src), err
	}
	w := &testWalk{g: Kotlin, language: language, src: src}
	w.scope = w.kotlinScope(root)
	found := map[KotlinAnnotation]int{}
	w.kotlinAnnotations(root, nil, found)
	return found, w.scope, nil
}

// kotlinRole is what a known annotation does to a test.
type kotlinRole int

const (
	declaresTest kotlinRole = iota + 1
	disablesTest
	// notOfTests is a production annotation sharing a disabling one's name. It is
	// known to be a class, so importing it settles the name.
	notOfTests
)

// kotlinKnownAnnotations are the annotations whose qualified name settles what
// they do. Any other is unknown, and never evidence that a name is harmless.
var kotlinKnownAnnotations = map[string]kotlinRole{
	"kotlin.test.Test":                           declaresTest,
	"org.junit.Test":                             declaresTest,
	"org.junit.jupiter.api.Test":                 declaresTest,
	"org.junit.jupiter.api.RepeatedTest":         declaresTest,
	"org.junit.jupiter.api.TestFactory":          declaresTest,
	"org.junit.jupiter.api.TestTemplate":         declaresTest,
	"org.junit.jupiter.params.ParameterizedTest": declaresTest,
	"org.testng.annotations.Test":                declaresTest,

	"kotlin.test.Ignore":             disablesTest,
	"org.junit.Ignore":               disablesTest,
	"org.junit.jupiter.api.Disabled": disablesTest,
	"org.testng.annotations.Ignore":  disablesTest,

	// A condition can hold on every run or on none, so each of these can stop its
	// test for good.
	"org.junit.jupiter.api.condition.DisabledForJreRange":            disablesTest,
	"org.junit.jupiter.api.condition.DisabledIf":                     disablesTest,
	"org.junit.jupiter.api.condition.DisabledIfEnvironmentVariable":  disablesTest,
	"org.junit.jupiter.api.condition.DisabledIfEnvironmentVariables": disablesTest,
	"org.junit.jupiter.api.condition.DisabledIfSystemProperties":     disablesTest,
	"org.junit.jupiter.api.condition.DisabledIfSystemProperty":       disablesTest,
	"org.junit.jupiter.api.condition.DisabledInNativeImage":          disablesTest,
	"org.junit.jupiter.api.condition.DisabledOnJre":                  disablesTest,
	"org.junit.jupiter.api.condition.DisabledOnOs":                   disablesTest,
	"org.junit.jupiter.api.condition.EnabledForJreRange":             disablesTest,
	"org.junit.jupiter.api.condition.EnabledIf":                      disablesTest,
	"org.junit.jupiter.api.condition.EnabledIfEnvironmentVariable":   disablesTest,
	"org.junit.jupiter.api.condition.EnabledIfEnvironmentVariables":  disablesTest,
	"org.junit.jupiter.api.condition.EnabledIfSystemProperties":      disablesTest,
	"org.junit.jupiter.api.condition.EnabledIfSystemProperty":        disablesTest,
	"org.junit.jupiter.api.condition.EnabledInNativeImage":           disablesTest,
	"org.junit.jupiter.api.condition.EnabledOnJre":                   disablesTest,
	"org.junit.jupiter.api.condition.EnabledOnOs":                    disablesTest,

	"androidx.room.Ignore":        notOfTests,
	"io.realm.annotations.Ignore": notOfTests,
}

// KotlinScope is what a Kotlin file's package, imports and type aliases make of
// the names written in it. The zero value knows only qualified names.
type KotlinScope struct {
	// imports is the qualified names each imported name can stand for. It holds
	// several because a function and a class can share a name.
	imports map[string][]string
	// aliases is the target of every `typealias` of a name, as the source writes
	// it. Declaration order means nothing in Kotlin, so a target is resolved only
	// when a name is looked up.
	aliases map[string][]string
	// packages are the packages every name is visible from: the file's own and
	// each one it imports with a `*`.
	packages []string
	// visible is what each known annotation one of packages holds does to a test,
	// by the last segment of its name.
	visible map[string]kotlinRole
	// unread is the source of every import and package line the parser lost, and
	// is empty when it lost none.
	unread string
}

// Standing answers what name can stand for as an annotation.
//
// Only a known class settles a name. An explicit import of anything else can be
// a function, which hides no class, so the packages still answer beside it; and
// an import the parser lost can be any. Where the file does not settle the name,
// it can be a disabling annotation, and is less surely a test.
func (s KotlinScope) Standing(name string) KotlinStanding {
	ends, through := s.resolve(name)
	named := slices.Concat(ends, through)
	harmless := ""
	for i, q := range named {
		role := kotlinKnownAnnotations[q]
		if i >= len(ends) {
			role = s.visible[q]
		}
		switch role {
		case declaresTest:
			return KotlinStanding{Name: lastSegment(q), Test: KotlinSureTest}
		case disablesTest:
			return KotlinStanding{Name: lastSegment(q), Disables: true}
		case notOfTests:
			harmless = lastSegment(q)
		}
	}
	if harmless != "" {
		return KotlinStanding{Name: harmless}
	}

	explicit := len(named) > 0
	if !explicit {
		named = []string{name}
	}
	out := KotlinStanding{Name: lastSegment(named[0])}
	for _, q := range named {
		if _, ok := kotlinTestAnnotations[lastSegment(q)]; ok {
			out.Name, out.Test = lastSegment(q), KotlinNamedLikeTest
		}
	}
	switch s.visible[name] {
	case disablesTest:
		out.Name, out.Disables = name, true
	case declaresTest:
		out.Name, out.Test = name, KotlinPackageTest
		if explicit {
			out.Test = KotlinNamedLikeTest
		}
	}
	if s.unread != "" {
		// A pattern that is not UTF-8 does not compile, and matching reads a byte
		// that is not as the same replacement character the conversion gives.
		literal := regexp.QuoteMeta(string([]rune(name)))
		alias := regexp.MustCompile("\\bas(?:\\s+|\\s*`)" + literal + `(?:[^\p{L}\p{N}_]|$)`).MatchString(s.unread)
		out.Disables = out.Disables || alias || DisablesByName(name)
		if alias {
			out.Test = max(out.Test, KotlinNamedLikeTest)
		}
	}
	if out.Test == KotlinNamedLikeTest {
		out.Unsure = strings.Join(slices.Concat(ends, []string{"*"}, s.packages), " ")
	}
	if out.Disables || out.Test != KotlinNoTest {
		out.Unsure += s.unread
	}
	return out
}

// resolve follows name through the file's imports and aliases. ends is what it
// can stand for: qualified names, and any bare one the file neither imports nor
// aliases. through is every bare name an alias led to, each of which one of the
// packages can supply too.
//
// Each name is followed once, so a cycle ends and an alias declared many times
// adds nothing.
func (s KotlinScope) resolve(name string) (ends, through []string) {
	if strings.Contains(name, ".") {
		return []string{name}, nil
	}
	ends = slices.Clone(s.imports[name])
	seen := map[string]bool{name: true}
	names := []string{name}
	for i := 0; i < len(names); i++ {
		for _, target := range s.aliases[names[i]] {
			if seen[target] {
				continue
			}
			seen[target] = true
			if strings.Contains(target, ".") {
				ends = append(ends, target)
				continue
			}
			names = append(names, target)
			ends = append(ends, s.imports[target]...)
			if len(s.imports[target]) == 0 && len(s.aliases[target]) == 0 {
				ends = append(ends, target)
			}
		}
	}
	return ends, names[1:]
}

// DisablesByName reports whether a disabling annotation has the last segment of
// name, and name is not one known to be a production annotation's in full.
func DisablesByName(name string) bool {
	if kotlinKnownAnnotations[name] == notOfTests {
		return false
	}
	for q, role := range kotlinKnownAnnotations {
		if role == disablesTest && lastSegment(q) == lastSegment(name) {
			return true
		}
	}
	return false
}

func lastSegment(name string) string {
	return name[strings.LastIndexByte(name, '.')+1:]
}

// refusedKotlinScope reads the scope of a file Parse refuses. The tree of one can
// have lost imports, and what it lost is in the scope's unread: a header node with
// an error in it is not believed, and an `import` or `package` outside every
// believed header and comment is one the parser did not read as such.
func refusedKotlinScope(src []byte) KotlinScope {
	s := KotlinScope{}
	var read [][2]int
	if language := Kotlin.Language(); language != nil {
		if tree, err := gotreesitter.NewParser(language).Parse(src); err == nil && tree.RootNode() != nil {
			w := &testWalk{g: Kotlin, language: language, src: src}
			s = w.kotlinScope(tree.RootNode())
			gotreesitter.Walk(tree.RootNode(), func(n *gotreesitter.Node, _ int) gotreesitter.WalkAction {
				switch n.Type(language) {
				case "import_header", "package_header", "line_comment", "multiline_comment":
					if !n.HasErrorOrMissing() {
						read = append(read, [2]int{int(n.StartByte()), int(n.EndByte())})
						return gotreesitter.WalkSkipChildren
					}
				}
				return gotreesitter.WalkContinue
			})
		}
	}
	for _, m := range kotlinHeaderWord.FindAllIndex(src, -1) {
		if !slices.ContainsFunc(read, func(r [2]int) bool { return r[0] <= m[0] && m[0] < r[1] }) {
			s.unread += string(src[m[0]:m[1]]) + "\n"
		}
	}
	return s
}

// kotlinHeaderWord is an `import` or a `package` to the end of its line.
var kotlinHeaderWord = regexp.MustCompile(`\b(?:import|package)\b.*`)

func (w *testWalk) kotlinScope(root *gotreesitter.Node) KotlinScope {
	s := KotlinScope{imports: map[string][]string{}, aliases: map[string][]string{}, visible: map[string]kotlinRole{}}
	gotreesitter.Walk(root, func(n *gotreesitter.Node, _ int) gotreesitter.WalkAction {
		kind := n.Type(w.language)
		if kind == "type_alias" {
			name, target := w.kotlinAlias(n)
			if target != "" {
				s.aliases[name] = append(s.aliases[name], target)
			}
			return gotreesitter.WalkSkipChildren
		}
		if kind != "package_header" && kind != "import_header" {
			return gotreesitter.WalkContinue
		}
		if n.HasErrorOrMissing() {
			return gotreesitter.WalkSkipChildren
		}
		name := ""
		if identifier := childOfType(n, "identifier", w.language); identifier != nil {
			name = w.kotlinDotted(identifier, "simple_identifier")
		}
		if kind == "package_header" || childOfType(n, "wildcard_import", w.language) != nil {
			s.packages = append(s.packages, name)
			return gotreesitter.WalkSkipChildren
		}
		as := lastSegment(name)
		if alias := childOfType(n, "import_alias", w.language); alias != nil {
			as = w.kotlinDotted(alias, "type_identifier")
		}
		s.imports[as] = append(s.imports[as], name)
		return gotreesitter.WalkSkipChildren
	})
	for q, role := range kotlinKnownAnnotations {
		name := lastSegment(q)
		if role != notOfTests && slices.Contains(s.packages, strings.TrimSuffix(q, "."+name)) {
			s.visible[name] = role
		}
	}
	return s
}

// kotlinAlias is the name a `type_alias` declares and the name it stands for,
// which is empty when that is no plain type.
func (w *testWalk) kotlinAlias(n *gotreesitter.Node) (name, target string) {
	if target := childOfType(n, "user_type", w.language); target != nil {
		return w.kotlinDotted(n, "type_identifier"), w.kotlinWrittenName(target)
	}
	return w.kotlinDotted(n, "type_identifier"), ""
}

// kotlinAnnotations counts into found the annotations under n, scopes being
// every node around it, outermost first.
func (w *testWalk) kotlinAnnotations(n *gotreesitter.Node, scopes []string, found map[KotlinAnnotation]int) {
	kind := n.Type(w.language)
	if kind == "annotation" || kind == "file_annotation" {
		on := KotlinAnnotation{}
		if kind == "annotation" {
			// The last scope is the declaration itself, or its modifiers.
			carrier, after := n.Parent(), n
			depth := len(scopes) - 1
			if strings.HasSuffix(carrier.Type(w.language), "modifiers") {
				carrier, after = carrier.Parent(), carrier
				depth--
			}
			on.Scope = strings.Join(scopes[:depth], " > ")
			on.Declaration = w.kotlinHead(carrier, after)
		}
		for i := range n.ChildCount() {
			if name := w.kotlinWrittenName(n.Child(i)); name != "" {
				on.KotlinStanding = w.scope.Standing(name)
				if on.Test != KotlinNoTest && w.kotlinSwitchedOff(n.Child(i)) {
					on.KotlinStanding = KotlinStanding{Name: on.Name, Disables: true}
				}
				found[on]++
			}
		}
	}
	if on := w.kotlinTypeStanding(n); on.Disables || on.Test != KotlinNoTest || on.Hides {
		on.Scope = strings.Join(scopes, " > ")
		found[on]++
	}
	scope := kind
	if named, ok := unfieldedNames[Kotlin][kind]; ok {
		scope += " " + w.text(childOfType(n, named, w.language))
	}
	scopes = append(scopes, scope)
	for i := range n.ChildCount() {
		w.kotlinAnnotations(n.Child(i), scopes, found)
	}
}

// kotlinSwitchedOff reports whether an annotation's arguments set `enabled`, which
// is how TestNG's `@Test` stops its test from running, to anything but a literal
// `true`. The value can be a constant, whose own value the file need not hold.
func (w *testWalk) kotlinSwitchedOff(n *gotreesitter.Node) bool {
	arguments := childOfType(n, "value_arguments", w.language)
	if arguments == nil {
		return false
	}
	for i := range arguments.ChildCount() {
		argument := arguments.Child(i)
		if childOfType(argument, "=", w.language) == nil ||
			strings.Trim(w.text(childOfType(argument, "simple_identifier", w.language)), "`") != "enabled" {
			continue
		}
		if w.text(childOfType(argument, "boolean_literal", w.language)) != "true" {
			return true
		}
	}
	return false
}

// kotlinTypeStanding is what n does to the names of annotations, n being a
// `typealias` or an annotation class. It is zero for any other node.
func (w *testWalk) kotlinTypeStanding(n *gotreesitter.Node) KotlinAnnotation {
	var on KotlinAnnotation
	var name string
	switch n.Type(w.language) {
	case "type_alias":
		var target string
		if name, target = w.kotlinAlias(n); target != "" {
			on.KotlinStanding = w.scope.Standing(target)
		}
		on.Declaration, on.Aliases = "typealias "+name, true
	case "class_declaration":
		modifiers := childOfType(n, "modifiers", w.language)
		if modifiers == nil || !w.kotlinModified(modifiers, "annotation") {
			return on
		}
		name = w.kotlinDotted(n, "type_identifier")
		on.Name, on.Declaration = name, "annotation class "+name
	}
	_, taken := kotlinTestAnnotations[name]
	on.Hides = taken && on.Test != KotlinSureTest
	return on
}

// kotlinModified reports whether modifiers holds the given class modifier.
func (w *testWalk) kotlinModified(modifiers *gotreesitter.Node, modifier string) bool {
	for i := range modifiers.ChildCount() {
		if c := modifiers.Child(i); c.Type(w.language) == "class_modifier" && c.Text(w.src) == modifier {
			return true
		}
	}
	return false
}

// kotlinHead is the text of n that follows its child after, up to n's body.
func (w *testWalk) kotlinHead(n, after *gotreesitter.Node) string {
	start, end := after.EndByte(), after.EndByte()
	for i := range n.ChildCount() {
		c := n.Child(i)
		if c.StartByte() < start {
			continue
		}
		if strings.HasSuffix(c.Type(w.language), "_body") {
			break
		}
		end = c.EndByte()
	}
	return strings.TrimSpace(string(w.src[start:end]))
}

// typeScript enumerates the tests under n, prefixed by every enclosing
// describe's title.
//
// unreadable says one of those enclosing titles could not be read, which the
// tests inside inherit: a test under a describe nobody can name has no name of
// its own either, however plain its own title is.
func (w *testWalk) typeScript(n *gotreesitter.Node, prefix string, unreadable bool) {
	for i := range n.ChildCount() {
		c := n.Child(i)
		if c.Type(w.language) != "call_expression" {
			w.typeScript(c, prefix, unreadable)
			continue
		}
		kind, title, readable := w.typeScriptCall(c)
		switch kind {
		case notATest:
			w.typeScript(c, prefix, unreadable)
		case suite:
			w.typeScript(c, qualify([]string{prefix}, title, titleSeparator), unreadable || !readable)
		case testCase:
			if unreadable || !readable {
				w.out = append(w.out, DeclaredTest{Line: line(c), Unreadable: true})
			} else {
				w.out = append(w.out, DeclaredTest{Name: qualify([]string{prefix}, title, titleSeparator), Line: line(c)})
			}
			w.typeScript(c, prefix, unreadable)
		}
	}
}

// typeScriptCall sorts one call into a suite, a test case, or neither, and
// reads the title it was given.
//
// readable is false for a call that declares something whose title only exists
// once the file has run — a template literal, a title held in a variable, or
// any `.each(...)` chain, whose callee is itself a call and whose title is a
// format string expanded per row.
func (w *testWalk) typeScriptCall(n *gotreesitter.Node) (kind callKind, title string, readable bool) {
	callee := n.ChildByFieldName("function", w.language)
	if callee == nil {
		return notATest, "", false
	}
	base, chained := w.typeScriptCallee(callee)
	switch {
	case typeScriptSuites[base]:
		kind = suite
	case typeScriptCases[base]:
		kind = testCase
	default:
		return notATest,
			"", // [lydite:exclude_from_mutation][the caller's switch branches on kind alone for notATest, so no string spliced in here is ever read]
			false // [lydite:exclude_from_mutation][and never reads readable either, so no bool spliced in here is ever read]
	}
	if chained {
		return kind, "", false // [lydite:exclude_from_mutation][readable=false here always sends the caller past title — a chained suite marks every descendant unreadable regardless of the prefix it built, and a chained case takes the branch that does not read title at all]
	}
	args := n.ChildByFieldName("arguments", w.language)
	if args == nil || args.NamedChildCount() == 0 {
		return kind, "", false
	}
	title, readable = w.stringLiteral(args.NamedChild(0))
	return kind, title, readable
}

// typeScriptCallee names the function a call is made on, and says whether it
// was reached through a further call: `it`, `it.skip`, `it.concurrent.skip`
// and `it.each([...])` are all `it`, and only a chain ending in `.each(...)`
// is chained.
func (w *testWalk) typeScriptCallee(n *gotreesitter.Node) (base string, chained bool) {
	switch n.Type(w.language) {
	case "identifier":
		return n.Text(w.src), false
	case "member_expression":
		base, ok := w.baseIdentifierThroughModifiers(n)
		if !ok {
			return "", // [lydite:exclude_from_mutation][the caller looks this base up in typeScriptSuites and typeScriptCases, which "" fails the same way any other unrecognised name would]
				false // [lydite:exclude_from_mutation][chained is never read once that lookup fails — the default case returns before it reaches the "if chained" check]
		}
		return base, false
	case "call_expression":
		// Any modifier that returns a function before the title and body are
		// given — `.each([...])`, `.skipIf(cond)`, `.runIf(cond)` and
		// whichever of these vitest adds next — is chained. The property name
		// is not checked against a fixed list: what marks a call as one of
		// these is the shape (a call on a call on a recognised base), not
		// which word it spells, so a modifier this table has never seen is
		// still recognised as one rather than read as not a test at all.
		inner := n.ChildByFieldName("function", w.language)
		if inner == nil || inner.Type(w.language) != "member_expression" {
			return "", false
		}
		object := inner.ChildByFieldName("object", w.language)
		if object == nil {
			return "", false
		}
		base, ok := w.baseIdentifierThroughModifiers(object)
		if !ok {
			return "", false
		}
		return base, true
	default:
		return "", false
	}
}

// baseIdentifierThroughModifiers walks a chain of member expressions whose
// properties are every one a recognised modifier, down to the identifier they
// are all written on — so `it.concurrent.skip` reaches `it` exactly as
// `it.skip` does, and a chain carrying anything else (a typo, an unrecognised
// property) reaches nothing rather than the wrong base.
func (w *testWalk) baseIdentifierThroughModifiers(n *gotreesitter.Node) (string, bool) {
	switch n.Type(w.language) {
	case "identifier":
		return n.Text(w.src), true
	case "member_expression":
		object := n.ChildByFieldName("object", w.language)
		property := w.text(n.ChildByFieldName("property", w.language))
		if object == nil || !typeScriptModifiers[property] {
			return "", // [lydite:exclude_from_mutation][every caller destructures (base, ok) and reads base only when ok is true, so no string spliced in here alongside ok=false is ever read]
				false // [lydite:exclude_from_mutation][and an empty base already fails typeScriptSuites/typeScriptCases the same way any unrecognised name would, whatever ok claims — see typeScriptCallee's member_expression case]
		}
		return w.baseIdentifierThroughModifiers(object)
	default:
		return "", false
	}
}

// stringLiteral reads a title written as a plain quoted string.
//
// A string carrying an escape sequence is reported unreadable rather than
// handed back with its backslashes: what the runner reports is the escape
// decoded, and a name spelled the way the source spells it would give the
// rerun a filter matching nothing and report the test as skipped.
func (w *testWalk) stringLiteral(n *gotreesitter.Node) (string, bool) {
	if n == nil || n.Type(w.language) != "string" {
		return "", false // [lydite:exclude_from_mutation][readable=false here sends every caller past title — typeScript's switch never reads a title beside a false readable, so the empty string is never compared or stored]
	}
	text := n.Text(w.src)
	if len(text) < 2 || text[0] != text[len(text)-1] {
		return "", false
	}
	inner := text[1 : len(text)-1]
	if strings.Contains(inner, `\`) {
		return "", false // [lydite:exclude_from_mutation][the same guard as above: readable=false is what a caller acts on, and no caller reads a title beside it]
	}
	return inner, true
}

// text is a node's source, or empty where there is no node.
func (w *testWalk) text(n *gotreesitter.Node) string {
	if n == nil {
		return ""
	}
	return n.Text(w.src)
}

// qualify joins the scopes a test is written in to its own name. An empty
// scope contributes nothing, so a test at the top level is its bare name.
func qualify(scopes []string, name, separator string) string {
	parts := make([]string, 0, len(scopes)+1)
	for _, scope := range scopes {
		if scope != "" {
			parts = append(parts, scope)
		}
	}
	return strings.Join(append(parts, name), separator)
}

// line is the 1-indexed line a node begins on, which is how every gate reads a
// declaration's position.
func line(n *gotreesitter.Node) int {
	return int(n.StartPoint().Row) + 1
}

// rustTestFile reports whether a whole file is Rust's test code: the
// integration and benchmark directories the toolchain treats as test targets.
//
// The unit tests Rust puts *inside* the file they test are excluded by
// TestModule instead, since no path rule can see them.
func rustTestFile(p string) bool {
	for _, dir := range []string{"tests/", "benches/"} {
		if strings.HasPrefix(p, dir) || strings.Contains(p, "/"+dir) {
			return true
		}
	}
	return false
}

// typeScriptTestFile recognises the two conventions every JavaScript runner
// lydite ships supports: a `.test.` or `.spec.` infix, and a `__tests__`
// directory.
func typeScriptTestFile(p string) bool {
	base := path.Base(p)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec") {
		return true
	}
	return strings.HasPrefix(p, "__tests__/") || strings.Contains(p, "/__tests__/")
}

// pythonTestFile recognises the conventions pytest discovers a test file by: a
// `test_` prefix or a `_test` suffix on the stem, and a `tests` directory.
//
// There is no module rule beside it, because Python has no in-file convention
// for test code the way Rust's `#[cfg(test)] mod tests` is one — a test lives
// in a file pytest collects, and nothing marks one inside a file that ships.
// `conftest.py` is deliberately unrecognised: it holds fixtures and hooks
// rather than tests, and an unrecognised form failing open — scored, and so
// visible — is the direction every rule here fails in.
func pythonTestFile(p string) bool {
	base := path.Base(p)
	stem := strings.TrimSuffix(base, path.Ext(base))
	if strings.HasPrefix(stem, "test_") || strings.HasSuffix(stem, "_test") {
		return true
	}
	return strings.HasPrefix(p, "tests/") || strings.Contains(p, "/tests/")
}

// kotlinTestFile reports whether a file sits in a Gradle test source set, a
// directory `src/<set>/` whose name isKotlinTestSet accepts.
func kotlinTestFile(p string) bool {
	segments := strings.Split(p, "/")
	// The last segment is the file, so a source set has one after it.
	for i := 0; i+2 < len(segments); i++ {
		if segments[i] == "src" && isKotlinTestSet(segments[i+1]) {
			return true
		}
	}
	return false
}

// isKotlinTestSet reads a source set's name as its words, split at capitals,
// `-` and `_`, which is how Gradle's plugins and a build script compose one from
// a target, a kind and a variant. A test set has the word `test` or `tests`, in
// any case: `test`, `jvmTest`, `testDebug`, `integrationTests`,
// `integration-test`. In `testFixtures` and its variants the kind is the two
// words together, and it is not test code.
func isKotlinTestSet(set string) bool {
	words := kotlinSetWord.FindAllString(set, -1)
	for i, word := range words {
		if (strings.EqualFold(word, "test") || strings.EqualFold(word, "tests")) &&
			(i+1 == len(words) || !strings.EqualFold(words[i+1], "fixtures")) {
			return true
		}
	}
	return false
}

var kotlinSetWord = regexp.MustCompile(`[^A-Z_-]+|[A-Z][^A-Z_-]*`)

// compact removes every space from an attribute, so one form is recognised
// however it is spaced.
func compact(s string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, s)
}
