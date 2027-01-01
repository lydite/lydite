package coverage

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/contract"
)

const koverHeader = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<!DOCTYPE report PUBLIC "-//JACOCO//DTD Report 1.1//EN" "report.dtd">
`

// kover is a report over packages, each "p/q Name.kt nr:ci nr:ci".
func kover(entries ...string) string {
	var b strings.Builder
	b.WriteString(koverHeader + `<report name="r">`)
	for _, e := range entries {
		f := strings.Split(e, " ")
		b.WriteString(`<package name="` + f[0] + `"><class name="C" sourcefilename="` + f[1] + `"><method name="m" desc="()V" line="1"><counter type="LINE" missed="9" covered="9"/></method></class><sourcefile name="` + f[1] + `">`)
		for _, line := range f[2:] {
			nr, ci, _ := strings.Cut(line, ":")
			b.WriteString(`<line nr="` + nr + `" mi="0" ci="` + ci + `" mb="0" cb="0"/>`)
		}
		b.WriteString(`</sourcefile></package>`)
	}
	b.WriteString(`<counter type="LINE" missed="9" covered="9"/></report>`)
	return b.String()
}

// koverTree is a scan root holding a component at android, its files given
// relative to that directory.
func koverTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	for name, content := range files {
		file := filepath.Join(root, "android", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func measureKover(t *testing.T, files map[string]string) (Report, error) {
	t.Helper()
	var reports []string
	for name := range files {
		if strings.HasSuffix(name, ".xml") {
			reports = append(reports, name)
		}
	}
	slices.Sort(reports)
	return MeasureKover(context.Background(), koverTree(t, files), "android", reports, nil)
}

func mustMeasureKover(t *testing.T, files map[string]string) Report {
	t.Helper()
	rep, err := measureKover(t, files)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func sameHits(a, b LineHits) bool {
	return maps.EqualFunc(a, b, func(x, y map[int]int) bool { return maps.Equal(x, y) })
}

func noGaps(t *testing.T, g Gaps) {
	t.Helper()
	if len(g.Unreadable)+len(g.Unattributed)+len(g.Modules)+len(g.Silent) != 0 {
		t.Errorf("Gaps = %+v, want none", g)
	}
}

const (
	appReport  = "app/build/reports/kover/report.xml"
	libReport  = "lib/build/reports/kover/report.xml"
	rootReport = "build/reports/kover/report.xml"
)

func TestKoverReportsAreUnionedPerLine(t *testing.T) {
	rep := mustMeasureKover(t, map[string]string{
		"app/build.gradle.kts":             "",
		"app/src/main/kotlin/A.kt":         "@file:Suppress(\"package no\")\n\npackage `a`.b\n\nfun f() = 1\nfun g() = 2\n",
		"app/src/main/java/a/b/J.java":     "/* package x; */ package a.b;\nclass J {}\n",
		"app/src/test/kotlin/A.kt":         "package a.b\n\nfun f() = 1\n",
		appReport:                          kover("a/b A.kt 5:0 6:3", "a/b J.java 2:0"),
		"app/build/reports/kover/rDbg.xml": kover("a/b A.kt 5:2 6:0"),
		rootReport:                         kover("a/b A.kt 5:0 6:0"),
	})
	want := LineHits{
		"android/app/src/main/kotlin/A.kt":     {5: 2, 6: 3},
		"android/app/src/main/java/a/b/J.java": {2: 0},
	}
	if !sameHits(rep.Hits, want) || rep.Lines != (contract.LineCount{Covered: 2, Total: 3}) {
		t.Errorf("Hits = %v, Lines = %+v, want %v", rep.Hits, rep.Lines, want)
	}
	noGaps(t, rep.Gaps)
}

// Two modules hold a file of one name and package. Each module's own report
// is about its own file, and a merged report, which cannot tell them apart,
// is ignored once both are settled.
func TestKoverPrefersTheReportsOwnModule(t *testing.T) {
	files := map[string]string{
		"app/build.gradle.kts":        "",
		"lib/lib.gradle":              "",
		"app/src/main/kotlin/Main.kt": "package p\n\nfun a() = 1\n",
		"lib/src/main/kotlin/Main.kt": "package p\n\nfun b() = 1\n",
		appReport:                     kover("p Main.kt 3:1"),
		libReport:                     kover("p Main.kt 3:0"),
		rootReport:                    kover("p Main.kt 3:1"),
	}
	rep := mustMeasureKover(t, files)
	want := LineHits{"android/app/src/main/kotlin/Main.kt": {3: 1}, "android/lib/src/main/kotlin/Main.kt": {3: 0}}
	if !sameHits(rep.Hits, want) {
		t.Errorf("Hits = %v, want %v", rep.Hits, want)
	}
	noGaps(t, rep.Gaps)

	// With only the merged report's word for lib's file, the entry is named.
	delete(files, libReport)
	rep = mustMeasureKover(t, files)
	delete(want, "android/lib/src/main/kotlin/Main.kt")
	if !sameHits(rep.Hits, want) {
		t.Errorf("Hits = %v, want %v", rep.Hits, want)
	}
	if g := rep.Gaps.Unattributed; len(g) != 1 || !strings.Contains(g[0], "p/Main.kt: 2 files") ||
		!strings.Contains(g[0], "lib/src/main/kotlin/Main.kt") {
		t.Errorf("Unattributed = %q", g)
	}
}

// app compiles a generated Config.kt git does not list, of the name and package
// of lib's own. app's lines are not lib's, and leave lib's zeros standing.
func TestKoverCreditsAnotherModulesFileOnlyOnTheLinesItsOwnReportLists(t *testing.T) {
	const config, shared = "lib/src/main/kotlin/Config.kt", "lib/src/main/kotlin/Shared.kt"
	files := map[string]string{
		"app/build.gradle.kts": "",
		"lib/build.gradle.kts": "",
		config:                 "package p\n\nfun a() = 1\nfun b() = 1\n",
		shared:                 "package p\n\nfun c() = 1\n",
		appReport:              kover("p Config.kt 3:7 9:7", "p Shared.kt 3:2"),
		libReport:              kover("p Config.kt 3:0 4:0", "p Shared.kt 3:0"),
	}
	rep := mustMeasureKover(t, files)
	// app's tests reach lib's Shared.kt, and its report says so on lib's lines.
	want := LineHits{"android/" + config: {3: 0, 4: 0}, "android/" + shared: {3: 2}}
	if !sameHits(rep.Hits, want) {
		t.Errorf("Hits = %v, want %v", rep.Hits, want)
	}
	if g := rep.Gaps.Unattributed; len(g) != 1 || !strings.HasPrefix(g[0], "p/Config.kt: ") || !strings.Contains(g[0], "module app") {
		t.Errorf("Unattributed = %q, want app's Config.kt alone", g)
	}

	// With no report of lib's own, app's is the only word for its files.
	delete(files, libReport)
	rep = mustMeasureKover(t, files)
	want = LineHits{"android/" + config: {3: 7, 9: 7}, "android/" + shared: {3: 2}}
	if !sameHits(rep.Hits, want) {
		t.Errorf("Hits = %v, want %v", rep.Hits, want)
	}
	noGaps(t, rep.Gaps)
}

// A module's variants can list different lines for one file, and another
// module's report may aggregate any one of them or all.
func TestKoverCreditsAnotherModulesFileOnTheLinesOfAnyOneOfItsOwnReports(t *testing.T) {
	const file, debug = "lib/src/main/kotlin/A.kt", "lib/build/reports/kover/reportDebug.xml"
	for _, tc := range []struct {
		app      string
		want     map[int]int
		credited bool
	}{
		{"p A.kt 3:2", map[int]int{3: 2, 4: 0, 5: 0}, true},
		{"p A.kt 3:2 4:0", map[int]int{3: 2, 4: 0, 5: 0}, true},
		{"p A.kt 3:0 4:0 5:2", map[int]int{3: 0, 4: 0, 5: 2}, true},
		{"p A.kt 4:2 5:2", map[int]int{3: 0, 4: 0, 5: 0}, false},
	} {
		rep := mustMeasureKover(t, map[string]string{
			"app/build.gradle.kts": "",
			"lib/build.gradle.kts": "",
			file:                   "package p\n\nfun a() = 1\nfun b() = 1\nfun c() = 1\n",
			appReport:              kover(tc.app),
			libReport:              kover("p A.kt 3:0"),
			debug:                  kover("p A.kt 3:0 4:0"),
			"lib/build/reports/kover/reportRelease.xml": kover("p A.kt 3:0 5:0"),
		})
		if want := (LineHits{"android/" + file: tc.want}); !sameHits(rep.Hits, want) {
			t.Errorf("%s: Hits = %v, want %v", tc.app, rep.Hits, want)
		}
		if credited := len(rep.Gaps.Unattributed) == 0; credited != tc.credited {
			t.Errorf("%s: Unattributed = %q, want credited %v", tc.app, rep.Gaps.Unattributed, tc.credited)
		}
	}
}

// A file is silent when its nearest module is, so the root module no report
// mentions says nothing about a file of the reported app nested in it.
func TestKoverListsTheFilesOfAModuleNoReportMentions(t *testing.T) {
	files := map[string]string{
		"app/build.gradle.kts":                "",
		"app/src/main/kotlin/A.kt":            "package p\n\nfun a() = 1\n",
		"app/src/main/kotlin/Api.kt":          "package p\n\ninterface Api\n",
		"tools/Rule.kt":                       "package t\n",
		"tools/Rule.java":                     "package t;\n",
		"tools/a/Same.kt":                     "package t\n",
		"tools/b/Other.kt":                    "package t\n",
		"tools/c/Same.kt":                     "package t\n",
		"mobile/app/build.gradle.kts":         "",
		"mobile/app/src/main/kotlin/M.kt":     "package m\n",
		"testdata/probe/build.gradle.kts":     "",
		"testdata/probe/src/main/kotlin/P.kt": "package t\n",
		appReport:                             kover("p A.kt 3:1"),
	}
	rep, err := MeasureKover(context.Background(), koverTree(t, files), "android", []string{appReport}, func(file string) bool {
		return strings.HasPrefix(file, "android/mobile/") || strings.HasPrefix(file, "android/testdata/")
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"android"}; !slices.Equal(rep.Gaps.Modules, want) {
		t.Errorf("Modules = %v, want %v", rep.Gaps.Modules, want)
	}
	// Two of the files share a name on either side of a third's, so no order the
	// names are visited in lists them sorted.
	if want := []string{"android/tools/Rule.java", "android/tools/Rule.kt", "android/tools/a/Same.kt",
		"android/tools/b/Other.kt", "android/tools/c/Same.kt"}; !slices.Equal(rep.Gaps.Silent, want) {
		t.Errorf("Silent = %v, want %v", rep.Gaps.Silent, want)
	}
}

// A file another component owns or an exclude names is no candidate beside the
// component's own, and is still credited when it is the only one.
func TestKoverPrefersTheComponentsOwnFileToOneElsewhere(t *testing.T) {
	const own, sample = "src/main/kotlin/Main.kt", "samples/demo/src/main/kotlin/Main.kt"
	files := map[string]string{
		own:        "fun a() = 1\n",
		sample:     "fun b() = 1\n",
		rootReport: `<report name="r"><package name=""><sourcefile name="Main.kt"><line nr="1" ci="0"/></sourcefile></package></report>`,
	}
	for _, want := range []string{own, sample} {
		rep, err := MeasureKover(context.Background(), koverTree(t, files), "android", []string{rootReport}, func(file string) bool {
			return strings.HasPrefix(file, "android/samples/")
		})
		if err != nil {
			t.Fatal(err)
		}
		if hits := (LineHits{"android/" + want: {1: 0}}); !sameHits(rep.Hits, hits) {
			t.Errorf("Hits = %v, want %v", rep.Hits, hits)
		}
		noGaps(t, rep.Gaps)
		delete(files, own)
	}
}

func TestKoverNamesWhatItCannotAttribute(t *testing.T) {
	rep := mustMeasureKover(t, map[string]string{
		"app/build.gradle.kts":           "",
		"app/src/main/kotlin/A.kt":       "package p\n\nfun a() = 1\n",
		"app/src/debug/kotlin/Cfg.kt":    "package p\n\nfun c() = 1\n",
		"app/src/release/kotlin/Cfg.kt":  "package p\n\nfun c() = 2\n",
		"silent/build.gradle":            "",
		"silent/src/main/kotlin/S.kt":    "package s\n\nfun s() = 1\n",
		"tests/build.gradle":             "",
		"tests/src/test/kotlin/STest.kt": "package s\n",
		// Same name, another package, and a generated file nothing lists.
		appReport: kover("p A.kt 3:1", "p Cfg.kt 3:1", "other A.kt 3:1", "p Gen.kt 1:1 2:0"),
	})
	if want := (LineHits{"android/app/src/main/kotlin/A.kt": {3: 1}}); !sameHits(rep.Hits, want) || rep.Lines.Total != 1 {
		t.Errorf("Hits = %v, Lines = %+v, want %v", rep.Hits, rep.Lines, want)
	}
	var names []string
	for _, g := range rep.Gaps.Unattributed {
		name, _, _ := strings.Cut(g, ":")
		names = append(names, name)
	}
	if want := []string{"other/A.kt", "p/Gen.kt", "p/Cfg.kt"}; !slices.Equal(names, want) {
		t.Errorf("Unattributed names %v, want %v", names, want)
	}
	if want := []string{"android/silent"}; !slices.Equal(rep.Gaps.Modules, want) {
		t.Errorf("Modules = %v, want %v", rep.Gaps.Modules, want)
	}
}

func TestKoverLeavesAnUnreadableFileOutAndNamesIt(t *testing.T) {
	rep := mustMeasureKover(t, map[string]string{
		"src/main/kotlin/A.kt": "package p\n\nfun a() = 1\n",
		"src/main/kotlin/B.kt": "package p\n\nfun b( = {\n",
		rootReport:             kover("p A.kt 3:1", "p B.kt 3:0"),
	})
	if want := (LineHits{"android/src/main/kotlin/A.kt": {3: 1}}); !sameHits(rep.Hits, want) {
		t.Errorf("Hits = %v, want %v", rep.Hits, want)
	}
	if want := []string{"android/src/main/kotlin/B.kt"}; !slices.Equal(rep.Gaps.Unreadable, want) {
		t.Errorf("Unreadable = %v, want %v", rep.Gaps.Unreadable, want)
	}
}

func TestKoverHonoursACoverageExclusion(t *testing.T) {
	files := map[string]string{
		"src/main/kotlin/A.kt": `package p

// [lydite:exclude_from_coverage][run in another process]
fun a(): Int {
    return 1
}

fun b(): Int {
    // [lydite:exclude_from_coverage][covers nothing here]
    return 2
}
`,
		rootReport: kover("p A.kt 5:0 10:1"),
	}
	rep := mustMeasureKover(t, files)
	const file = "android/src/main/kotlin/A.kt"
	if rep.Lines != (contract.LineCount{Covered: 1, Total: 1}) || !maps.Equal(rep.Hits[file], map[int]int{10: 1}) ||
		!maps.Equal(rep.Executed[file], map[int]int{5: 0, 10: 1}) {
		t.Errorf("Lines = %+v, Hits = %v, Executed = %v", rep.Lines, rep.Hits, rep.Executed)
	}
	if want := []string{file + ":9"}; !slices.Equal(rep.Unused, want) {
		t.Errorf("Unused = %v, want %v", rep.Unused, want)
	}

	files["src/main/kotlin/A.kt"] = "package p\n\n// [lydite:exclude_from_coverage]\nfun a() = 1\n"
	if _, err := measureKover(t, files); err == nil || !strings.Contains(err.Error(), "needs a reason") {
		t.Errorf("err = %v, want the declaration with no reason refused", err)
	}
}

func TestKoverRefusesAReportItCannotReadWhole(t *testing.T) {
	whole := kover("p A.kt 3:1")
	for name, report := range map[string]string{
		"empty":       "",
		"cut short":   whole[:len(whole)-20],
		"not a kover": `<testsuite><package name="p"/></testsuite>`,
		"no number":   strings.Replace(whole, `ci="1"`, `ci="many"`, 1),
		"an entity":   strings.Replace(koverHeader, `"report.dtd"`, `"report.dtd" [<!ENTITY x SYSTEM "file:///etc/hostname">]`, 1) + `<report name="&x;"/>`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := measureKover(t, map[string]string{
				"src/main/kotlin/A.kt": "package p\n\nfun a() = 1\n",
				appReport:              whole,
				rootReport:             report,
			})
			if err == nil || !strings.Contains(err.Error(), "android/"+rootReport) {
				t.Errorf("err = %v, want one naming the report", err)
			}
		})
	}
}

func TestThePackageOfASourceFileIsReadFromItsHeader(t *testing.T) {
	for src, want := range map[string]string{
		"package a.b.c\n":           "a.b.c",
		"package a . `in`.c // x\n": "a.in.c",
		"// package no\n/* package no */\n@file:JvmName(\"package no\")\npackage yes\n": "yes",
		"@file:JvmName(\"X\") package x;import y":                                       "x",
		"fun f() = \"\"\"\npackage no\n\"\"\"\nval `package x` = '\"'\n":                "",
		"import a.b\n": "",
	} {
		root := koverTree(t, map[string]string{"A.kt": src})
		got, err := newKoverReader(filepath.Join(root, "android"), "", nil, nil).packageOf("A.kt")
		if err != nil || got != want {
			t.Errorf("packageOf(%q) = %q, %v, want %q", src, got, err, want)
		}
	}
}

// An answer beside an error is the empty one, so a caller that drops the error
// reads neither a package nor a measured file.
func TestASourceFileThatCannotBeReadDeclaresNothing(t *testing.T) {
	root := koverTree(t, map[string]string{"A.kt": "// [lydite:exclude_from_coverage]\nfun a() = 1\n"})
	k := newKoverReader(filepath.Join(root, "android"), "android", []string{"A.kt"}, nil)
	if pkg, err := k.packageOf("Gone.kt"); pkg != "" || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("packageOf = %q, %v, want no package and the missing file", pkg, err)
	}
	if _, ok, err := k.exclusions("A.kt", "android/A.kt"); ok || err == nil {
		t.Errorf("exclusions = %v, %v, want the declaration with no reason refused", ok, err)
	}
}

func TestAKoverReportNameCannotDrawItsOwnLine(t *testing.T) {
	const name = "build/reports/kover/report\nforged.xml"
	_, malformed := measureKover(t, map[string]string{name: "<"})
	_, missing := MeasureKover(context.Background(), koverTree(t, map[string]string{"a.txt": ""}), "android", []string{name}, nil)
	for _, err := range []error{malformed, missing} {
		if err == nil || strings.Contains(err.Error(), "\n") || !strings.Contains(err.Error(), `report\nforged.xml`) {
			t.Errorf("err = %q, want the name quoted", err)
		}
	}

	// A source file git lists and nothing can read, its directory named by the
	// change's author: a link to a directory.
	root := koverTree(t, map[string]string{appReport: kover("p A.kt 3:1"), "src\nforged/keep.txt": ""})
	if err := os.Symlink(".", filepath.Join(root, "android", "src\nforged", "A.kt")); err != nil {
		t.Fatal(err)
	}
	_, err := MeasureKover(context.Background(), root, "android", []string{appReport}, nil)
	if err == nil || strings.Contains(err.Error(), "\n") || !strings.Contains(err.Error(), `src\nforged/A.kt`) {
		t.Errorf("err = %q, want the source path quoted", err)
	}
}
