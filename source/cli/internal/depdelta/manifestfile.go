package depdelta

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"golang.org/x/mod/semver"
)

// placeholder stands in for a dependency's requirement in a parsed manifest,
// so two sides compare equal exactly when nothing but requirements differs.
const placeholder = "\x00requirement"

// requirementRule is how one ecosystem spells a single-comparator requirement:
// the operators it may carry, longest first, and the operator a bare version
// means.
type requirementRule struct {
	operators []string
	bare      string
	// pep440 refuses a version carrying `-`, `+` or `_`, which x/mod/semver
	// would read as a prerelease or a build suffix PEP 440 does not mean.
	pep440 bool
}

var (
	npmRule    = requirementRule{operators: []string{"=", "^", "~", ""}}
	cargoRule  = requirementRule{operators: []string{"=", "^", "~", ""}, bare: "^"}
	pep508Rule = requirementRule{operators: []string{"==", "~="}, pep440: true}
	poetryRule = requirementRule{operators: []string{"==", "~=", "^", "~", "=", ""}, pep440: true}
)

// Requirement is one comparator a declaring manifest states: its operator,
// with a bare version already read as the operator its ecosystem gives one,
// and the version it is over.
type Requirement struct {
	Operator string
	Version  string
}

// Admits reports whether the requirement accepts version, and false for a
// version or a requirement it cannot read.
//
// It errs towards refusing. An exact requirement admits its own version alone,
// so a partial `=1.2` admits 1.2.0 and nothing else: PEP 440's reading, and a
// subset of npm's and cargo's. A range admits no prerelease at all, since none
// is read here by its ecosystem's own prerelease rule.
func (r Requirement) Admits(version string) bool {
	v, ok := canonical(version)
	if !ok {
		return false
	}
	low, ok := canonical(r.Version)
	if !ok {
		return false
	}
	switch r.Operator {
	case "", "=", "==":
		return semver.Compare(v, low) == 0
	}
	if semver.Prerelease(v) != "" || semver.Compare(v, low) < 0 {
		return false
	}
	// Which positions the requirement names decides its upper bound: `~1`
	// spans a major where `~1.2` spans a minor.
	core := strings.TrimPrefix(low, "v")
	if i := strings.IndexAny(core, "-+"); i >= 0 { // [lydite:exclude_from_mutation][canonical never yields a leading - or +, so the index is never 0]
		core = core[:i]
	}
	parts := strings.Split(core, ".")
	given := len(parts)
	var at [3]int
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil {
			return false
		}
		at[i] = n
	}
	var bump int
	switch r.Operator {
	case "^":
		switch {
		case at[0] > 0 || given == 1:
			bump = 0
		case at[1] > 0 || given == 2:
			bump = 1
		default:
			bump = 2
		}
	case "~":
		bump = min(given-1, 1)
	case "~=":
		if given == 1 {
			return false
		}
		bump = given - 2
	default:
		return false
	}
	upper := at
	upper[bump]++
	for i := bump + 1; i < len(upper); i++ {
		upper[i] = 0
	}
	return semver.Compare(v, fmt.Sprintf("v%d.%d.%d", upper[0], upper[1], upper[2])) < 0
}

// declaration is one dependency a manifest declares: the package as its
// lockfile spells it, the requirement text, and the rule that text is read by.
type declaration struct {
	name, spec string
	rule       requirementRule
}

// declared is a parsed manifest with every requirement replaced by the
// placeholder, and the requirements it held keyed by where each one sat.
type declared struct {
	tree any
	at   map[string]declaration
}

func (d *declared) add(position, name, spec string, rule requirementRule) error {
	if _, ok := d.at[position]; ok {
		return fmt.Errorf("declares %s twice", name)
	}
	d.at[position] = declaration{name: name, spec: spec, rule: rule}
	return nil
}

// CompareDeclared is what a change did to the requirements a `package.json`,
// `Cargo.toml` or `pyproject.toml` declares, and an error naming why the edit
// is not version-only when it is not.
//
// An edit is version-only when the two sides differ in nothing but the
// requirement of dependencies both declare, in the same table, and every
// requirement that moved is one comparator keeping its operator — exact, `^`
// or `~`, or Python's `==` and `~=` — over a version x/mod/semver reads, which
// did not go down. Anything else that changed, a script, a key, the package's
// own version, an added or removed dependency, is not a version-only edit,
// and neither is a move to or from a compound or loose requirement: a range
// widening reads as a version moving a little while admitting releases nobody
// named.
//
// The parse is the file format's own, never its lines, so a reformatting that
// changes no value is no edit at all. Changed lists every moved dependency
// once, by the name its ecosystem's lockfile records it under, with the
// versions it moved between; Added and Removed are always empty.
func CompareDeclared(m Manifest, base, head []byte) (Delta, error) {
	b, err := declare(m, base)
	if err != nil {
		return Delta{}, fmt.Errorf("at the base: %w", err)
	}
	h, err := declare(m, head)
	if err != nil {
		return Delta{}, fmt.Errorf("at HEAD: %w", err)
	}
	if !reflect.DeepEqual(b.tree, h.tree) {
		return Delta{}, errors.New("changes more than the versions of dependencies it already declares")
	}
	moved := map[string][2][]string{}
	requirements := map[string][]Requirement{}
	for position, bd := range b.at {
		hd, ok := h.at[position]
		if !ok || hd.name != bd.name {
			return Delta{}, fmt.Errorf("does not declare %s at both sides", bd.name)
		}
		if bd.spec == hd.spec {
			continue
		}
		bop, bv, err := bd.rule.read(bd.spec)
		if err != nil {
			return Delta{}, fmt.Errorf("%s: %w", bd.name, err)
		}
		hop, hv, err := hd.rule.read(hd.spec)
		if err != nil {
			return Delta{}, fmt.Errorf("%s: %w", hd.name, err)
		}
		if bop != hop {
			return Delta{}, fmt.Errorf("%s: requirement %q becomes %q, a different operator", bd.name, bd.spec, hd.spec)
		}
		if semver.Compare(mustCanonical(hv), mustCanonical(bv)) < 0 {
			return Delta{}, fmt.Errorf("%s: moves down from %s to %s", bd.name, bv, hv)
		}
		pair := moved[bd.name]
		moved[bd.name] = [2][]string{append(pair[0], bv), append(pair[1], hv)}
		requirements[bd.name] = append(requirements[bd.name], Requirement{Operator: hop, Version: hv})
	}
	var d Delta
	for name, pair := range moved {
		rs := requirements[name]
		slices.SortFunc(rs, func(a, b Requirement) int {
			return strings.Compare(a.Operator+" "+a.Version, b.Operator+" "+b.Version)
		})
		d.Changed = append(d.Changed, Change{Name: name, Base: sortedUnique(pair[0]), Head: sortedUnique(pair[1]), Requirements: slices.Compact(rs)})
	}
	slices.SortFunc(d.Changed, func(a, b Change) int { return strings.Compare(a.Name, b.Name) })
	return d, nil
}

// read is a requirement's operator and version, and an error for any
// requirement that is not one comparator over a version semver reads.
func (r requirementRule) read(spec string) (string, string, error) {
	s := strings.TrimSpace(spec)
	for _, op := range r.operators {
		if !strings.HasPrefix(s, op) {
			continue
		}
		version := strings.TrimSpace(s[len(op):])
		if _, ok := canonical(version); !ok || (r.pep440 && strings.ContainsAny(version, "-+_")) {
			break
		}
		if op == "" {
			op = r.bare
		}
		return op, version, nil
	}
	return "", "", fmt.Errorf("requirement %q is not one comparator over a version lydite can compare", spec)
}

// mustCanonical is a version read has already accepted, as semver spells it.
func mustCanonical(version string) string {
	v, _ := canonical(version)
	return v
}

func sortedUnique(vs []string) []string {
	out := slices.Clone(vs)
	slices.Sort(out)
	return slices.Compact(out)
}

// declare parses one side of a manifest and replaces every requirement in its
// dependency tables with the placeholder.
func declare(m Manifest, content []byte) (declared, error) {
	d := declared{at: map[string]declaration{}}
	switch m {
	case ManifestPackageJSON:
		dec := json.NewDecoder(bytes.NewReader(content))
		dec.UseNumber()
		if err := dec.Decode(&d.tree); err != nil {
			return declared{}, err
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return declared{}, errors.New("carries content after its JSON value")
		}
		root, ok := d.tree.(map[string]any)
		if !ok {
			return declared{}, errors.New("is not a JSON object")
		}
		return d, d.packageJSON(root)
	case ManifestCargoToml, ManifestPyproject:
		var root map[string]any
		if _, err := toml.Decode(string(content), &root); err != nil {
			return declared{}, err
		}
		d.tree = root
		if m == ManifestCargoToml {
			return d, d.cargoToml(root)
		}
		return d, d.pyproject(root)
	}
	return declared{}, fmt.Errorf("%s declares no dependencies CompareDeclared reads", m)
}

// npmTables is every package.json table whose values are requirements.
// `overrides` and `resolutions` are not among them: an edit there is an edit
// to something other than a declared dependency's requirement.
var npmTables = []string{"dependencies", "devDependencies", "peerDependencies", "optionalDependencies"}

func (d *declared) packageJSON(root map[string]any) error {
	for _, table := range npmTables {
		deps, _ := root[table].(map[string]any)
		for name, v := range deps {
			if spec, ok := v.(string); ok {
				if err := d.add(table+"\x00"+name, name, spec, npmRule); err != nil {
					return err
				}
				deps[name] = placeholder
			}
		}
	}
	return nil
}

// cargoTables is every table name a Cargo.toml declares dependencies under,
// the underscore spellings cargo still accepts included.
var cargoTables = []string{"dependencies", "dev-dependencies", "dev_dependencies", "build-dependencies", "build_dependencies"}

func (d *declared) cargoToml(root map[string]any) error {
	scopes := map[string]map[string]any{"": root}
	if ws, ok := root["workspace"].(map[string]any); ok {
		if deps, ok := ws["dependencies"].(map[string]any); ok {
			if err := d.cargoDependencies("workspace.dependencies", deps); err != nil {
				return err
			}
		}
	}
	if targets, ok := root["target"].(map[string]any); ok {
		for cfg, t := range targets {
			if scope, ok := t.(map[string]any); ok {
				scopes["target\x00"+cfg+"\x00"] = scope
			}
		}
	}
	for prefix, scope := range scopes {
		for _, table := range cargoTables {
			if deps, ok := scope[table].(map[string]any); ok {
				if err := d.cargoDependencies(prefix+table, deps); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// cargoDependencies replaces each entry's requirement: the string itself, or
// the `version` key of its table, whose `package` key renames the crate the
// lockfile records.
func (d *declared) cargoDependencies(table string, deps map[string]any) error {
	for key, v := range deps {
		switch entry := v.(type) {
		case string:
			if err := d.add(table+"\x00"+key, key, entry, cargoRule); err != nil {
				return err
			}
			deps[key] = placeholder
		case map[string]any:
			spec, ok := entry["version"].(string)
			if !ok {
				continue
			}
			name := key
			if p, ok := entry["package"].(string); ok {
				name = p
			}
			if err := d.add(table+"\x00"+key, name, spec, cargoRule); err != nil {
				return err
			}
			entry["version"] = placeholder
		}
	}
	return nil
}

func (d *declared) pyproject(root map[string]any) error {
	lists := map[string]any{}
	if project, ok := root["project"].(map[string]any); ok {
		lists["project.dependencies"] = project["dependencies"]
		if optional, ok := project["optional-dependencies"].(map[string]any); ok {
			for extra, l := range optional {
				lists["project.optional-dependencies\x00"+extra] = l
			}
		}
	}
	if groups, ok := root["dependency-groups"].(map[string]any); ok {
		for group, l := range groups {
			lists["dependency-groups\x00"+group] = l
		}
	}
	for table, l := range lists {
		if list, ok := l.([]any); ok {
			if err := d.pep508List(table, list); err != nil {
				return err
			}
		}
	}

	tool, _ := root["tool"].(map[string]any)
	poetry, _ := tool["poetry"].(map[string]any)
	tables := map[string]any{
		"tool.poetry.dependencies":     poetry["dependencies"],
		"tool.poetry.dev-dependencies": poetry["dev-dependencies"],
	}
	if groups, ok := poetry["group"].(map[string]any); ok {
		for group, g := range groups {
			if g, ok := g.(map[string]any); ok {
				tables["tool.poetry.group\x00"+group] = g["dependencies"]
			}
		}
	}
	for table, t := range tables {
		if deps, ok := t.(map[string]any); ok {
			if err := d.poetryDependencies(table, deps); err != nil {
				return err
			}
		}
	}
	return nil
}

// pep508List replaces each PEP 508 string with the placeholder and its
// identity — the normalised name, extras and marker — so a requirement moving
// its extras or its marker is a different requirement, not a moved version.
// A string that is not a plain requirement, a URL requirement among them, is
// left as written.
func (d *declared) pep508List(table string, list []any) error {
	for i, v := range list {
		s, ok := v.(string)
		if !ok {
			continue
		}
		identity, name, spec, ok := pep508(s)
		if !ok {
			continue
		}
		if err := d.add(table+"\x00"+identity, name, spec, pep508Rule); err != nil {
			return err
		}
		list[i] = placeholder + identity
	}
	return nil
}

// poetryDependencies replaces each entry's requirement: the string itself, or
// the `version` key of its table. `python` is the interpreter, not a package,
// and stays as written.
func (d *declared) poetryDependencies(table string, deps map[string]any) error {
	for key, v := range deps {
		if strings.EqualFold(key, "python") {
			continue
		}
		name := pythonName(key)
		switch entry := v.(type) {
		case string:
			if err := d.add(table+"\x00"+name, name, entry, poetryRule); err != nil {
				return err
			}
			deps[key] = placeholder
		case map[string]any:
			spec, ok := entry["version"].(string)
			if !ok {
				continue
			}
			if err := d.add(table+"\x00"+name, name, spec, poetryRule); err != nil {
				return err
			}
			entry["version"] = placeholder
		}
	}
	return nil
}

var (
	pep508Requirement = regexp.MustCompile(`^\s*([A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?)\s*(?:\[([^\]]*)\])?\s*(.*?)\s*$`)
	pythonSeparators  = regexp.MustCompile(`[-_.]+`)
)

// pep508 splits a requirement string into its identity, its PEP 503 name and
// its version specifier, and is false for one carrying a URL.
func pep508(s string) (identity, name, spec string, ok bool) {
	req, marker, _ := strings.Cut(s, ";")
	m := pep508Requirement.FindStringSubmatch(req)
	if m == nil || strings.Contains(m[3], "@") {
		return "", "", "", false
	}
	name = pythonName(m[1])
	var extras []string
	for _, e := range strings.Split(m[2], ",") {
		if e = strings.TrimSpace(e); e != "" {
			extras = append(extras, pythonName(e))
		}
	}
	slices.Sort(extras)
	spec = m[3]
	if strings.HasPrefix(spec, "(") && strings.HasSuffix(spec, ")") {
		spec = strings.TrimSpace(spec[1 : len(spec)-1])
	}
	identity = name + "[" + strings.Join(extras, ",") + "];" + strings.Join(strings.Fields(marker), " ")
	return identity, name, spec, true
}

// pythonName is a package name as PEP 503 compares it, the spelling the
// Python lockfile readers record.
func pythonName(name string) string {
	return pythonSeparators.ReplaceAllString(strings.ToLower(name), "-")
}
