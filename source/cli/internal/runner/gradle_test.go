package runner

import (
	"context"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/executil"
)

const gradleFlags = "--no-daemon -Pkotlin.compiler.execution.strategy=in-process --no-build-cache"

func TestGradleVariants(t *testing.T) {
	declared := Gradle{
		TestTasks:       []string{"testDebugUnitTest", ":lib:test"},
		CoverageTasks:   []string{"koverXmlReportDebug"},
		BuildTasks:      []string{"compileDebugUnitTestKotlin"},
		JUnitReports:    []string{"app/results/*.xml"},
		CoverageReports: []string{"app/kover.xml"},
	}
	for _, tc := range []struct {
		variant         Variant
		gradle          Gradle
		want            string
		junit, coverage []string
	}{
		{Plain, Gradle{}, "-Px " + gradleFlags + " test --rerun",
			[]string{"**/build/test-results/*/TEST-*.xml"}, nil},
		{Instrumented, Gradle{}, "-Px " + gradleFlags + " test --rerun koverXmlReport",
			[]string{"**/build/test-results/*/TEST-*.xml"}, []string{"**/build/reports/kover/report*.xml"}},
		{BuildOnly, Gradle{}, "-Px " + gradleFlags + " testClasses", nil, nil},
		{Plain, declared, "-Px " + gradleFlags + " testDebugUnitTest --rerun :lib:test --rerun",
			declared.JUnitReports, nil},
		{Instrumented, declared, "-Px " + gradleFlags + " testDebugUnitTest --rerun :lib:test --rerun koverXmlReportDebug",
			declared.JUnitReports, declared.CoverageReports},
		{BuildOnly, declared, "-Px " + gradleFlags + " compileDebugUnitTestKotlin", nil, nil},
	} {
		r, _ := Lookup(GradleKotlin)
		inv, ok := r.BuildWith(tc.variant, []string{"-Px"}, tc.gradle)
		if !ok || !inv.OwnProcessGroup {
			t.Fatalf("%s: ok=%v, own group=%v", tc.variant, ok, inv.OwnProcessGroup)
		}
		if got := line(inv); got != "./gradlew "+tc.want {
			t.Errorf("%s = %q, want %q", tc.variant, got, "./gradlew "+tc.want)
		}
		if !slices.Equal(inv.JUnitReports, tc.junit) || !slices.Equal(inv.CoverageReports, tc.coverage) {
			t.Errorf("%s reports = %v, %v", tc.variant, inv.JUnitReports, inv.CoverageReports)
		}
	}
}

func TestTheGradleRerunFiltersEveryTestTask(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	inv, ok := GradleRerun([]string{"-Px"}, Gradle{TestTasks: []string{"testDebugUnitTest", ":lib:test"}, JUnitReports: []string{"app/build/*.xml"}},
		[]string{"p.T$In.ships it", "p.T.each", "--init-script=evil.gradle"})
	if !ok || !inv.OwnProcessGroup {
		t.Fatalf("ok=%v, own group=%v", ok, inv.OwnProcessGroup)
	}
	i := slices.Index(inv.Args, "--init-script")
	if i < 0 {
		t.Fatalf("args = %q, want an init script", inv.Args)
	}
	script := inv.Args[i+1]
	if body, err := os.ReadFile(script); err != nil || string(body) != gradleRerunScript { // #nosec G304 -- a path this package composed under a temp cache
		t.Errorf("the init script holds %q (%v)", body, err)
	}
	const filter = " --rerun --tests=p.T$In.ships it --tests=p.T.each --tests=--init-script=evil.gradle"
	if want := "./gradlew -Px " + gradleFlags + " --continue --init-script " + script + " testDebugUnitTest" + filter + " :lib:test" + filter; line(inv) != want {
		t.Errorf("rerun = %q, want %q", line(inv), want)
	}
	if !slices.Equal(inv.JUnitReports, []string{"app/build/*.xml"}) {
		t.Errorf("reports = %v, want the declared ones", inv.JUnitReports)
	}
	if _, ok := GradleRerun(nil, Gradle{}, nil); ok {
		t.Error("a rerun of no test was built, which runs the whole suite")
	}
	blocked := filepath.Join(t.TempDir(), "file")
	writeFiles(t, filepath.Dir(blocked), "file")
	t.Setenv("HOME", blocked)
	t.Setenv("XDG_CACHE_HOME", blocked)
	if _, ok := GradleRerun(nil, Gradle{}, []string{"p.T.each"}); ok {
		t.Error("a rerun was built on an init script that was not staged")
	}
}

func TestAGradleDeclarationOfAnyKeyIsNotZero(t *testing.T) {
	if !(Gradle{}).IsZero() {
		t.Error("a declaration of no key is not zero")
	}
	one := []string{"x"}
	for name, g := range map[string]Gradle{
		"test_tasks":                      {TestTasks: one},
		"test_tasks and coverage_tasks":   {TestTasks: one, CoverageTasks: one},
		"test_tasks and build_tasks":      {TestTasks: one, BuildTasks: one},
		"test_tasks and junit_reports":    {TestTasks: one, JUnitReports: one},
		"test_tasks and coverage_reports": {TestTasks: one, CoverageReports: one},
	} {
		if g.IsZero() {
			t.Errorf("declaring %s is zero", name)
		}
	}
}

func TestAPropertiesFileIsReadAsNamesAndValues(t *testing.T) {
	const file = "a=1\nb: 2\nc 3\n  d = x\\:y=z \ne=\nf\n\n# g=1\n! h=1\n=i\n"
	want := map[string]string{"a": "1", "b": "2", "c": "3", "d": "x:y=z", "e": ""}
	if got := readProperties([]byte(file)); !maps.Equal(got, want) {
		t.Errorf("readProperties = %q, want %q", got, want)
	}
}

func wrapper(t *testing.T, properties string) string {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, filepath.FromSlash(wrapperProperties))
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(properties), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestGradleWrapperRefusal(t *testing.T) {
	url := func(v string) string {
		return "distributionUrl=https\\://services.gradle.org/distributions/gradle-" + v + "-bin.zip\n"
	}
	const sum = "distributionSha256Sum=abc\n"
	for name, tc := range map[string]struct {
		properties string
		runs       bool
	}{
		"pinned 7.6":     {url("7.6") + sum, true},
		"pinned 8.14.9":  {url("8.14.9") + sum, true},
		"no checksum":    {url("8.14.9"), false},
		"empty checksum": {url("8.14.9") + "distributionSha256Sum=\n", false},
		"commented out":  {url("8.14.9") + "# " + sum, false},
		"too old":        {url("7.5.1") + sum, false},
		"no version":     {sum, false},
	} {
		r, _ := Lookup(GradleKotlin)
		err := r.Prepare(context.Background(), Invocation{}, wrapper(t, tc.properties), "", "", executil.Env{}, io.Discard)
		if (err == nil) != tc.runs {
			t.Errorf("%s: err = %v, want runs %v", name, err, tc.runs)
		}
	}
	r, _ := Lookup(GradleKotlin)
	if err := r.Prepare(context.Background(), Invocation{}, t.TempDir(), "", "", executil.Env{}, io.Discard); err == nil {
		t.Error("a component with no wrapper was not refused")
	}
	forged := wrapper(t, url("6.0\r\x1b[2KPASS")+sum)
	if err := r.Prepare(context.Background(), Invocation{}, forged, "", "", executil.Env{}, io.Discard); err == nil || strings.ContainsAny(err.Error(), "\r\x1b") {
		t.Errorf("err = %q, want a refusal quoting the version's control characters", err)
	}
}

// A wrapper that cannot be read names no version and pins nothing, beside the
// error saying why.
func TestAGradleWrapperThatCannotBeReadAnswersNothing(t *testing.T) {
	for name, dir := range map[string]string{
		"no wrapper": t.TempDir(),
		"no version": wrapper(t, "distributionSha256Sum=abc\n"),
	} {
		version, major, minor, pinned, err := gradleWrapper(dir)
		if err == nil || version != "" || major != 0 || minor != 0 || pinned {
			t.Errorf("%s: gradleWrapper = %q, %d, %d, %v, %v, want an error and nothing else", name, version, major, minor, pinned, err)
		}
	}
}

const (
	gradleScript = `plugins {
    // kotlin("jvm") version "1.0.0"
    kotlin("jvm") version "2.2.21" // kotlin("jvm") version "1.0.0"
    /* kotlin("jvm") version "1.0.0" */
    id("org.jetbrains.kotlinx.kover") version "0.9.11"
    kotlin("plugin.serialization") version "2.1.0" apply false
}
repositories { maven("https://example.test/**") }
dependencies { testImplementation(kotlin("test")) }
`
	gradleCatalog = `[versions]
kotlin = "2.2.21"
[plugins]
kotlin-jvm = { id = "org.jetbrains.kotlin.jvm", version.ref = "kotlin" }
kover_plugin = "org.jetbrains.kotlinx.kover:0.9.11"
`
	gradleAliases = `plugins {
    alias(libs.plugins.kotlin.jvm)
    id(libs.plugins.kover.plugin.get().pluginId)
}
`
	gradleNamed = "kotlin 2.2.21, gradle 8.14.9, kover 0.9.11, kover xml"
)

// gradleRepo is a git repository whose root holds a Gradle 8.14.9 wrapper and
// the files given.
func gradleRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := wrapper(t, "distributionUrl=https\\://example.test/gradle-8.14.9-all.zip\n")
	if out, err := exec.Command("git", "init", "--quiet", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	for name, content := range files {
		writeFiles(t, dir, name)
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestGradleProducer(t *testing.T) {
	const properties = "kotlinVersion=2.2.21\nkoverVersion = 0.9.11\n"
	producer := func(files map[string]string) string {
		dir := gradleRepo(t, files)
		return registry[GradleKotlin].Producer(dir, dir, "", "")
	}
	for name, files := range map[string]map[string]string{
		"literal": {"app/build.gradle.kts": gradleScript},
		"groovy":  {"settings.gradle": "id 'org.jetbrains.kotlin.android' version '2.2.21'\nid \"org.jetbrains.kotlinx.kover\" version \"0.9.11\"\n"},
		"catalog": {"build.gradle.kts": gradleAliases, "gradle/libs.versions.toml": gradleCatalog},
		"properties": {"gradle.properties": properties,
			"build.gradle.kts": "kotlin(\"multiplatform\") version kotlinVersion\nid(\"org.jetbrains.kotlinx.kover\") version \"$koverVersion\"\n"},
	} {
		if got := producer(files); got != gradleNamed {
			t.Errorf("%s: producer = %q, want %q", name, got, gradleNamed)
		}
		for _, bump := range [][2]string{{"2.2.21", "2.3.0"}, {"0.9.11", "0.9.12"}} {
			bumped := map[string]string{}
			for at, content := range files {
				bumped[at] = strings.ReplaceAll(content, bump[0], bump[1])
			}
			if got, want := producer(bumped), strings.ReplaceAll(gradleNamed, bump[0], bump[1]); got != want {
				t.Errorf("%s bumped to %s: producer = %q, want %q", name, bump[1], got, want)
			}
		}
	}
}

// A part lydite cannot read is named as such, so a change to the others still
// makes two producers differ.
func TestGradleProducerNamesWhatItCannotIdentify(t *testing.T) {
	const neither = "kotlin unidentified, gradle 8.14.9, kover unidentified, kover xml"
	const noKotlin = "kotlin unidentified, gradle 8.14.9, kover 0.9.11, kover xml"
	const kover = "\nid(\"org.jetbrains.kotlinx.kover\") version \"0.9.11\"\n"
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"nothing declared":      {nil, neither},
		"no Kover version":      {map[string]string{"build.gradle.kts": `kotlin("jvm") version "2.2.21"`}, "kotlin 2.2.21, gradle 8.14.9, kover unidentified, kover xml"},
		"an undefined property": {map[string]string{"build.gradle.kts": `kotlin("jvm") version kotlinVersion` + kover}, noKotlin},
		"an expression": {map[string]string{"gradle.properties": "libs=9\nproperty=9\n",
			"build.gradle.kts": `kotlin("jvm") version libs.versions.kotlin.get()` + kover}, noKotlin},
		"a call": {map[string]string{"gradle.properties": "property=9\n",
			"build.gradle.kts": `kotlin("jvm") version property("v")` + kover}, noKotlin},
		"one of two": {map[string]string{"build.gradle.kts": gradleScript, "app/build.gradle.kts": `kotlin("android") version kotlinVersion`},
			"kotlin 2.2.21+unidentified, gradle 8.14.9, kover 0.9.11, kover xml"},
		"a missing ref": {map[string]string{"build.gradle.kts": gradleAliases,
			"gradle/libs.versions.toml": strings.Replace(gradleCatalog, `kotlin = "2.2.21"`, "", 1)}, noKotlin},
		"a broken catalog": {map[string]string{"build.gradle.kts": gradleScript, "gradle/libs.versions.toml": "["}, neither},
	} {
		dir := gradleRepo(t, tc.files)
		if got := registry[GradleKotlin].Producer(dir, dir, "", ""); got != tc.want {
			t.Errorf("%s: producer = %q, want %q", name, got, tc.want)
		}
	}
	if got := registry[GradleKotlin].Producer(t.TempDir(), "", "", ""); got != "" {
		t.Errorf("producer without a wrapper = %q, want nothing", got)
	}
}

// An entry no script applies selects no instrument, so one added to the catalog
// cannot make the component incomparable with its baseline.
func TestGradleProducerIgnoresACatalogEntryNothingApplies(t *testing.T) {
	dir := gradleRepo(t, map[string]string{
		"build.gradle.kts": gradleAliases + "// alias(libs.plugins.commented)\n",
		"gradle/libs.versions.toml": gradleCatalog + `unused = "org.jetbrains.kotlin.jvm:9"
kotlin = "org.jetbrains.kotlin.jvm:9"
commented = "org.jetbrains.kotlin.jvm:9"
`,
	})
	if got := registry[GradleKotlin].Producer(dir, dir, "", ""); got != gradleNamed {
		t.Errorf("producer = %q, want %q", got, gradleNamed)
	}
}

// Only the component's own scripts name its instrument: a bump in a build that
// is not its own would otherwise leave its coverage ungated.
func TestGradleProducerReadsOnlyTheComponentsOwnScripts(t *testing.T) {
	const other = `kotlin("jvm") version "9.9.9"`
	root := gradleRepo(t, map[string]string{
		"build.gradle.kts":                     other,
		"svc/build.gradle.kts":                 gradleScript,
		"svc/mobile/build.gradle.kts":          other,
		"svc/testdata/fixture/build.gradle":    other,
		"svc/node_modules/lib/build.gradle":    other,
		"svc/app/build/generated/build.gradle": other,
		".gitignore":                           "node_modules/\n",
	})
	dir := filepath.Join(root, "svc")
	if err := os.Rename(filepath.Join(root, "gradle"), filepath.Join(dir, "gradle")); err != nil {
		t.Fatal(err)
	}
	elsewhere := func(file string) bool {
		return strings.HasPrefix(file, "svc/mobile/") || strings.HasPrefix(file, "svc/testdata/")
	}
	if got := registry[GradleKotlin].ProducerWith(t.Context(), dir, root, "", "", elsewhere); got != gradleNamed {
		t.Errorf("producer = %q, want %q", got, gradleNamed)
	}
}
