package runner

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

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

// gradleProducer names Kotlin, the wrapper's Gradle and the report format Kover
// writes, or nothing when the Gradle version cannot be read.
func gradleProducer(dir string) string {
	version, _, _, _, err := gradleWrapper(dir)
	if err != nil {
		return ""
	}
	return "kotlin, " + join("gradle", version) + ", kover xml"
}
