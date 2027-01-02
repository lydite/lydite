package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/gitdiff"
)

// Gradle is what a gradle-kotlin component overrides of the defaults: the tasks
// each variant runs and the patterns, relative to the component directory, of
// the reports those tasks write. An empty list takes the default.
type Gradle struct {
	TestTasks       []string `yaml:"test_tasks,omitempty"`
	CoverageTasks   []string `yaml:"coverage_tasks,omitempty"`
	BuildTasks      []string `yaml:"build_tasks,omitempty"`
	JUnitReports    []string `yaml:"junit_reports,omitempty"`
	CoverageReports []string `yaml:"coverage_reports,omitempty"`
}

// IsZero reports whether the component declares none of the keys.
func (g Gradle) IsZero() bool {
	return len(g.TestTasks)+len(g.CoverageTasks)+len(g.BuildTasks)+len(g.JUnitReports)+len(g.CoverageReports) == 0
}

// BuildWith is Build for a caller holding a component's gradle keys, which
// every runner but gradle-kotlin ignores.
func (r Runner) BuildWith(variant Variant, args []string, gradle Gradle) (Invocation, bool) {
	if r.Name == GradleKotlin {
		return buildGradle(variant, args, gradle)
	}
	return r.Build(variant, args)
}

func buildGradleDefaults(variant Variant, args []string) (Invocation, bool) {
	return buildGradle(variant, args, Gradle{})
}

// gradlew runs the project's own wrapper, with no task yet. lydite's flags
// follow the declared args, so a declared duplicate cannot win: no daemon
// (Gradle's or Kotlin's) outlives the run, and nothing is answered from a cache.
func gradlew(args []string) Invocation {
	return Invocation{
		Name: "./gradlew",
		Args: append(append([]string{}, args...),
			"--no-daemon", "-Pkotlin.compiler.execution.strategy=in-process", "--no-build-cache"),
		OwnProcessGroup: true,
	}
}

// buildGradle builds the three variants. --rerun is an option of the task it
// follows, so each test task carries its own.
func buildGradle(variant Variant, args []string, g Gradle) (Invocation, bool) {
	inv := gradlew(args)
	if variant == BuildOnly {
		inv.Args = append(inv.Args, orDefault(g.BuildTasks, "testClasses")...)
		return inv, true
	}
	if variant != Plain && variant != Instrumented {
		return Invocation{}, false
	}
	for _, task := range orDefault(g.TestTasks, "test") {
		inv.Args = append(inv.Args, task, "--rerun")
	}
	inv.JUnitReports = gradleJUnitReports(g)
	if variant == Instrumented {
		inv.Args = append(inv.Args, orDefault(g.CoverageTasks, "koverXmlReport")...)
		inv.CoverageReports = orDefault(g.CoverageReports, "**/build/reports/kover/report*.xml")
	}
	return inv, true
}

func gradleJUnitReports(g Gradle) []string {
	return orDefault(g.JUnitReports, "**/build/test-results/*/TEST-*.xml")
}

// gradleRerunScript lets a test task match none of the rerun's filters, which
// is every module but the new test's own, and makes every test task run. --rerun
// covers only the task it follows, and a build script can turn the build cache
// back on, so a test task another one depends on could otherwise replay an
// earlier result. It applies no plugin and declares no dependency, so locking
// and verification see the build they always see.
const gradleRerunScript = `allprojects {
    tasks.withType(AbstractTestTask).configureEach {
        filter.failOnNoMatchingTests = false
        outputs.upToDateWhen { false }
        outputs.doNotCacheIf('lydite compares two runs') { true }
    }
}
`

// GradleRerun is the flaky gate's second run for a Kotlin component: its test
// tasks, filtered to the given tests, each a JVM class name (Outer$Inner for a
// nested class) and a method joined by a dot.
//
// Gradle writes it to run 1's own report paths, so the caller sets those
// reports aside first. --continue, because a rerun test that fails otherwise
// keeps the next module's task from running at all.
//
// It answers false for no filters, since the whole suite would run, and when
// the init script cannot be staged, since a module holding none of the tests
// would then fail the build.
func GradleRerun(args []string, g Gradle, filters []string) (Invocation, bool) {
	base, err := os.UserCacheDir()
	if err != nil || len(filters) == 0 {
		return Invocation{}, false
	}
	script := filepath.Join(base, "lydite", "gradle-init", "flaky-rerun.gradle")
	if err := stageFile(script, gradleRerunScript); err != nil {
		return Invocation{}, false
	}
	inv := gradlew(args)
	inv.Args = append(inv.Args, "--continue")
	// The declared args come first, and may hold an init script of their own.
	at := len(inv.Args)
	inv.Args = append(inv.Args, "--init-script", script)
	for _, task := range orDefault(g.TestTasks, "test") {
		inv.Args = append(inv.Args, task, "--rerun")
		for _, f := range filters {
			// Attached, because a filter is read from the scanned source and
			// one beginning "--" as an argument of its own is an option.
			inv.Args = append(inv.Args, "--tests="+f)
		}
	}
	inv.ShownArgs = slices.Delete(slices.Clone(inv.Args), at, at+2)
	inv.JUnitReports = gradleJUnitReports(g)
	return inv, true
}

func orDefault(declared []string, fallback string) []string {
	if len(declared) == 0 {
		return []string{fallback}
	}
	return declared
}

// wrapperProperties is where a Gradle wrapper states the distribution it
// downloads and runs, relative to the directory holding gradlew.
const wrapperProperties = "gradle/wrapper/gradle-wrapper.properties"

var distributionVersion = regexp.MustCompile(`/gradle-((\d+)\.(\d+)[^/]*)-(?:bin|all)\.zip$`)

// gradleWrapper reads the Gradle version dir's wrapper runs and whether it pins
// the distribution's checksum.
func gradleWrapper(dir string) (version string, major, minor int, pinned bool, err error) {
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(wrapperProperties))) // #nosec G304 -- a fixed path under a declared component directory
	if err != nil {
		return "", 0, 0, false, err
	}
	props := readProperties(data)
	m := distributionVersion.FindStringSubmatch(props["distributionUrl"])
	if m == nil {
		return "", 0, 0, false, fmt.Errorf("%s names no Gradle version in distributionUrl", wrapperProperties)
	}
	major, _ = strconv.Atoi(m[2])
	minor, _ = strconv.Atoi(m[3])
	return m[1], major, minor, props["distributionSha256Sum"] != "", nil
}

// readProperties reads the name=value lines of a Java properties file.
func readProperties(data []byte) map[string]string {
	props := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if i := strings.IndexAny(line, "=: \t"); i > 0 && line[0] != '#' && line[0] != '!' {
			value := strings.TrimLeft(line[i:], " \t")
			if value != "" && (value[0] == '=' || value[0] == ':') {
				value = value[1:]
			}
			props[line[:i]] = strings.TrimSpace(strings.ReplaceAll(value, `\`, ""))
		}
	}
	return props
}

// checkGradleWrapper refuses a wrapper lydite will not run: one that downloads
// a distribution it does not check, or one older than 7.6, which has no --rerun
// and would answer a test task as up to date.
func checkGradleWrapper(_ context.Context, _ Invocation, dir, _, _ string, _ executil.Env, _ io.Writer) error {
	version, major, minor, pinned, err := gradleWrapper(dir)
	switch {
	case err != nil:
		return fmt.Errorf("reading the Gradle wrapper: %w", err)
	case !pinned:
		return fmt.Errorf("%s declares no distributionSha256Sum, so the Gradle distribution it downloads is not checked", wrapperProperties)
	case major < 7 || major == 7 && minor < 6:
		return fmt.Errorf("the Gradle wrapper runs %s, and lydite needs 7.6 or later", gitdiff.Reportable(version))
	}
	return nil
}

// ProducerWith is Producer for a caller that knows which files under the
// component's directory are another's, which every runner but gradle-kotlin
// ignores. elsewhere takes paths relative to root, and may be nil.
func (r Runner) ProducerWith(ctx context.Context, dir, root, override, lang string, elsewhere func(file string) bool, args ...string) string {
	if r.Name == GradleKotlin {
		return gradleProducer(ctx, dir, root, elsewhere)
	}
	return r.Producer(dir, root, override, lang, args...)
}

// gradleProducer names the Kotlin compiler and Kover plugin the build applies,
// the wrapper's Gradle and the report format Kover writes, or nothing when the
// wrapper cannot be read. A plugin version lydite cannot read is named as
// unidentified, so a change to the other versions still shows.
func gradleProducer(ctx context.Context, dir, root string, elsewhere func(string) bool) string {
	gradle, _, _, _, err := gradleWrapper(dir)
	if err != nil {
		return ""
	}
	kotlin, kover := unidentified, unidentified
	if versions, err := gradlePlugins(ctx, dir, root, elsewhere); err == nil {
		named := func(tool string) string {
			if len(versions[tool]) == 0 {
				return unidentified
			}
			return strings.Join(slices.Sorted(maps.Keys(versions[tool])), "+")
		}
		kotlin, kover = named("kotlin"), named("kover")
	}
	return fmt.Sprintf("kotlin %s, gradle %s, kover %s, kover xml", kotlin, gradle, kover)
}

const (
	unidentified       = "unidentified"
	kotlinPluginPrefix = "org.jetbrains.kotlin."
	versionCatalog     = "gradle/libs.versions.toml"
	gradleProperties   = "gradle.properties"
)

// instrumentPlugins maps the plugin ids that decide which lines a report
// counts to the tool each one is.
var instrumentPlugins = map[string]string{
	kotlinPluginPrefix + "jvm":           "kotlin",
	kotlinPluginPrefix + "android":       "kotlin",
	kotlinPluginPrefix + "multiplatform": "kotlin",
	"org.jetbrains.kotlinx.kover":        "kover",
}

var (
	// scriptPlugin is a plugin a build script declares with a version: one in
	// double quotes, one in single quotes, or an expression. All three are empty
	// when it is none of them.
	scriptPlugin = regexp.MustCompile(`(?:\bkotlin\(\s*["']([\w.-]+)["']\s*\)|\bid\s*\(?\s*["']([\w.-]+)["']\s*\)?)` +
		`\s*\.?\s*version\b\s*\(?\s*(?:"([^"\n]*)"|'([^'\n]*)'|([\w.(]+))?`)
	// propertyName is an expression, or a whole double-quoted string, that only
	// names a property.
	propertyName = regexp.MustCompile(`^\$?\{?([A-Za-z_]\w*)\}?$`)
	// catalogAlias is a catalog plugin a build script references. A last
	// segment that opens a call is a method, not part of the alias.
	catalogAlias = regexp.MustCompile(`\blibs\.plugins\.([\w.]+)(\(?)`)
	// scriptComment matches string literals too, so that a // or /* inside one
	// does not open a comment.
	scriptComment  = regexp.MustCompile(`("(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*')|//[^\n]*|(?s:/\*.*?\*/)`)
	aliasSeparator = strings.NewReplacer("-", ".", "_", ".")
	pluginVersion  = regexp.MustCompile(`^[\w.+-]+$`)
)

// gradlePlugins reads the versions of each instrument plugin the component's
// build applies, by tool, from the files git lists under dir and elsewhere does
// not claim: its build scripts, and its own version catalog and
// gradle.properties. Gradle is not run, so a version declared any other way (a
// buildscript classpath, a catalog of another name) is not seen. A catalog
// entry no script references selects nothing, so it is left out.
func gradlePlugins(ctx context.Context, dir, root string, elsewhere func(string) bool) (map[string]map[string]bool, error) {
	listed, err := gitdiff.Tracked(ctx, dir)
	if err != nil {
		return nil, err
	}
	prefix, err := filepath.Rel(root, dir)
	if err != nil {
		return nil, err
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tree.Close() }()

	var scripts strings.Builder
	var catalog []byte
	var properties map[string]string
	for _, file := range listed {
		script := (strings.HasSuffix(file, ".gradle") || strings.HasSuffix(file, ".gradle.kts")) &&
			!slices.Contains(strings.Split(file, "/"), "build") // generated
		if !script && file != versionCatalog && file != gradleProperties {
			continue
		}
		name := path.Join(filepath.ToSlash(prefix), file)
		if elsewhere != nil && elsewhere(name) {
			continue
		}
		data, err := tree.ReadFile(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue // git still lists a file deleted from the tree
		}
		if err != nil {
			return nil, err
		}
		switch file {
		case versionCatalog:
			catalog = data
		case gradleProperties:
			properties = readProperties(data)
		default:
			scripts.WriteString(scriptComment.ReplaceAllString(string(data), "$1") + "\n")
		}
	}

	versions := map[string]map[string]bool{"kotlin": {}, "kover": {}}
	declare := func(id, version string) {
		tool, ok := instrumentPlugins[id]
		if !ok {
			return
		}
		if !pluginVersion.MatchString(version) {
			version = unidentified
		}
		versions[tool][version] = true
	}
	for _, m := range scriptPlugin.FindAllStringSubmatch(scripts.String(), -1) {
		id, version := m[2], m[3]+m[4]
		if m[1] != "" {
			id = kotlinPluginPrefix + m[1]
		}
		if m[5] != "" || strings.HasPrefix(m[3], "$") {
			version = ""
			if name := propertyName.FindStringSubmatch(m[3] + m[5]); name != nil {
				version = properties[name[1]]
			}
		}
		declare(id, version)
	}
	applied := map[string]bool{}
	for _, m := range catalogAlias.FindAllStringSubmatch(scripts.String(), -1) {
		alias := aliasSeparator.Replace(m[1])
		if m[2] != "" {
			alias = strings.TrimSuffix(alias, path.Ext(alias))
		}
		applied[alias] = true
	}
	return versions, catalogPlugins(catalog, applied, declare)
}

// catalogPlugins passes declare each [plugins] entry of a version catalog whose
// alias is applied, with an empty version for one that names no single version.
func catalogPlugins(data []byte, applied map[string]bool, declare func(id, version string)) error {
	var catalog struct {
		Versions map[string]any `toml:"versions"`
		Plugins  map[string]any `toml:"plugins"`
	}
	if _, err := toml.Decode(string(data), &catalog); err != nil {
		return err
	}
	for alias, entry := range catalog.Plugins {
		if !applied[aliasSeparator.Replace(alias)] {
			continue
		}
		switch e := entry.(type) {
		case string:
			id, version, _ := strings.Cut(e, ":")
			declare(id, version)
		case map[string]any:
			id, _ := e["id"].(string)
			version, _ := e["version"].(string)
			if ref, ok := e["version"].(map[string]any); ok {
				name, _ := ref["ref"].(string)
				version, _ = catalog.Versions[name].(string)
			}
			declare(id, version)
		}
	}
	return nil
}
