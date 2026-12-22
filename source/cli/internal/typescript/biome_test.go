package typescript

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/executil"
)

// biomeCfg decodes the embedded config so assertions read against structure
// rather than substrings — a `"security": "error"` that landed in the wrong
// object would satisfy strings.Contains and gate on nothing.
func biomeCfg(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(biomeConfig, &m); err != nil {
		t.Fatalf("biome.json is not valid JSON: %v", err)
	}
	return m
}

// TestBiomeConfigEnablesOnlyTheGatedGroups pins the contract the linter choice
// promises: security and correctness gate, and nothing else does. Without
// preset "none", Biome's default preset turns on style and suspicious too, and
// lydite fails PRs over formatting-adjacent opinions it never agreed to
// enforce.
func TestBiomeConfigEnablesOnlyTheGatedGroups(t *testing.T) {
	rules, ok := biomeCfg(t)["linter"].(map[string]any)["rules"].(map[string]any)
	if !ok {
		t.Fatal("biome.json has no linter.rules object")
	}
	// `preset: "none"` turns off Biome's default rules, so only the two enabled
	// groups gate. `recommended` is deprecated in favour of `preset`, whose
	// values are "recommended", "all" and "none".
	if rules["preset"] != "none" {
		t.Errorf(`linter.rules.preset = %v, want "none" — Biome's default preset would enable style/suspicious too`, rules["preset"])
	}
	if _, present := rules["recommended"]; present {
		t.Error("linter.rules.recommended is set; it is deprecated in favour of preset")
	}
	for _, group := range []string{"security", "correctness"} {
		if rules[group] != "error" {
			t.Errorf("linter.rules.%s = %v, want \"error\"", group, rules[group])
		}
	}
	for _, group := range []string{"style", "suspicious", "complexity", "a11y", "nursery", "performance"} {
		if _, present := rules[group]; present {
			t.Errorf("linter.rules.%s is set; lydite gates on security and correctness only", group)
		}
	}
}

// TestBiomeConfigDisablesFormatterAndAssist guards against lydite reporting a
// formatting diff as a security finding. Biome is a formatter as well as a
// linter, and both default to on.
func TestBiomeConfigDisablesFormatterAndAssist(t *testing.T) {
	cfg := biomeCfg(t)
	for _, key := range []string{"formatter", "assist"} {
		section, ok := cfg[key].(map[string]any)
		if !ok {
			t.Errorf("biome.json has no %s section; it defaults to enabled", key)
			continue
		}
		if section["enabled"] != false {
			t.Errorf("%s.enabled = %v, want false", key, section["enabled"])
		}
	}
}

// TestBiomeConfigEnablesTailwindDirectives guards valid stylesheets. Tailwind
// v4 puts configuration in ordinary .css files (@theme, @custom-variant,
// @utility, @source), and Biome reports `parse` on them unless the effective
// config sets css.parser.tailwindDirectives. reportableBiome keeps `parse`, so
// without the option a valid stylesheet fails the check.
//
// The option belongs in the bundled config because suppression comments do not
// apply to parse errors, and lydite's --config-path overrides the project's root
// config.
func TestBiomeConfigEnablesTailwindDirectives(t *testing.T) {
	css, ok := biomeCfg(t)["css"].(map[string]any)
	if !ok {
		t.Fatal("biome.json has no css section; Tailwind v4 directives fail to parse without it")
	}
	parser, ok := css["parser"].(map[string]any)
	if !ok {
		t.Fatal("biome.json has no css.parser section")
	}
	if parser["tailwindDirectives"] != true {
		t.Errorf("css.parser.tailwindDirectives = %v, want true", parser["tailwindDirectives"])
	}
}

// TestBiomeConfigIgnoresMatchesDefaultSkipDirs guards the ignores: without
// these negations Biome lints dist/ and reports findings inside a minified
// production bundle.
func TestBiomeConfigIgnoresMatchesDefaultSkipDirs(t *testing.T) {
	files, ok := biomeCfg(t)["files"].(map[string]any)
	if !ok {
		t.Fatal("biome.json has no files section")
	}
	includes, ok := files["includes"].([]any)
	if !ok {
		t.Fatal("biome.json has no files.includes list")
	}
	got := map[string]bool{}
	for _, p := range includes {
		got[p.(string)] = true
	}
	if !got["**"] {
		t.Error(`files.includes lacks "**"; the negations below only subtract from what it matches`)
	}
	for _, dir := range []string{"node_modules", "dist", "build", "target", "vendor", ".git", ".bare", ".next", "coverage"} {
		if !got["!**/"+dir] {
			t.Errorf("files.includes missing %q", "!**/"+dir)
		}
	}
}

// TestReportableBiomeGatesOnlyOnOurGroups guards the filter described on
// reportableBiome: only the two groups the bundled config enables decide the
// verdict. suppressions/unused fires on the project's own biome-ignore comments
// for rules lydite never enables, so without the filter a project is failed for
// them. The category is plural — `suppressions/unused`.
func TestReportableBiomeGatesOnlyOnOurGroups(t *testing.T) {
	for _, category := range []string{
		"lint/security/noGlobalEval",
		"lint/security/noSecrets",
		"lint/correctness/noUnreachable",
	} {
		if !reportableBiome(category) {
			t.Errorf("reportableBiome(%q) = false, want true", category)
		}
	}
	// A file Biome cannot parse emits only `parse` diagnostics. Filtering those out
	// leaves count == 0, which clears the error and prints "no findings" — a
	// package where nothing was linted would report as a clean pass.
	// Failure categories, none of which are rule opinions: a package where these
	// fire was not successfully linted, and filtering them out reports it as a
	// clean pass. internalError/io is the nastier one — Biome emits it with
	// summary.errors == 0, so the exit code does not give it away either.
	for _, category := range []string{"parse", "syntax", "internalError/io", "configuration", "deserialize"} {
		if !reportableBiome(category) {
			t.Errorf("reportableBiome(%q) = false; a package that was never linted would be reported as a pass", category)
		}
	}
	for _, category := range []string{
		"lint/style/useConst",
		"lint/suspicious/noExplicitAny",
		"lint/complexity/noForEach",
		"lint/nursery/someRule",
		"suppressions/unused",
		"format",
		"assist/source/organizeImports",
	} {
		if reportableBiome(category) {
			t.Errorf("reportableBiome(%q) = true, want false", category)
		}
	}
}

// Biome is the one check lydite renders rather than the tool, because nothing
// of Biome's own reaches the terminal. What a consumer anchors and what a human
// reads must therefore come from the same set.
func TestBiomeDiagnosticsBecomeLocatedClaims(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.ts"), []byte(
		"const a = 1\neval(userInput)\neval(other)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	report := biomeReport{Diagnostics: []biomeDiagnostic{
		diagnosticAt("bad.ts", 2, "lint/security/noGlobalEval", "error", "eval() is dangerous"),
		diagnosticAt("bad.ts", 3, "lint/security/noGlobalEval", "error", "eval() is dangerous"),
		diagnosticAt("bad.ts", 1, "lint/style/useConst", "error", "an opinion lydite never agreed to enforce"),
	}}

	got := biomeFindings(dir, report)
	if len(got) != 2 {
		t.Fatalf("%d claims, want 2 — a style opinion is not one of lydite's", len(got))
	}
	if got[0].Rule != "lint/security/noGlobalEval" || got[0].Line != 2 || got[0].Path != "bad.ts" {
		t.Errorf("the claim lost its location: %+v", got[0])
	}
	if got[0].Severity != "error" {
		t.Errorf("severity is %q, want the tool's own word", got[0].Severity)
	}
	// One rule firing twice in one file is two claims, told apart by the code
	// each fired on.
	if got[0].Fingerprint() == got[1].Fingerprint() {
		t.Errorf("two occurrences of one rule share the fingerprint %s", got[0].Fingerprint())
	}
}

// A rule firing on identical code in one file has nothing but source order to
// tell its two claims apart.
func TestIdenticalBiomeSitesAreNumbered(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.ts"), []byte(
		"eval(x)\neval(x)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := biomeFindings(dir, biomeReport{Diagnostics: []biomeDiagnostic{
		diagnosticAt("bad.ts", 1, "lint/security/noGlobalEval", "error", "eval() is dangerous"),
		diagnosticAt("bad.ts", 2, "lint/security/noGlobalEval", "error", "eval() is dangerous"),
	}})

	if len(got) != 2 || got[0].Ordinal != 0 || got[1].Ordinal != 1 {
		t.Fatalf("ordinals are wrong: %+v", got)
	}
	if got[0].Fingerprint() == got[1].Fingerprint() {
		t.Errorf("two identical sites share the fingerprint %s", got[0].Fingerprint())
	}
}

// The config has to sit inside the component for its parser options to reach
// the component's files, and the component is the scanned repository's tree, so
// nothing of it may outlive the run, whether the run passed or failed. A
// relative component directory still yields an absolute config path, since
// Biome resolves it from the component.
func TestWithBiomeConfigLivesInTheComponentOnlyForTheRun(t *testing.T) {
	for name, result := range map[string]executil.Result{
		"success": {},
		"failure": {Err: os.ErrInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			var configPath string
			got, err := withBiomeConfig(".", func(p string) executil.Result {
				configPath = p
				data, err := os.ReadFile(p)
				if err != nil || string(data) != string(biomeConfig) {
					t.Errorf("the config Biome is handed is not the bundled one: %v", err)
				}
				return result
			})
			if err != nil || got.Err != result.Err {
				t.Fatalf("got %v, %v; want the run's own result", got.Err, err)
			}
			if !filepath.IsAbs(configPath) {
				t.Errorf("config path %q is relative", configPath)
			}
			inside, err := filepath.EvalSymlinks(filepath.Dir(filepath.Dir(configPath)))
			want, wantErr := filepath.EvalSymlinks(dir)
			if err != nil || wantErr != nil || inside != want {
				t.Errorf("config %q is not in a directory of the component %q", configPath, dir)
			}
			if matched, _ := filepath.Match(biomeConfigPattern, filepath.Base(filepath.Dir(configPath))); !matched {
				t.Errorf("config directory of %q does not match %q", configPath, biomeConfigPattern)
			}
			// A name Biome discovers would make a leftover copy a nested root
			// configuration.
			if name := filepath.Base(configPath); name == "biome.json" || name == "biome.jsonc" {
				t.Errorf("config %q has a name Biome discovers", configPath)
			}
			left, err := os.ReadDir(dir)
			if err != nil || len(left) != 0 {
				t.Errorf("the run left %v in the component (%v)", left, err)
			}
		})
	}
}

// The staging directory sits in a shared component directory, so an entry
// already at the config's name may be a symlink to a file of someone else's.
func TestWriteBiomeConfigRefusesASymlinkAtTheConfigName(t *testing.T) {
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Symlink(target, filepath.Join(dir, biomeConfigName)); err != nil {
		t.Fatal(err)
	}
	if err := writeBiomeConfig(dir); err == nil {
		t.Error("a symlink at the config name was written through")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "untouched" {
		t.Errorf("the symlink's target holds %q (%v)", got, err)
	}
}

// A directory that cannot be opened holds no config, and Biome would be handed a
// path to nothing.
func TestWriteBiomeConfigReportsADirectoryItCannotOpen(t *testing.T) {
	if err := writeBiomeConfig(filepath.Join(t.TempDir(), "missing")); !os.IsNotExist(err) {
		t.Errorf("want the directory's own open error, got %v", err)
	}
}

// A directory named like the one a run's config sits in is the repository's own
// source to lint: a negation matching it would let code hide there.
func TestBiomeConfigLintsDirectoriesNamedLikeItsStagingDirectory(t *testing.T) {
	files, ok := biomeCfg(t)["files"].(map[string]any)
	if !ok {
		t.Fatal("biome.json has no files section")
	}
	includes, ok := files["includes"].([]any)
	if !ok {
		t.Fatal("biome.json has no files.includes list")
	}
	for _, entry := range includes {
		pattern, negated := strings.CutPrefix(entry.(string), "!")
		if !negated {
			continue
		}
		for _, segment := range strings.Split(strings.TrimPrefix(pattern, "!"), "/") {
			if segment == "**" {
				continue
			}
			if matched, err := path.Match(segment, ".lydite-biome-x"); err != nil || matched {
				t.Errorf("negation %q matches a .lydite-biome-x directory (%v)", entry, err)
			}
		}
	}
}

// The config sits inside the component, so Biome reads any configuration it
// discovers below it. Without these entries one with no `"root": false` aborts the
// run with nothing linted, and one with it can switch lydite's security rules off
// for its subtree while the check still passes. The names are the four the pinned
// Biome discovers. A single `!` leaves the file visible to Biome's project scan,
// so the entries need `!!`.
func TestBiomeConfigHidesNestedConfigs(t *testing.T) {
	files, ok := biomeCfg(t)["files"].(map[string]any)
	if !ok {
		t.Fatal("biome.json has no files section")
	}
	includes, ok := files["includes"].([]any)
	if !ok {
		t.Fatal("biome.json has no files.includes list")
	}
	for _, name := range []string{"biome.json", "biome.jsonc", ".biome.json", ".biome.jsonc"} {
		if want := "!!**/" + name; !slices.Contains(includes, any(want)) {
			t.Errorf("files.includes lacks %q; a nested %s aborts the run or switches lydite's rules off", want, name)
		}
	}
}

// A component that refuses the write is still linted, with the config staged
// outside it and removed afterwards.
func TestWithBiomeConfigStagesOutsideAnUnwritableComponent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes through the permission bits")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil { // #nosec G302 -- a directory the test makes unwritable
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) // #nosec G302 -- restores the owner's access for removal

	var configPath string
	_, err := withBiomeConfig(dir, func(p string) executil.Result {
		configPath = p
		data, err := os.ReadFile(p)
		if err != nil || string(data) != string(biomeConfig) {
			t.Errorf("the config Biome is handed is not the bundled one: %v", err)
		}
		return executil.Result{}
	})
	if err != nil {
		t.Fatal(err)
	}
	if rel, err := filepath.Rel(dir, configPath); !filepath.IsAbs(configPath) || err != nil || !strings.HasPrefix(rel, "..") {
		t.Errorf("config %q is not an absolute path outside the component %q", configPath, dir)
	}
	if _, err := os.Stat(filepath.Dir(configPath)); !os.IsNotExist(err) {
		t.Errorf("the run left %q behind (%v)", filepath.Dir(configPath), err)
	}
}

// Only a refused write moves the config outside: any other failure to stage it
// leaves Biome unrun, which is not a pass.
func TestAMissingComponentIsACrashNotAPass(t *testing.T) {
	r := lintDirBiome(context.Background(), filepath.Join(t.TempDir(), "missing"), nil, "biome-that-never-runs")
	if r.Ok() || !r.Crashed || r.Detail == "" || r.Name != GateBiome {
		t.Errorf("missing component reported as %+v", r)
	}
}

// An aborted run has linted nothing and writes no report, so it is a crashed
// row that names the fix rather than a pass or a finding. The bundled config
// hides every configuration name the pinned Biome discovers, so the fix is to the
// file's name or presence: nothing written inside it reaches lydite's run.
func TestANestedRootConfigIsACrashThatNamesTheFix(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "biome")
	// The line is captured from the pinned Biome (2.6.10) and is refreshed with
	// the pin. Printing biomeNestedRootConfig instead would match any spelling
	// of the constant.
	script := `#!/bin/sh
cat <<'EOF'
  × Found a nested root configuration, but there's already a root configuration.
EOF
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil { // #nosec G306 -- the test executes it
		t.Fatal(err)
	}

	r := lintDirBiome(context.Background(), t.TempDir(), nil, bin)
	if r.Ok() || !r.Crashed || !strings.Contains(r.Detail, "Remove or rename that file") {
		t.Errorf("aborted run reported as %+v", r)
	}
}

// Biome is told where the bundled config is by --config-path, and resolves it
// while it runs: the path is absolute, inside the component, and holds the
// bundled bytes. The fake records both while the config still exists.
func TestLintDirBiomeHandsBiomeTheBundledConfig(t *testing.T) {
	scratch := t.TempDir()
	recordedPath := filepath.Join(scratch, "config-path")
	recordedConfig := filepath.Join(scratch, "config")
	script := `#!/bin/sh
while [ $# -gt 0 ]; do
	case "$1" in
	--config-path) config="$2"; shift ;;
	--reporter-file) report="$2"; shift ;;
	esac
	shift
done
printf '%s' "$config" > '` + recordedPath + `'
cp "$config" '` + recordedConfig + `'
echo '{"diagnostics":[]}' > "$report"
`
	bin := filepath.Join(scratch, "biome")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil { // #nosec G306 -- the test executes it
		t.Fatal(err)
	}
	dir := t.TempDir()

	r := lintDirBiome(context.Background(), dir, nil, bin)
	if !r.Ok() || r.Crashed {
		t.Fatalf("a clean run reported as %+v", r)
	}
	configPath, err := os.ReadFile(recordedPath) // #nosec G304 -- the test's own temporary file
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(dir, string(configPath))
	if !filepath.IsAbs(string(configPath)) || err != nil || !filepath.IsLocal(rel) {
		t.Errorf("--config-path %q is not an absolute path inside the component %q", configPath, dir)
	}
	config, err := os.ReadFile(recordedConfig) // #nosec G304 -- the test's own temporary file
	if err != nil || string(config) != string(biomeConfig) {
		t.Errorf("the config Biome is handed is not the bundled one: %v", err)
	}
}

// The binary Check runs is the one npm ci installs into lydite's cache, and what
// that binary reports is the component's result. The fake npm refuses any other
// subcommand and installs a fake Biome that reports one finding.
func TestCheckRunsTheBiomeItInstalls(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	// Both, because os.UserCacheDir reads XDG_CACHE_HOME on Linux and HOME on
	// darwin.
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	npm := `#!/bin/sh
[ "$1" = ci ] && [ -f package-lock.json ] || exit 1
mkdir -p node_modules/.bin
cat > node_modules/.bin/biome <<'EOF'
#!/bin/sh
while [ $# -gt 0 ]; do
	[ "$1" = --reporter-file ] && report="$2"
	shift
done
echo '{"diagnostics":[{"severity":"error","message":"eval() is dangerous","category":"lint/security/noGlobalEval","location":{"path":"bad.ts","start":{"line":1,"column":1}}}]}' > "$report"
exit 1
EOF
chmod +x node_modules/.bin/biome
`
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(npm), 0o700); err != nil { // #nosec G306 -- the test executes it
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.ts"), []byte("eval(x)\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got := Check(context.Background(), dir, executil.Env{})
	if len(got) != 1 {
		t.Fatalf("Check returned %d results, want 1", len(got))
	}
	r := got[0]
	if r.Name != GateBiome || r.Ok() || r.Crashed || len(r.Findings) != 1 || r.Findings[0].Rule != "lint/security/noGlobalEval" {
		t.Errorf("the installed Biome's finding reported as %+v", r)
	}
}

// diagnosticAt builds the subset of Biome's report lydite reads.
func diagnosticAt(path string, line int, category, severity, message string) biomeDiagnostic {
	var d biomeDiagnostic
	d.Category, d.Severity, d.Message = category, severity, message
	d.Location.Path = path
	d.Location.Start.Line = line
	return d
}

// reportableBiome deliberately keeps what is not a rule opinion, which includes
// a parse failure and a file Biome could not read. Those fail the row and are
// the reason it fails, and they locate nothing: a claim carrying line 0 of the
// component's own directory is not one anything can anchor or tell from the
// next.
func TestADiagnosticThatLocatesNothingMakesNoClaim(t *testing.T) {
	dir := t.TempDir()
	got := biomeFindings(dir, biomeReport{Diagnostics: []biomeDiagnostic{
		diagnosticAt("", 0, "internalError/io", "error", "a source file Biome cannot read"),
		diagnosticAt("bad.ts", 0, "parse", "error", "expected a declaration"),
	}})

	if len(got) != 0 {
		t.Errorf("a diagnostic that locates nothing produced %+v", got)
	}
}

// A scan runs over a whole repository rather than over a diff, so it knows of
// no change to place a claim against. Unanchorable is the safe default: such a
// claim belongs in the standing comment rather than offered to a platform that
// would refuse it.
func TestAScannersClaimIsUnanchorable(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.ts"), []byte("eval(x)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := biomeFindings(dir, biomeReport{Diagnostics: []biomeDiagnostic{
		diagnosticAt("bad.ts", 1, "lint/security/noGlobalEval", "error", "eval() is dangerous"),
	}})

	if len(got) != 1 || got[0].Anchor != contract.AnchorNowhere {
		t.Errorf("a scanner's claim anchored %q, want nowhere", got[0].Anchor)
	}
}

// A rule opinion lydite gates on is a finding, and a report of nothing else is
// a whole answer. A diagnostic that is not a rule opinion — a file Biome could
// not parse or read, located or not — is a file whose claims are missing
// rather than cleared.
func TestBiomeIncompleteOnlyWhereBiomeCouldNotLint(t *testing.T) {
	diagnostic := func(category string) biomeDiagnostic { return biomeDiagnostic{Category: category} }
	cases := []struct {
		category string
		want     bool
	}{
		{"lint/security/noGlobalEval", false},
		{"lint/correctness/noUnusedVariables", false},
		{"lint/style/useConst", false},
		{"suppressions/unused", false},
		{"parse", true},
		{"internalError/io", true},
		{"a-category-from-a-later-biome", true},
	}
	for _, tc := range cases {
		if got := biomeIncomplete(biomeReport{Diagnostics: []biomeDiagnostic{diagnostic(tc.category)}}); got != tc.want {
			t.Errorf("%s: incomplete = %v, want %v", tc.category, got, tc.want)
		}
	}
	if biomeIncomplete(biomeReport{}) {
		t.Error("an empty report read as incomplete")
	}
}
