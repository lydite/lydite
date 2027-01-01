package runner

import (
	"context"
	"io"
	"os"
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
}

func TestGradleProducer(t *testing.T) {
	const script = `plugins {
    // kotlin("jvm") version "1.0.0"
    kotlin("jvm") version "2.2.21"
    id("org.jetbrains.kotlinx.kover") version "0.9.11"
    kotlin("plugin.serialization") version "2.2.21" apply false
}
dependencies { testImplementation(kotlin("test")) }
`
	const catalog = `[versions]
kotlin = "2.2.21"
[plugins]
kotlin-jvm = { id = "org.jetbrains.kotlin.jvm", version.ref = "kotlin" }
kover = "org.jetbrains.kotlinx.kover:0.9.11"
`
	const want = "kotlin 2.2.21, gradle 8.14.9, kover 0.9.11, kover xml"
	producer := func(files map[string]string) string {
		dir := wrapper(t, "distributionUrl=https\\://example.test/gradle-8.14.9-all.zip\n")
		for name, content := range files {
			writeFiles(t, dir, name)
			if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return registry[GradleKotlin].Producer(dir, dir, "", "")
	}
	for name, file := range map[string][2]string{
		"literal": {"app/build.gradle.kts", script},
		"groovy":  {"settings.gradle", "id 'org.jetbrains.kotlin.android' version '2.2.21'\nid \"org.jetbrains.kotlinx.kover\" version \"0.9.11\"\n"},
		"catalog": {"gradle/libs.versions.toml", catalog},
	} {
		at, content := file[0], file[1]
		if got := producer(map[string]string{at: content}); got != want {
			t.Errorf("%s: producer = %q, want %q", name, got, want)
		}
		for _, bump := range [][2]string{{"2.2.21", "2.3.0"}, {"0.9.11", "0.9.12"}} {
			got := producer(map[string]string{at: strings.ReplaceAll(content, bump[0], bump[1])})
			if got == want || got == "" {
				t.Errorf("%s bumped to %s: producer = %q", name, bump[1], got)
			}
		}
	}
	for name, files := range map[string]map[string]string{
		"nothing declared": nil,
		"no Kover version": {"build.gradle.kts": `kotlin("jvm") version "2.2.21"`},
		"a property":       {"build.gradle.kts": script, "app/build.gradle.kts": `kotlin("android") version kotlinVersion`},
		"an interpolation": {"build.gradle.kts": script, "app/build.gradle": `id "org.jetbrains.kotlinx.kover" version "$koverVersion"`},
		"a missing ref":    {"gradle/libs.versions.toml": strings.Replace(catalog, `kotlin = "2.2.21"`, "", 1)},
		"a broken catalog": {"build.gradle.kts": script, "gradle/libs.versions.toml": "["},
	} {
		if got := producer(files); got != "" {
			t.Errorf("%s: producer = %q, want nothing", name, got)
		}
	}
	if got := registry[GradleKotlin].Producer(t.TempDir(), "", "", ""); got != "" {
		t.Errorf("producer without a wrapper = %q, want nothing", got)
	}
}
