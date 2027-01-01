package referral

import (
	"cmp"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"lydite/lydite/internal/annotation"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/pathmatch"
	"lydite/lydite/internal/treesitter"
)

// Disqualification is one reason a change may not take the unattended path,
// with the evidence that produced it.
//
// One is reported per kind per file, never per occurrence. A file that adds
// forty suppressions has one problem, not forty, and forty rows saying so
// would bury the referral line underneath them.
type Disqualification struct {
	// Kind is the short name of the veto, for the report's label.
	Kind string
	// Path is the file that tripped it, and with Kind forms the identity of
	// the finding.
	Path string
	// Evidence names what was found. A veto the reader cannot locate is one
	// they cannot argue with.
	Evidence string
}

// Kinds a caller supplies rather than this package computing them.
//
// Each is read off something the line-level diff evidence Disqualifications
// is given does not carry: a public-API diff, the author's own declaration,
// the text of a manifest at two revisions. The caller that has it appends the
// Disqualification; the names live here so the two sides spell the same
// label, and so a reader of this file sees every kind a report can carry.
const (
	// DisqualificationAPIBreakDeclared is a change whose author declared a
	// breaking API change. The claim may only ever add a referral, so it is
	// honoured with no corroboration from the surface diff and has no power
	// over the undeclared-break gate (see docs/adr/0040).
	DisqualificationAPIBreakDeclared = "api break declared"
	// DisqualificationAPISurfaceUncomputable is a component whose exported
	// API could not be compared at all. Neither pass nor fail is true of it:
	// failing is a gate the author cannot clear, since the merge-base's tree
	// is not theirs to fix, and passing is a gate that could not run
	// rendering as one that ran and found nothing.
	DisqualificationAPISurfaceUncomputable = "api surface could not be compared"
	// DisqualificationDependencyAdded is a change that pins a package the
	// merge-base did not, direct or transitive. Adding a dependency is not
	// wrong, which is why it refers rather than fails: there is no further
	// work the author could do to clear it, and new untrusted code entering
	// the tree is what an advisory database has nothing to say about (see
	// docs/adr/0047).
	DisqualificationDependencyAdded = "dependency added"
	// DisqualificationDependencyDeltaUnmeasured is a manifest whose
	// dependency set could not be built at one of the two sides — an
	// ecosystem with no reader, or content that did not parse. "lydite does
	// not know whether this change added a dependency" and "it did not" must
	// not reach the same verdict, because the first is where a malformed or
	// novel lockfile lands and the second is where routine maintenance does.
	DisqualificationDependencyDeltaUnmeasured = "dependency delta could not be measured"
)

// suppressionTokens are annotations that turn a finding off.
//
// Every one of them is a way of satisfying a check by doing less checking,
// which is the dividing line the whole referral model rests on: these are not
// measurements of the code, they are evidence that something tried to make a
// verdict go away, and they must never be clearable by the thing that
// produced them.
// The whole-file and whole-crate forms sit alongside the per-line ones
// because they are strictly more powerful: `#![allow(clippy::all)]` silences
// for an entire crate the very check internal/rust runs, and `@ts-nocheck`
// turns off type checking for a whole file. Catching only the narrow form
// would veto the small suppression and wave the large one through.
var suppressionTokens = []string{
	"nosemgrep",
	// Every lydite declaration, by the prefix they share: a mutant nobody
	// can kill, a function whose coverage is taken in another process. Each
	// is asserted by its author and checkable by nobody, so clearing the gate
	// merges unattended and declaring it unclearable puts a human on the
	// claim. The prefix is imported rather than respelled, and read instead
	// of the individual tokens — a list of those here would go stale the
	// first time a gate is added, silently, in the one place where a missed
	// suppression means a change merges unread.
	annotation.Prefix,
	"#nosec",
	"//gosec:disable",
	"#[allow(",
	"#![allow(",
	"#[expect(",
	"#![expect(",
	"biome-ignore",
	"eslint-disable",
	"@ts-ignore",
	"@ts-expect-error",
	"@ts-nocheck",
}

// substringSuppressionTokens are suppression markers whose own tool reads
// them by plain substring, so a word boundary here would open exactly the
// gap this package exists to close.
//
// gitleaks reads `gitleaks:allow` with an unanchored match: `# xgitleaks:allow`
// clears a secret finding for gitleaks exactly as `# gitleaks:allow` does,
// because gitleaks does not require the token to start a word. Checking it
// with containsAny's word-boundary rule would let a change spell the marker
// with a leading identifier character and merge unattended — the marker is
// suppressing gitleaks's own reading of the line, not lydite's, so it is
// lydite that has to match gitleaks's rule and not its own.
var substringSuppressionTokens = []string{
	"gitleaks:allow",
}

// shellcheckDirectiveName is how Disqualifications' evidence names a
// ShellCheck directive, which has no one fixed spelling to quote.
//
// ShellCheck reads a directive as `#`, any run of spaces and tabs,
// `shellcheck`, then at least one more — so `# shellcheck disable=SC2086`,
// `#shellcheck disable=all` and `#  shellcheck  source=/dev/null` are all
// directives, and no single literal token matches every one of them. Every
// directive is vetoed, not only `disable=`: `source=/dev/null` is ShellCheck's
// own documented way to silence a missing-source warning, `shell=` changes the
// dialect and with it which checks apply, and `extended-analysis=false` turns
// the dataflow checks off. A list of the narrowing keys would go stale the
// first time ShellCheck added one, and the cost of vetoing the rest is a
// referral for a change a person then reads.
const shellcheckDirectiveName = "a shellcheck directive"

// skipTokens stop a test from running or from being counted.
//
// The `.only` forms belong here even though they read as a focusing tool
// rather than a skip: `describe.only` silently stops every *other* test in
// the file from running, which is the same outcome as skipping them and is
// harder to notice, since the suite still reports passes.
var skipTokens = []string{
	"t.Skip(",
	"//go:build ignore",
	"// +build ignore",
	"t.Skipf(",
	"t.SkipNow(",
	"#[ignore]",
	"it.skip(",
	"test.skip(",
	"describe.skip(",
	"it.todo(",
	"test.todo(",
	"it.only(",
	"test.only(",
	"describe.only(",
	"xit(",
	"xdescribe(",
}

// The spellings of a Kotlin name on one line. A segment is a run in backticks, or
// letters and digits of any script, and a dot can have spaces around it. The
// bound on the segments keeps reading a line linear in its length.
const (
	kotlinWord    = `[\p{L}\p{N}_]+`
	kotlinQuoted  = "`[^`]+`"
	kotlinSegment = `(?:` + kotlinQuoted + `|` + kotlinWord + `)`
	kotlinName    = kotlinSegment + `(?:\s*\.\s*` + kotlinSegment + `){0,30}`
)

var (
	// kotlinAnnotation matches the start of an annotation, behind a use-site target
	// or not. It captures the name as written, or nothing for the `[` of a group.
	kotlinAnnotation = regexp.MustCompile(`@(?:\w+\s*:\s*)?(?:\[|(` + kotlinName + `))`)
	// kotlinGrouped captures a name written anywhere.
	kotlinGrouped = regexp.MustCompile(`(` + kotlinName + `)`)
	// kotlinAlias matches a `typealias` on one line, and captures the name it
	// declares and what that stands for.
	kotlinAlias = regexp.MustCompile(`\btypealias(\s+` + kotlinWord + `|\s*` + kotlinQuoted + `)[^=]*=\s*(` + kotlinName + `)`)

	kotlinSegments = regexp.MustCompile(kotlinSegment)
)

// workflowDir is the tree whose contents decide what CI runs at all. A change
// that edits it can turn off the checks that would have judged it, so every
// changed path under it is vetoed as disqualificationWorkflowEdited — except
// where Decide's Evidence measured the file's change as a `uses:` bump alone
// (see Evidence.UsesOnly).
const workflowDir = ".github/workflows"

// disqualificationWorkflowEdited is the veto a changed path under workflowDir
// trips.
const disqualificationWorkflowEdited = "CI workflow edited"

// gitAttributes decides how git renders a diff. A `-diff` or `binary`
// attribute replaces a hunk body with "Binary files ... differ", and the
// attribute is read from the branch — so a change that edits this file is
// changing the evidence this package reads about itself. `--text` stops the
// rendering trick; this veto covers the rest of what the file can do.
const gitAttributes = ".gitattributes"

// gitleaksConfig and gitleaksIgnore are gitleaks' own suppression surfaces.
// lydite passes no --config, so gitleaks discovers both at whatever
// directory it is told to scan — matched by base name rather than a
// repository-root path, the same way gitAttributes is, since the scan root
// referral runs over is not always the repository root. An allowlist broad
// enough to match every path, or a fingerprint an author has decided is not
// a secret, switches the gate off exactly as removing a #nosec would — and
// neither is a token any one line can be checked against, so the file
// itself is the veto.
const gitleaksConfig = ".gitleaks.toml"
const gitleaksIgnore = ".gitleaksignore"

// golangciConfigs are the base names golangci-lint discovers its config
// under, at whatever directory it is run from or above it. A config can switch
// linters off or exclude findings wholesale, and no single line can be checked
// for that, so the file itself is the veto.
var golangciConfigs = []string{
	".golangci.yml",
	".golangci.yaml",
	".golangci.toml",
	".golangci.json",
}

// isGradleBuild reports whether p is part of a Gradle build or its wrapper. A
// build script or the wrapper decides what the test and coverage tasks run, so
// an edit can turn a gate off in ways no single line can be checked for. So can a
// version catalog, which maps an alias to a plugin, the checksums and keys
// dependencies are verified against, and the files that choose the JVM and the
// Android SDK a build runs on. An included build is matched only under the name
// build-logic.
func isGradleBuild(p string) bool {
	switch base := path.Base(p); {
	case base == "gradle.properties", base == "gradlew", base == "gradlew.bat",
		base == "gradle-daemon-jvm.properties", base == "local.properties",
		strings.HasSuffix(base, ".gradle"), strings.HasSuffix(base, ".gradle.kts"),
		strings.HasSuffix(base, ".versions.toml"):
		return true
	}
	rooted := "/" + p
	return strings.Contains(rooted, "/buildSrc/") || strings.Contains(rooted, "/build-logic/") ||
		strings.Contains(rooted, "/gradle/wrapper/") || strings.HasSuffix(rooted, "/gradle/verification-metadata.xml") ||
		strings.HasSuffix(rooted, "/gradle/verification-keyring.keys") || strings.HasSuffix(rooted, "/gradle/verification-keyring.gpg")
}

// testDeclarations open a test. Removing one is how a check stops failing
// without anything being fixed, which is the same "made a verdict go away"
// evidence a suppression is — so it is read from removed lines, and only in
// files that look like tests, where these tokens cannot mean anything else.
var testDeclarations = []string{
	"func Test",
	"func Benchmark",
	"func Fuzz",
	"#[test]",
	"def test",
	"it(",
	"test(",
	"describe(",
}

// Disqualifications returns every veto the change trips, one per kind per
// file, in the order the change presents them.
//
// It returns all of them rather than stopping at the first, because the
// report is meant to be actionable: an author who removes one suppression
// only to be referred again for a second has learnt nothing from the first
// run. It collapses repeats within a file for the opposite reason — a file
// that adds forty suppressions has one problem, and forty rows saying so
// would bury the verdict.
//
// A suppression rewritten by a formatter counts as newly added, since the
// diff shows it as a removal and an addition. That is fail-closed on purpose
// — the cost is an occasional referral for a change that only moved a line,
// and the alternative is matching removals against additions to decide which
// are "really" new, which is a heuristic an agent can aim at.
func Disqualifications(ch Change, extra Disqualifiers) []Disqualification {
	v := vetoes{seen: map[[2]string]bool{}}
	for _, line := range ch.Added {
		v.addedLine(line, ch.KotlinScopes[line.Path])
	}
	v.lostTestFiles(ch)
	for _, line := range ch.Removed {
		if IsTestPath(line.Path) {
			v.removedTestLine(line, ch.KotlinScopes[line.Path])
		}
	}
	// The tree reads an annotation however it is spelled: aliased, split over
	// lines, in backticks. An annotation whose name comes to stand for another is a
	// delta too. The line checks above run over every file, and are all that
	// covers one it cannot read.
	inFile := map[string][]AnnotationDelta{}
	for _, a := range ch.Annotations {
		inFile[a.Path] = append(inFile[a.Path], a)
	}
	for _, a := range ch.Annotations {
		v.annotation(a, inFile[a.Path])
	}
	// A gate that parses a file scores nothing in one it cannot read, so a line
	// that breaks the parse takes every function in the file out of the gates.
	for _, p := range ch.Unreadable {
		v.add("source became unreadable", p, p+" parses at the merge-base and not at HEAD")
	}
	// Gradle resolves a configuration no lock state names freely, and the advisory
	// check reads only what is locked, so neither one fails over a lost lock.
	for _, l := range ch.LostLocks {
		v.add("dependency lock lost", l.Path, l.Path+" "+l.Reason)
	}
	for _, p := range ch.Paths {
		v.path(p, extra)
	}
	return v.out
}

// vetoes collects disqualifications in the order they are added, keeping the
// first of each kind for a file.
type vetoes struct {
	seen map[[2]string]bool
	out  []Disqualification
}

func (v *vetoes) add(kind, p, evidence string) {
	key := [2]string{kind, p}
	if v.seen[key] {
		return
	}
	v.seen[key] = true
	v.out = append(v.out, Disqualification{Kind: kind, Path: p, Evidence: gitdiff.Reportable(evidence)})
}

// addedLine vetoes a line that turns a finding off or stops a test from running.
// scope is that of the line's file, where it is Kotlin.
func (v *vetoes) addedLine(line DiffLine, scope treesitter.KotlinScope) {
	if tok, ok := containsAny(line.Text, suppressionTokens); ok {
		v.add("suppression added", line.Path, fmt.Sprintf("%s introduces %s", line.Path, tok))
	} else if tok, ok := containsSubstring(line.Text, substringSuppressionTokens); ok {
		v.add("suppression added", line.Path, fmt.Sprintf("%s introduces %s", line.Path, tok))
	} else if name, ok := containsCommentDirective(line.Text); ok {
		v.add("suppression added", line.Path, fmt.Sprintf("%s introduces //%s", line.Path, name))
	} else if containsShellcheckDirective(line.Text) {
		v.add("suppression added", line.Path, fmt.Sprintf("%s introduces %s", line.Path, shellcheckDirectiveName))
	}
	if tok, ok := containsAny(line.Text, skipTokens); ok {
		v.add("test disabled", line.Path, fmt.Sprintf("%s introduces %s", line.Path, tok))
	}
	switch {
	case isKotlin(line.Path):
		v.addedKotlinLine(line, scope)
	case isJava(line.Path) && IsTestPath(line.Path):
		// No scope is read for Java, so the path is what keeps a production
		// annotation of the same name, such as Room's, from counting.
		v.disablingAnnotations(line, kotlinNamesIn(line.Text), treesitter.DisablesByName)
	}
}

// isJava reports whether p is a Java source file. Java has no grammar here, so
// its annotations are matched by line alone.
func isJava(p string) bool {
	return path.Ext(p) == ".java"
}

// addedKotlinLine vetoes a disabling annotation the line writes or aliases.
func (v *vetoes) addedKotlinLine(line DiffLine, scope treesitter.KotlinScope) {
	names := kotlinNamesIn(line.Text)
	if m := kotlinAlias.FindStringSubmatch(line.Text); m != nil {
		names = append(names, kotlinPlain(m[2]))
	}
	v.disablingAnnotations(line, names, func(name string) bool { return scope.Standing(name).Disables })
}

// disablingAnnotations vetoes each of names, annotations the line adds, that
// disables says stops a test.
//
// The evidence writes an annotation's name without its `@`, which a pull request
// comment renders as a mention of a user, and through annotationName.
func (v *vetoes) disablingAnnotations(line DiffLine, names []string, disables func(string) bool) {
	for _, name := range names {
		if disables(name) {
			v.add("test disabled", line.Path, fmt.Sprintf("%s introduces the annotation %s", line.Path, annotationName(name)))
		}
	}
}

// lostTestFiles vetoes every test file the change takes out of the suite whole.
func (v *vetoes) lostTestFiles(ch Change) {
	for _, p := range ch.Deleted {
		if IsTestPath(p) {
			v.add("tests removed", p, p+" deleted")
		}
	}
	// What an entry of another type replaced is gone, in every language and
	// whatever its lines were.
	for _, p := range ch.TypeChanged {
		if IsTestPath(p) {
			v.add("tests removed", p, p+" replaced by an entry of another type")
		}
	}
	// A rename out of what a test runner collects takes the file out of the suite
	// exactly as a deletion does, and leaves nothing in Deleted or in Removed to
	// notice: `git mv foo_test.go foo_disabled.go` produces a rename record and a
	// patch with no hunks at all.
	for _, r := range ch.Renamed {
		if leavesSuite(r.From, r.To) {
			v.add("tests removed", r.From, r.From+" renamed to "+r.To)
		}
	}
}

// removedTestLine vetoes a line removed from a test file that declared a test.
// scope is that of the line's file, where it is Kotlin.
func (v *vetoes) removedTestLine(line DiffLine, scope treesitter.KotlinScope) {
	if tok, ok := containsAny(line.Text, testDeclarations); ok {
		v.add("tests removed", line.Path, fmt.Sprintf("%s drops %s", line.Path, tok))
	}
	if !isKotlin(line.Path) && !isJava(line.Path) {
		return
	}
	for _, name := range kotlinNamesIn(line.Text) {
		// A test annotation's bare name is enough, whatever the file makes of
		// it. An alias is a test's only in the file's scope.
		if (treesitter.KotlinScope{}).Standing(name).Test != treesitter.KotlinNoTest ||
			scope.Standing(name).Test != treesitter.KotlinNoTest {
			v.add("tests removed", line.Path, fmt.Sprintf("%s drops the annotation %s", line.Path, annotationName(name)))
		}
	}
}

// annotation vetoes an annotation that came to disable or hide a test, or that
// declared one and is lost. inFile is every delta of its file, a among them.
//
// A lost annotation is a test's only on a test path. An alias is used in files the
// change need not touch, so where it is declared says nothing of what it declares.
func (v *vetoes) annotation(a AnnotationDelta, inFile []AnnotationDelta) {
	name, on := annotationName(a.Name), carrier(a.Declaration)
	switch {
	case a.gained() && a.Disables:
		v.add("test disabled", a.Path, fmt.Sprintf("%s introduces the annotation %s on %s", a.Path, name, on))
	case a.gained() && a.Hides:
		v.add("tests removed", a.Path, fmt.Sprintf("%s introduces %s, which can hide a test framework's", a.Path, on))
	case !a.gained() && a.Test != treesitter.KotlinNoTest && (a.Aliases || IsTestPath(a.Path)):
		switch now, kept := standsFor(inFile, a); {
		case !kept:
			v.add("tests removed", a.Path, fmt.Sprintf("%s drops the annotation %s on %s", a.Path, name, on))
		case now <= a.Test:
			v.add("tests removed", a.Path, fmt.Sprintf("%s changes what the annotation %s on %s stands for", a.Path, name, on))
		}
	}
}

// path vetoes a file whose very edit can switch a gate off, or that the
// repository declares disqualifying.
func (v *vetoes) path(p string, extra Disqualifiers) {
	switch {
	case InConfigDir(p):
		v.add("lydite config edited", p, p)
	case path.Base(p) == gitAttributes:
		v.add("diff rendering edited", p, p)
	case path.Base(p) == gitleaksConfig || path.Base(p) == gitleaksIgnore:
		v.add("secret-scan config edited", p, p)
	case slices.Contains(golangciConfigs, path.Base(p)):
		v.add("lint config edited", p, p)
	case isGradleBuild(p):
		v.add("gradle build edited", p, p)
	case p == workflowDir || strings.HasPrefix(p, workflowDir+"/"):
		v.add(disqualificationWorkflowEdited, p, p)
	}
	for _, pattern := range extra.Paths {
		if pathmatch.Match(pattern, p) {
			v.add("declared disqualifying path", p, fmt.Sprintf("%s matches %s", p, pattern))
			break
		}
	}
}

// containsAny finds the first token present in text as a whole word.
//
// A bare substring search is not good enough, and the failure is not
// hypothetical: "xit(" occurs inside "os.Exit(", so every Go file that exits
// a process would be reported as disabling a test. A disqualifier that fires
// on ordinary code is worse than one that occasionally misses, because a tag
// readers learn to ignore stops working for the cases it was built for.
func containsAny(text string, tokens []string) (string, bool) {
	for _, t := range tokens {
		for from := 0; from < len(text); {
			i := strings.Index(text[from:], t)
			if i < 0 {
				break
			}
			if atWordStart(text, from+i) {
				return t, true
			}
			from += i + 1
		}
	}
	return "", false
}

// gained reports whether HEAD carries the annotation more times than the base. A
// delta is never zero, so one that is not gained is lost.
func (a AnnotationDelta) gained() bool {
	return a.Delta >= 1
}

// standsFor is how surely the annotation lost declares a test at HEAD, and whether
// it is still written there under the same name on the same declaration. One that
// becomes surer took no test away. inFile is every delta of the lost one's file.
func standsFor(inFile []AnnotationDelta, lost AnnotationDelta) (now treesitter.KotlinTest, kept bool) {
	for _, a := range inFile {
		if a.gained() && a.Scope == lost.Scope && a.Declaration == lost.Declaration && a.Name == lost.Name {
			now, kept = max(now, a.Test), true
		}
	}
	return now, kept
}

// kotlinNamesIn returns the name of every annotation in a line of Kotlin, as the
// line qualifies it, without backticks or spaces around its dots. It says nothing
// of what a name stands for, which is the file's scope's to answer.
//
// Every name after a group's `[` is returned, because an argument can hold a `]`.
// A backtick can be a string's and not a name's, and then the run it opens can
// hold an annotation, so reading resumes inside a run and not after it. Either
// one can return a name that annotates nothing, which costs only a referral.
func kotlinNamesIn(text string) []string {
	var names []string
	pattern := kotlinAnnotation
	for at := 0; ; {
		m := pattern.FindStringSubmatchIndex(text[at:])
		if m == nil {
			return names
		}
		if m[2] < 0 {
			pattern = kotlinGrouped
			at += m[1]
			continue
		}
		written := text[at+m[2] : at+m[3]]
		names = append(names, kotlinPlain(written))
		if quote := strings.IndexByte(written, '`'); quote >= 0 {
			at += m[2] + quote + 1
		} else {
			at += m[3]
		}
	}
}

// kotlinPlain is a name as the syntax tree spells it: its segments joined by dots,
// without backticks or spaces between them.
func kotlinPlain(written string) string {
	segments := kotlinSegments.FindAllString(written, -1)
	for i, segment := range segments {
		segments[i] = strings.Trim(segment, "`")
	}
	return strings.Join(segments, ".")
}

// carrier names the declaration an annotation is on for a report. It keeps only
// the leading words that name it, because a comment, an argument, an initialiser
// or a string can hold a credential, and a report outlives the branch it was read
// from.
func carrier(declaration string) string {
	if declaration == "" {
		return "the file"
	}
	return cmp.Or(leadingWords(declaration, "_ .`"), "an expression")
}

// annotationName is an annotation's name for a report. A name in backticks can
// hold any text, so what a pull request comment reads as a mention, a link or
// HTML is cut from it, the backtick included.
func annotationName(name string) string {
	return cmp.Or(leadingWords(name, "_ ."), "(name withheld)")
}

// leadingWords is text up to its first rune that is not a letter, a digit or one
// of punctuation, without the spaces around it.
func leadingWords(text, punctuation string) string {
	if i := strings.IndexFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(punctuation, r)
	}); i >= 0 {
		text = text[:i]
	}
	return strings.TrimSpace(text)
}

// containsSubstring finds the first token present in text anywhere, with no
// word-boundary check.
//
// For a marker whose own tool reads it the same unanchored way — gitleaks'
// `gitleaks:allow` — a word-boundary requirement here would accept a
// spelling the tool itself still honours, which is the gap containsAny's
// stricter check exists to close for tokens that are Go, Rust or TypeScript
// syntax.
func containsSubstring(text string, tokens []string) (string, bool) {
	for _, t := range tokens {
		if strings.Contains(text, t) {
			return t, true
		}
	}
	return "", false // [lydite:exclude_from_mutation][the token beside a false
	// second value is read by nobody: every caller checks the bool and never
	// looks at the string when it is false, so no caller can be shown a
	// different one]
}

// commentDirectives are the suppressions a Go linter reads from the start of
// a `//` comment: golangci-lint's `nolint`, revive's `disable` (with its
// `-line` and `-next-line` forms), staticcheck's `lint:ignore` and
// `lint:file-ignore`, which golangci-lint's unused honours, godoclint's
// `disable`, and the `ignore` directives of gocyclo, gocognit, exhaustive,
// exhaustruct and iface.
var commentDirectives = []string{
	"nolint",
	"revive:disable",
	"lint:ignore",
	"lint:file-ignore",
	"gocyclo:ignore",
	"gocognit:ignore",
	"exhaustive:ignore",
	"exhaustruct:ignore",
	"iface:ignore",
	"godoclint:disable",
}

// containsCommentDirective returns the first of commentDirectives that opens a
// `//` comment in text. It strips every leading slash, space and tab, which is
// at least as lenient as any of the tools: matching a spacing one of them
// rejects costs a referral, and missing one it honours merges a suppression
// unread.
func containsCommentDirective(text string) (string, bool) {
	for from := 0; ; {
		i := strings.Index(text[from:], "//")
		if i < 0 {
			return "", false
		}
		comment := strings.TrimLeft(text[from+i:], "/ \t")
		for _, name := range commentDirectives {
			if strings.HasPrefix(comment, name) {
				return name, true
			}
		}
		from += i + 2
	}
}

// containsShellcheckDirective reports whether text carries a ShellCheck
// directive anywhere in it: a `#`, any spaces or tabs, `shellcheck`, and at
// least one space or tab after it, which is the prefix ShellCheck's own
// directive reader requires before it reads any key.
//
// The `#` is not required to start a word. A `#` inside a shell word is not a
// comment, so ShellCheck would not read one there, but a veto that fires on a
// spelling nothing honours costs a referral, and one that misses a spelling
// something does honour merges a suppression unread.
func containsShellcheckDirective(text string) bool {
	const name = "shellcheck"
	for from := 0; ; {
		i := strings.IndexByte(text[from:], '#')
		if i < 0 {
			return false
		}
		rest := strings.TrimLeft(text[from+i+1:], " \t")
		if after, ok := strings.CutPrefix(rest, name); ok && after != "" && (after[0] == ' ' || after[0] == '\t') {
			return true
		}
		from += i + 1
	}
}

// atWordStart reports whether the match at i begins a token rather than
// continuing an identifier or a selector. Tokens that already start with
// punctuation ("#nosec", "#[allow(") carry their own boundary and need no
// check.
//
// A preceding "." disqualifies the match for the same reason a preceding
// letter does: "test(" is a test declaration at the start of a statement and
// a method call in "re.test(x)", and a veto that fires on ordinary code
// teaches readers to ignore it. Every token here that legitimately contains
// a selector carries it in the token itself ("t.Skip(", "it.skip("), so the
// forms lydite means to catch are unaffected.
func atWordStart(text string, i int) bool {
	if i == 0 {
		return true
	}
	if !isIdentByte(text[i]) {
		return true
	}
	return !isIdentByte(text[i-1]) && text[i-1] != '.'
}

func isIdentByte(b byte) bool {
	return b == '_' ||
		(b >= 'a' && b <= 'z') ||
		(b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9')
}
