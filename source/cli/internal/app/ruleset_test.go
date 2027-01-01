package app

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/ruleset"
)

// dependabotFile is this repository's Dependabot configuration, four levels up
// from this package: the module is at source/cli/.
const dependabotFile = "../../../../.github/dependabot.yml"

// notRulesetInputs names the Dependabot directories whose pins no measurement
// runs, each with the reason it stays out of the ruleset identity.
var notRulesetInputs = map[string]string{
	"/source/cli/internal/selfupdate/minisign-pin": "installs the tool toleo-ship.yml signs checksums with; it never runs during a scan, test or mutation",
}

func TestRulesetPinsCoverEveryDependabotDirectory(t *testing.T) {
	data, err := os.ReadFile(dependabotFile)
	if err != nil {
		t.Fatalf("reading %s: %v", dependabotFile, err)
	}
	var doc struct {
		Updates []struct {
			Directory string `yaml:"directory"`
		} `yaml:"updates"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("parsing %s: %v", dependabotFile, err)
	}
	pins := rulesetPins()
	checked := 0
	watched := map[string]bool{}
	for _, u := range doc.Updates {
		watched[u.Directory] = true
		if !strings.HasPrefix(u.Directory, "/source/cli/internal/") {
			continue
		}
		checked++
		dir := strings.TrimPrefix(u.Directory, "/") + "/"
		found := false
		for k := range pins {
			if strings.HasPrefix(k, dir) {
				found = true
				break
			}
		}
		if _, exempt := notRulesetInputs[u.Directory]; exempt {
			if found {
				t.Errorf("%s is exempt as not a ruleset input, yet a rulesetPins() key names it; drop the exemption", u.Directory)
			}
			continue
		}
		if !found {
			t.Errorf("Dependabot bumps %s, and no rulesetPins() key names it: a bump there would leave the ruleset identity unmoved", u.Directory)
		}
	}
	if checked == 0 {
		t.Fatalf("%s names no directory under /source/cli/internal/; the test is reading the wrong file", dependabotFile)
	}
	for dir := range notRulesetInputs {
		if !watched[dir] {
			t.Errorf("%s is exempt as not a ruleset input, yet %s does not name it; drop the exemption", dir, dependabotFile)
		}
	}
}

func TestRulesetPinsAreNonEmpty(t *testing.T) {
	for k, v := range rulesetPins() {
		if v == "" {
			t.Errorf("pin %s carries no value", k)
		}
	}
}

// sensitivityFile is a declaration with one component, so every field of a
// component is reachable by the walk.
func sensitivityFile() component.File {
	return component.File{Components: []component.Component{{Name: "cli", Dir: "source/cli"}}}
}

// leafPaths answers a field path for every exported leaf under v: a scalar, a
// slice, a map, or a pointer. Structs are walked into, and a slice of structs
// through its first element.
func leafPaths(t reflect.Type, v reflect.Value, prefix []int) [][]int {
	var out [][]int
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		path := append(append([]int(nil), prefix...), i)
		fv := v.Field(i)
		switch {
		case f.Type.Kind() == reflect.Struct:
			out = append(out, leafPaths(f.Type, fv, path)...)
		case f.Type.Kind() == reflect.Slice && f.Type.Elem().Kind() == reflect.Struct && fv.Len() > 0:
			out = append(out, leafPaths(f.Type.Elem(), fv.Index(0), append(path, -1))...)
		default:
			out = append(out, path)
		}
	}
	return out
}

// fieldAt follows a path from leafPaths; -1 steps into a slice's first element.
func fieldAt(v reflect.Value, path []int) (reflect.Value, string) {
	var names []string
	for _, i := range path {
		if i == -1 {
			v = v.Index(0)
			names = append(names, "[0]")
			continue
		}
		names = append(names, v.Type().Field(i).Name)
		v = v.Field(i)
	}
	return v, strings.Join(names, ".")
}

// perturb sets v to a value it does not already hold.
func perturb(t *testing.T, name string, v reflect.Value) {
	t.Helper()
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(!v.Bool())
	case reflect.String:
		v.SetString(v.String() + "-perturbed")
	case reflect.Float32, reflect.Float64:
		v.SetFloat(v.Float() + 1.5)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(v.Int() + 1)
	case reflect.Struct:
		for i := range v.NumField() {
			perturb(t, name+"."+v.Type().Field(i).Name, v.Field(i))
		}
	case reflect.Slice:
		elem := reflect.New(v.Type().Elem()).Elem()
		perturb(t, name+"[]", elem)
		v.Set(reflect.Append(v, elem))
	case reflect.Map:
		if v.IsNil() {
			v.Set(reflect.MakeMap(v.Type()))
		}
		key := reflect.New(v.Type().Key()).Elem()
		perturb(t, name+" key", key)
		val := reflect.New(v.Type().Elem()).Elem()
		perturb(t, name+" value", val)
		v.SetMapIndex(key, val)
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		} else {
			v.Set(reflect.Zero(v.Type()))
		}
	default:
		t.Fatalf("%s: no way to perturb a %s; teach perturb this kind", name, v.Kind())
	}
}

func TestRulesetDigestMovesWithEveryConfigAndComponentField(t *testing.T) {
	pins := rulesetPins()
	digest := func(cfg config.Config, file component.File) string {
		t.Helper()
		d, err := ruleset.Digest(cfg, file, pins)
		if err != nil {
			t.Fatalf("Digest: %v", err)
		}
		return d
	}
	want := digest(config.Default(), sensitivityFile())

	cfgType := reflect.TypeFor[config.Config]()
	base := config.Default()
	for _, path := range leafPaths(cfgType, reflect.ValueOf(base), nil) {
		cfg := config.Default()
		field, name := fieldAt(reflect.ValueOf(&cfg).Elem(), path)
		perturb(t, name, field)
		if digest(cfg, sensitivityFile()) == want {
			t.Errorf("config.Config.%s changed and the digest did not", name)
		}
	}

	fileType := reflect.TypeFor[component.File]()
	baseFile := sensitivityFile()
	walked := map[string]bool{}
	for _, path := range leafPaths(fileType, reflect.ValueOf(baseFile), nil) {
		file := sensitivityFile()
		field, name := fieldAt(reflect.ValueOf(&file).Elem(), path)
		walked[name] = true
		perturb(t, name, field)
		if digest(config.Default(), file) == want {
			t.Errorf("component.File.%s changed and the digest did not", name)
		}
	}
	for _, name := range []string{"Components.[0].Env", "Components.[0].Compose.Wait", "Components.[0].APISurface", "Excludes"} {
		if !walked[name] {
			t.Errorf("the walk never reached component.File.%s", name)
		}
	}
}

// rulesetTree writes a scan root holding the given config and components
// files; an empty string leaves that file out.
func rulesetTree(t *testing.T, cfg, components string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, config.Dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if body == "" {
			return
		}
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(config.FileName, cfg)
	write(component.FileName, components)
	return root
}

const (
	treeConfig     = "coverage:\n  floor: 50\n"
	treeComponents = "components:\n  - name: app\n    dir: app\n    runner: go-test\n"
)

// freshIdentity resolves root through a cache of its own, so a test editing a
// tree is not answered from what the process-wide memo already holds.
func freshIdentity(t *testing.T, root string) *contract.Identity {
	t.Helper()
	var diag bytes.Buffer
	id := newRulesetCache(computeRulesetIdentity).identity(root, &diag)
	if id == nil {
		t.Fatalf("no identity for %s: %s", root, diag.String())
	}
	return id
}

func TestRulesetIdentityIsStableAndMemoised(t *testing.T) {
	root := rulesetTree(t, treeConfig, treeComponents)
	a := rulesetIdentity(root, io.Discard)
	if a == nil {
		t.Fatal("no identity for a valid tree")
	}
	if b := rulesetIdentity(root, io.Discard); b == nil || *a != *b {
		t.Fatalf("repeated calls disagree: %v vs %v", a, b)
	}
	if c := freshIdentity(t, root); *a != *c {
		t.Fatalf("a fresh computation disagrees with the memo: %v vs %v", a, c)
	}
	if !strings.HasPrefix(a.Version, "dev+") && a.Version != version {
		t.Fatalf("version %q names neither the release nor a dev build's executable", a.Version)
	}

	// The memo answers for the root, not for what is on disk now.
	if err := os.WriteFile(filepath.Join(root, config.FileName), []byte("coverage:\n  floor: 60\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if d := rulesetIdentity(root, io.Discard); *d != *a {
		t.Fatalf("the memo recomputed for a root it already held: %v vs %v", a, d)
	}
}

func TestRulesetIdentityMovesWithTheTree(t *testing.T) {
	base := freshIdentity(t, rulesetTree(t, treeConfig, treeComponents))
	cases := map[string]string{
		"config edit": rulesetTree(t, "coverage:\n  floor: 51\n", treeComponents),
		"components edit": rulesetTree(t, treeConfig,
			treeComponents+"    args: [\"-race\"]\n"),
	}
	for name, root := range cases {
		if got := freshIdentity(t, root); got.Hash == base.Hash {
			t.Errorf("a %s left the hash at %s", name, got.Hash)
		}
	}
}

func TestRulesetIdentityTreatsADefaultSpelledOutAsOmitted(t *testing.T) {
	omitted := freshIdentity(t, rulesetTree(t, treeConfig, treeComponents))
	spelled := freshIdentity(t, rulesetTree(t,
		treeConfig+"  tolerance: 0.1\nsemgrep:\n  enabled: true\n  config: auto\nshell:\n  enabled: false\n",
		treeComponents))
	if *omitted != *spelled {
		t.Fatalf("defaults spelled out moved the identity: %v vs %v", omitted, spelled)
	}
	none := freshIdentity(t, rulesetTree(t, "", treeComponents))
	explicit := freshIdentity(t, rulesetTree(t, "typescript:\n  linter: biome\n", treeComponents))
	if *none != *explicit {
		t.Fatalf("an absent config and one spelling a default disagree: %v vs %v", none, explicit)
	}
}

func TestRulesetIdentityIgnoresTheEnvironment(t *testing.T) {
	root := rulesetTree(t, treeConfig, treeComponents)
	before := freshIdentity(t, root)
	t.Setenv("CI", "true")
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_SHA", "0123456789abcdef0123456789abcdef01234567")
	t.Setenv("GITHUB_REF", "refs/pull/1/merge")
	t.Setenv("GITHUB_REPOSITORY", "example/example")
	if after := freshIdentity(t, root); *after != *before {
		t.Fatalf("the environment moved the identity: %v vs %v", before, after)
	}
}

func TestRulesetIdentityNamesTheFailedInputAlone(t *testing.T) {
	const secret = "s3cr3t-value"
	cases := map[string]struct {
		cfg, components, input string
	}{
		"config": {cfg: "coverage:\n  floor: " + secret + "\n", components: treeComponents, input: config.FileName},
		"components": {cfg: treeConfig, input: component.FileName,
			components: treeComponents + "    env:\n      TOKEN: " + secret + "\n    bogus: " + secret + "\n"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var diag bytes.Buffer
			id := newRulesetCache(computeRulesetIdentity).identity(rulesetTree(t, tc.cfg, tc.components), &diag)
			if id != nil {
				t.Fatalf("an invalid %s answered %v", name, id)
			}
			out := diag.String()
			if strings.Count(out, "\n") != 1 || !strings.Contains(out, tc.input) {
				t.Fatalf("want one line naming %s, got %q", tc.input, out)
			}
			if strings.Contains(out, secret) {
				t.Fatalf("the diagnostic carries the file's content: %q", out)
			}
		})
	}
}

func TestRulesetCacheKeysARelativeRootByItsAbsolutePath(t *testing.T) {
	t.Chdir(t.TempDir())
	abs, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	computed := 0
	cache := newRulesetCache(func(string, io.Writer) *contract.Identity {
		computed++
		return &contract.Identity{Version: "v", Hash: "sha256:x"}
	})
	cache.identity(".", io.Discard)
	cache.identity(abs, io.Discard)
	if computed != 1 {
		t.Fatalf("a relative root and its absolute path computed %d times, want one shared entry", computed)
	}
}
