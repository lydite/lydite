package runner

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"lydite/lydite/internal/executil"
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

// buildGradle runs the project's own wrapper. lydite's flags follow the declared
// args, so a declared duplicate cannot win: no daemon (Gradle's or Kotlin's)
// outlives the run, and nothing is answered from a cache. --rerun is an option
// of the task it follows, so each test task carries its own.
func buildGradle(variant Variant, args []string, g Gradle) (Invocation, bool) {
	inv := Invocation{
		Name: "./gradlew",
		Args: append(append([]string{}, args...),
			"--no-daemon", "-Pkotlin.compiler.execution.strategy=in-process", "--no-build-cache"),
		OwnProcessGroup: true,
	}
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
	inv.JUnitReports = orDefault(g.JUnitReports, "**/build/test-results/*/TEST-*.xml")
	if variant == Instrumented {
		inv.Args = append(inv.Args, orDefault(g.CoverageTasks, "koverXmlReport")...)
		inv.CoverageReports = orDefault(g.CoverageReports, "**/build/reports/kover/report*.xml")
	}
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
	m := distributionVersion.FindStringSubmatch(props["distributionUrl"])
	if m == nil {
		return "", 0, 0, false, fmt.Errorf("%s names no Gradle version in distributionUrl", wrapperProperties)
	}
	major, _ = strconv.Atoi(m[2])
	minor, _ = strconv.Atoi(m[3])
	return m[1], major, minor, props["distributionSha256Sum"] != "", nil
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
		return fmt.Errorf("the Gradle wrapper runs %s, and lydite needs 7.6 or later", version)
	}
	return nil
}

// gradleProducer names the Kotlin compiler and Kover plugin the build declares,
// the wrapper's Gradle and the report format Kover writes, or nothing when any
// version cannot be identified.
func gradleProducer(dir string) string {
	gradle, _, _, _, err := gradleWrapper(dir)
	if err != nil {
		return ""
	}
	kotlin, kover := gradlePlugins(dir)
	out := both(both(join("kotlin", kotlin), join("gradle", gradle)), join("kover", kover))
	if out == "" {
		return ""
	}
	return out + ", kover xml"
}

const (
	koverPlugin        = "org.jetbrains.kotlinx.kover"
	kotlinPluginPrefix = "org.jetbrains.kotlin."
	versionCatalog     = "gradle/libs.versions.toml"
)

var (
	// scriptPlugin is a Kotlin or Kover plugin a build script declares with a
	// version. The version groups are empty when it is not a literal.
	scriptPlugin = regexp.MustCompile(`(?:\bkotlin\(\s*["']([\w.-]+)["']\s*\)|\bid\s*\(?\s*["'](org\.jetbrains\.kotlin\.[\w.-]+|org\.jetbrains\.kotlinx\.kover)["']\s*\)?)` +
		`\s*\.?\s*version\b\s*\(?\s*(?:"([^"\n$]*)"|'([^'\n]*)')?`)
	lineComment   = regexp.MustCompile(`(?m)^\s*//.*$`)
	pluginVersion = regexp.MustCompile(`^[\w.+-]+$`)
)

// gradlePlugins reads the Kotlin and Kover plugin versions from the build
// scripts and version catalog under dir, several of one joined. One is empty
// when none is declared or a declaration of it is not a literal. Gradle is not
// run, so a version declared any other way (a buildscript classpath, a
// property, a catalog of another name) is not seen.
func gradlePlugins(dir string) (kotlin, kover string) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", ""
	}
	defer func() { _ = root.Close() }()
	files, _, err := matchReports(root, []string{"**/*.gradle", "**/*.gradle.kts", versionCatalog})
	if err != nil {
		return "", ""
	}
	versions := map[bool]map[string]bool{false: {}, true: {}} // keyed by "is Kover"
	unknown := map[bool]bool{}
	declare := func(id, version string) {
		isKover := id == koverPlugin
		if !isKover && !strings.HasPrefix(id, kotlinPluginPrefix) {
			return
		}
		if !pluginVersion.MatchString(version) {
			unknown[isKover] = true
			return
		}
		versions[isKover][version] = true
	}
	for _, file := range files {
		if slices.Contains(strings.Split(file, "/"), "build") {
			continue // generated
		}
		data, err := root.ReadFile(file)
		if err != nil {
			return "", ""
		}
		if file == versionCatalog {
			if err := catalogPlugins(data, declare); err != nil {
				return "", ""
			}
			continue
		}
		for _, m := range scriptPlugin.FindAllStringSubmatch(lineComment.ReplaceAllString(string(data), ""), -1) {
			id := m[2]
			if m[1] != "" {
				id = kotlinPluginPrefix + m[1]
			}
			declare(id, m[3]+m[4])
		}
	}
	named := func(isKover bool) string {
		if unknown[isKover] {
			return ""
		}
		return strings.Join(slices.Sorted(maps.Keys(versions[isKover])), "+")
	}
	return named(false), named(true)
}

// catalogPlugins passes declare each [plugins] entry of a version catalog, with
// an empty version for one that names no single version.
func catalogPlugins(data []byte, declare func(id, version string)) error {
	var catalog struct {
		Versions map[string]any `toml:"versions"`
		Plugins  map[string]any `toml:"plugins"`
	}
	if _, err := toml.Decode(string(data), &catalog); err != nil {
		return err
	}
	for _, entry := range catalog.Plugins {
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
