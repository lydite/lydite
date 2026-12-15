package depdelta

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const (
	packageJSONBase = `{
  "name": "web",
  "version": "1.0.0",
  "scripts": {"test": "vitest"},
  "dependencies": {"left-pad": "^1.2.0", "react": "~18.2.0"},
  "devDependencies": {"vitest": "1.6.0"},
  "overrides": {"semver": "7.5.0"}
}`
	cargoTomlBase = `[package]
name = "probe"
version = "0.1.0"

[dependencies]
serde = "1.0.200"
tokio = { version = "~1.37.0", features = ["rt"] }
renamed = { package = "rand", version = "=1.8.5" }
local = { path = "../local" }

[target.'cfg(unix)'.dependencies]
libc = "^0.2.150"

[workspace.dependencies]
anyhow = "1.0.80"
`
	pyprojectBase = `[project]
name = "probe"
version = "0.1.0"
dependencies = ["Requests[socks]==2.32.3 ; python_version >= '3.9'", "rich~=13.7"]

[project.optional-dependencies]
dev = ["pytest==8.2.0"]

[tool.poetry.dependencies]
python = "^3.9"
Flask = "^3.0.0"
click = { version = "8.1.7", optional = true }
`
)

// declaredDelta is CompareDeclared over base and base with each pair of
// replacements applied.
func declaredDelta(m Manifest, base string, replacements ...string) (Delta, error) {
	return CompareDeclared(m, []byte(base), []byte(strings.NewReplacer(replacements...).Replace(base)))
}

// A version-only edit moves each requirement it touches, by the name its
// lockfile records, with the operator stripped.
func TestCompareDeclaredMeasuresAVersionOnlyEdit(t *testing.T) {
	for name, c := range map[string]struct {
		m            Manifest
		base         string
		replacements []string
		want         []string
	}{
		"package.json": {ManifestPackageJSON, packageJSONBase,
			[]string{`"^1.2.0"`, `"^1.3.0"`, `"1.6.0"`, `"1.6.1"`},
			[]string{"left-pad 1.2.0 -> 1.3.0", "vitest 1.6.0 -> 1.6.1"}},
		"Cargo.toml": {ManifestCargoToml, cargoTomlBase,
			[]string{`"1.0.200"`, `"^1.0.201"`, `"=1.8.5"`, `"=1.8.6"`, `"~1.37.0"`, `"~1.37.1"`, `"1.0.80"`, `"1.0.81"`},
			[]string{"anyhow 1.0.80 -> 1.0.81", "rand 1.8.5 -> 1.8.6", "serde 1.0.200 -> 1.0.201", "tokio 1.37.0 -> 1.37.1"}},
		"pyproject.toml": {ManifestPyproject, pyprojectBase,
			[]string{"==2.32.3", "==2.32.4", "^3.0.0", "^3.0.3", `"8.1.7"`, `"8.1.8"`},
			[]string{"click 8.1.7 -> 8.1.8", "flask 3.0.0 -> 3.0.3", "requests 2.32.3 -> 2.32.4"}},
		"reformatted": {ManifestPackageJSON, packageJSONBase,
			[]string{"\n  ", " "}, nil},
	} {
		d, err := declaredDelta(c.m, c.base, c.replacements...)
		if err != nil {
			t.Errorf("%s: CompareDeclared: %v", name, err)
			continue
		}
		if got := changed(d); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: changed = %v, want %v", name, got, c.want)
		}
		if len(d.Added) > 0 || len(d.Removed) > 0 {
			t.Errorf("%s: delta = %+v, want no additions or removals", name, d)
		}
	}
}

// Anything but a single-comparator version moving up within one operator is
// not version-only: a widening, a downgrade, a loose or compound requirement,
// an operator change, and any other edit to the file.
func TestCompareDeclaredRefusesAnythingButAVersionOnlyEdit(t *testing.T) {
	for name, c := range map[string]struct {
		m            Manifest
		base         string
		replacements []string
		want         string
	}{
		"npm widening":          {ManifestPackageJSON, packageJSONBase, []string{`"^1.2.0"`, `">=1.2.1"`}, "not one comparator"},
		"npm downgrade":         {ManifestPackageJSON, packageJSONBase, []string{`"~18.2.0"`, `"~18.1.0"`}, "moves down"},
		"npm operator":          {ManifestPackageJSON, packageJSONBase, []string{`"~18.2.0"`, `"^18.2.1"`}, "different operator"},
		"npm compound":          {ManifestPackageJSON, packageJSONBase, []string{`"^1.2.0"`, `"^1.2.0 || ^2.0.0"`}, "not one comparator"},
		"npm wildcard":          {ManifestPackageJSON, packageJSONBase, []string{`"^1.2.0"`, `"1.x"`}, "not one comparator"},
		"npm tag":               {ManifestPackageJSON, packageJSONBase, []string{`"^1.2.0"`, `"latest"`}, "not one comparator"},
		"npm workspace":         {ManifestPackageJSON, packageJSONBase, []string{`"^1.2.0"`, `"workspace:^1.2.1"`}, "not one comparator"},
		"npm script":            {ManifestPackageJSON, packageJSONBase, []string{`"vitest"}`, `"vitest run"}`}, "changes more"},
		"npm new key":           {ManifestPackageJSON, packageJSONBase, []string{`"name": "web",`, `"name": "web", "private": true,`}, "changes more"},
		"npm own version":       {ManifestPackageJSON, packageJSONBase, []string{`"version": "1.0.0"`, `"version": "1.0.1"`}, "changes more"},
		"npm added dependency":  {ManifestPackageJSON, packageJSONBase, []string{`"react"`, `"lodash": "^4.0.0", "react"`}, "changes more"},
		"npm moved table":       {ManifestPackageJSON, packageJSONBase, []string{`"devDependencies"`, `"peerDependencies"`}, "changes more"},
		"npm override":          {ManifestPackageJSON, packageJSONBase, []string{`"7.5.0"`, `"7.5.1"`}, "changes more"},
		"cargo widening":        {ManifestCargoToml, cargoTomlBase, []string{`"1.0.200"`, `">=1.0.201"`}, "not one comparator"},
		"cargo comma set":       {ManifestCargoToml, cargoTomlBase, []string{`"1.0.200"`, `"1.0.201, <2"`}, "not one comparator"},
		"cargo downgrade":       {ManifestCargoToml, cargoTomlBase, []string{`"^0.2.150"`, `"^0.2.149"`}, "moves down"},
		"cargo feature":         {ManifestCargoToml, cargoTomlBase, []string{`["rt"]`, `["rt", "net"]`}, "changes more"},
		"cargo git":             {ManifestCargoToml, cargoTomlBase, []string{`path = "../local"`, `git = "https://example.com/local"`}, "changes more"},
		"cargo own version":     {ManifestCargoToml, cargoTomlBase, []string{`version = "0.1.0"`, `version = "0.2.0"`}, "changes more"},
		"pip widening":          {ManifestPyproject, pyprojectBase, []string{"==8.2.0", ">=8.2.1"}, "not one comparator"},
		"pip compound":          {ManifestPyproject, pyprojectBase, []string{"~=13.7", "~=13.8,<14"}, "not one comparator"},
		"pip pep440":            {ManifestPyproject, pyprojectBase, []string{"==8.2.0", "==8.2.1rc1"}, "not one comparator"},
		"pip marker":            {ManifestPyproject, pyprojectBase, []string{"'3.9'", "'3.10'"}, "changes more"},
		"pip extras":            {ManifestPyproject, pyprojectBase, []string{"[socks]", "[socks,security]"}, "changes more"},
		"pip downgrade":         {ManifestPyproject, pyprojectBase, []string{"^3.0.0", "^2.9.0"}, "moves down"},
		"poetry python":         {ManifestPyproject, pyprojectBase, []string{`"^3.9"`, `"^3.10"`}, "changes more"},
		"pip added requirement": {ManifestPyproject, pyprojectBase, []string{`"rich~=13.7"`, `"rich~=13.7", "httpx==0.27.0"`}, "changes more"},
		"pip unparseable":       {ManifestPyproject, pyprojectBase, []string{"[project]", "[project"}, "at HEAD"},
	} {
		d, err := declaredDelta(c.m, c.base, c.replacements...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: CompareDeclared = %v, %v, want an error containing %q", name, changed(d), err, c.want)
		}
	}
}

// A requirement admits the versions its ecosystem's operator spans, and no
// prerelease or unreadable version under a range.
func TestRequirementAdmitsTheVersionsItsOperatorSpans(t *testing.T) {
	for _, c := range []struct {
		op, req, version string
		want             bool
	}{
		{"^", "1.3.0", "1.3.0", true},
		{"^", "1.3.0", "1.9.4", true},
		{"^", "1.3.0", "1.2.1", false},
		{"^", "1.3.0", "2.0.0", false},
		{"^", "0.2.3", "0.2.9", true},
		{"^", "0.2.3", "0.3.0", false},
		{"^", "0.0.3", "0.0.4", false},
		{"^", "0.0", "0.0.9", true},
		{"^", "0.0", "0.1.0", false},
		{"^", "1.3.0", "1.4.0-rc.1", false},
		{"~", "1.2.1", "1.2.9", true},
		{"~", "1.2.1", "1.3.0", false},
		{"~", "1", "1.9.0", true},
		{"~", "1", "2.0.0", false},
		{"~=", "1.2.1", "1.2.9", true},
		{"~=", "1.2.1", "1.3.0", false},
		{"~=", "1.2", "1.9.0", true},
		{"~=", "1.2", "2.0.0", false},
		{"~=", "1", "1.0.0", false},
		{"=", "1.2.1", "1.2.1", true},
		{"=", "1.2.1", "1.2.2", false},
		{"==", "1.2", "1.2.0", true},
		{"==", "1.2", "1.2.1", false},
		{"", "1.2.1", "1.2.1", true},
		{"^", "1.3.0", "1.3.0.post1", false},
		{">=", "1.3.0", "1.4.0", false},
	} {
		if got := (Requirement{Operator: c.op, Version: c.req}).Admits(c.version); got != c.want {
			t.Errorf("%s%s admits %s = %v, want %v", c.op, c.req, c.version, got, c.want)
		}
	}
}

// A requirement spelled differently over the same version is not a move down.
func TestCompareDeclaredAcceptsAnUnmovedVersionSpelledAnotherWay(t *testing.T) {
	d, err := declaredDelta(ManifestPackageJSON, `{"dependencies": {"a": "^1.2"}}`, "^1.2", "^1.2.0")
	if err != nil {
		t.Fatalf("CompareDeclared: %v", err)
	}
	if len(d.Changed) != 1 {
		t.Errorf("changed = %+v, want the one respelled requirement", d.Changed)
	}
}

// A number outside a dependency table keeps every digit, so editing one that a
// float64 could not tell apart is still an edit to something else.
func TestCompareDeclaredReadsNumbersExactly(t *testing.T) {
	d, err := declaredDelta(ManifestPackageJSON, `{"x": 9007199254740993, "dependencies": {"a": "1.0.0"}}`, "9007199254740993", "9007199254740992")
	if err == nil {
		t.Errorf("delta = %+v, want an edit to a number refused", d)
	}
}

// Two spellings of one package name are one dependency declared twice.
func TestCompareDeclaredRefusesAPoetryNameDeclaredTwice(t *testing.T) {
	const base = "[tool.poetry.dependencies]\nFlask = \"^3.0.0\"\nflask = \"^3.0.0\"\nclick = \"8.1.7\"\n"
	if d, err := declaredDelta(ManifestPyproject, base, "8.1.7", "8.1.8"); err == nil || !strings.Contains(err.Error(), "declares flask twice") {
		t.Errorf("delta = %+v, want a name declared twice refused", d)
	}
}

// A requirement's extras are a set: reordering them is no change of identity.
func TestCompareDeclaredReadsExtrasAsASet(t *testing.T) {
	const base = "[project]\nname = \"p\"\ndependencies = [\"a[x,y]==1.0.0\"]\n"
	head := strings.NewReplacer("[x,y]", "[y,x]", "1.0.0", "1.0.1").Replace(base)
	d, err := CompareDeclared(ManifestPyproject, []byte(base), []byte(head))
	if err != nil || len(d.Changed) != 1 {
		t.Errorf("delta = %+v, err = %v, want the version move over reordered extras", d, err)
	}
}

// A requirement no comparator reads names no operator and no version.
func TestRequirementRuleReadRefusalNamesNothing(t *testing.T) {
	if op, v, err := npmRule.read("not a version"); err == nil || op != "" || v != "" {
		t.Errorf("read = %q, %q, %v, want nothing and an error", op, v, err)
	}
}

func TestSortedUniqueSortsAndDeduplicates(t *testing.T) {
	if got := sortedUnique([]string{"b", "a", "b", "c", "a"}); fmt.Sprint(got) != "[a b c]" {
		t.Errorf("sortedUnique = %v, want [a b c]", got)
	}
}

// A manifest whose content cannot be read, or that declares one requirement
// twice, is refused whole.
func TestCompareDeclaredRefusesAnUnreadableManifest(t *testing.T) {
	for name, c := range map[string]struct {
		m       Manifest
		content string
	}{
		"invalid json":        {ManifestPackageJSON, `{`},
		"content after json":  {ManifestPackageJSON, `{} {}`},
		"json array":          {ManifestPackageJSON, `[]`},
		"invalid toml":        {ManifestCargoToml, `= =`},
		"duplicated pep 508":  {ManifestPyproject, "[project]\ndependencies = [\"a==1.0.0\", \"A==1.0.1\"]\n"},
		"duplicated in a map": {ManifestPyproject, "[tool.poetry.dependencies]\nFlask = {version = \"^3.0.0\"}\nflask = {version = \"^3.0.0\"}\n"},
		"no such manifest":    {ManifestNone, `x`},
	} {
		if d, err := CompareDeclared(c.m, []byte(c.content), []byte(c.content)); err == nil {
			t.Errorf("%s: delta = %+v, want the manifest refused", name, d)
		}
	}
}

// Every table a manifest holds requirements in is read, and an entry that is
// not a plain requirement is left as written.
func TestCompareDeclaredReadsEveryTable(t *testing.T) {
	const base = `[project]
name = "p"
dependencies = ["a==1.0.0", "b @ https://example.com/b.whl", "c (==1.0.0)", 3]

[dependency-groups]
dev = ["d==1.0.0"]

[tool.poetry.group.test.dependencies]
e = "^1.0.0"
f = {path = "../f"}
`
	d, err := declaredDelta(ManifestPyproject, base, "a==1.0.0", "a==1.0.1", "c (==1.0.0)", "c (==1.0.1)", "d==1.0.0", "d==1.0.1", `e = "^1.0.0"`, `e = "^1.0.1"`)
	if err != nil {
		t.Fatalf("CompareDeclared: %v", err)
	}
	var names []string
	for _, c := range d.Changed {
		names = append(names, c.Name)
	}
	if fmt.Sprint(names) != "[a c d e]" {
		t.Errorf("changed = %v, want [a c d e]", names)
	}
}

// A requirement moving in two tables is two requirements of one package.
func TestCompareDeclaredSortsAPackageDeclaredInTwoTables(t *testing.T) {
	const base = `{"dependencies": {"a": "1.0.0"}, "devDependencies": {"a": "1.1.0"}}`
	d, err := declaredDelta(ManifestPackageJSON, base, `"1.0.0"`, `"1.0.1"`, `"1.1.0"`, `"1.1.1"`)
	if err != nil || len(d.Changed) != 1 || len(d.Changed[0].Requirements) != 2 {
		t.Errorf("delta = %+v, err = %v, want one package moved by two requirements", d, err)
	}
}

// The requirements of a package declared in several tables are listed in
// order whatever order the tables are visited in.
func TestCompareDeclaredListsRequirementsInOrder(t *testing.T) {
	const base = `{"dependencies": {"a": "1.2.0"}, "devDependencies": {"a": "1.1.0"}, "optionalDependencies": {"a": "1.0.0"}}`
	for range 60 {
		d, err := declaredDelta(ManifestPackageJSON, base, `"1.2.0"`, `"1.2.1"`, `"1.1.0"`, `"1.1.1"`, `"1.0.0"`, `"1.0.1"`)
		if err != nil || len(d.Changed) != 1 || !slices.IsSortedFunc(d.Changed[0].Requirements, func(a, b Requirement) int {
			return strings.Compare(a.Operator+" "+a.Version, b.Operator+" "+b.Version)
		}) {
			t.Fatalf("delta = %+v, err = %v, want requirements in order", d, err)
		}
	}
}

// A requirement string this cannot place answers nothing.
func TestPep508RefusalsAnswerNothing(t *testing.T) {
	for _, in := range []string{"flask @ https://example.test/flask.whl", "!!!"} {
		if id, name, spec, ok := pep508(in); ok || id != "" || name != "" || spec != "" {
			t.Errorf("pep508(%q) = %q, %q, %q, %v, want nothing", in, id, name, spec, ok)
		}
	}
}

// A requirement one side cannot read is refused whichever side it is on.
func TestCompareDeclaredRefusesAnUnreadableRequirement(t *testing.T) {
	const pkg = `{"dependencies": {"a": "1.0.0"}}`
	for name, sides := range map[string][2]string{
		"base": {`{"dependencies": {"a": "latest"}}`, pkg},
		"head": {pkg, `{"dependencies": {"a": "latest"}}`},
	} {
		if d, err := CompareDeclared(ManifestPackageJSON, []byte(sides[0]), []byte(sides[1])); err == nil {
			t.Errorf("%s: delta = %+v, want the requirement refused", name, d)
		}
	}
}

// An unreadable requirement or installed version admits nothing, and a
// prerelease bound is read at its numbers.
func TestRequirementAdmitsRefusesWhatItCannotRead(t *testing.T) {
	if (Requirement{Operator: "^", Version: "latest"}).Admits("1.0.0") {
		t.Error("an unreadable requirement admitted a version")
	}
	if !(Requirement{Operator: "^", Version: "1.2.3-beta.1"}).Admits("1.5.0") {
		t.Error("a prerelease bound did not admit the release above it")
	}
}
