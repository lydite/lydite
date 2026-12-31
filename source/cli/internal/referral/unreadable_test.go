package referral

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/executil"
)

// A Kotlin file that parses at the base and not at HEAD is referred even where
// an exemption covers it, at its own path or across a rename. One that is
// readable, new, deleted or unreadable on both sides is not, and neither is a
// file that is not Kotlin.
func TestAKotlinFileThatBecomesUnreadableIsReferred(t *testing.T) {
	const (
		readable = "package a\n\nfun f() {\n    g()\n}\n\nfun h() {\n    g()\n}\n"
		broken   = readable + "\nclass A { val x = 1 }\n"
		misread  = "@A\nprivate fun String.k() {\n    g()\n}\n\nfun h() = 1\n"
	)
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		r := executil.RunQuietEnv(context.Background(), dir, []string{
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		}, "git", args...)
		if !r.Ok() {
			t.Fatalf("git %v: %v: %s", args, r.Err, r.Stderr)
		}
		return strings.TrimSpace(r.Output)
	}
	write := func(files map[string]string) {
		t.Helper()
		for name, src := range files {
			p := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		git("add", "-A")
		git("commit", "-qm", "c")
	}

	git("init", "-q")
	write(map[string]string{
		"src/Broken.kt": readable, "src/[id].kt": readable, "src/Emptied.kt": readable,
		"src/Old.kt": readable + "// old\n", "src/Edited.kt": readable, "src/Deleted.kt": "fun only() = 1\n",
		"src/Always.kt": broken, "build.gradle.kts": readable,
	})
	base := git("rev-parse", "HEAD")
	git("mv", "src/Old.kt", "src/New.kt")
	git("rm", "-q", "src/Deleted.kt")
	write(map[string]string{
		"src/Broken.kt": broken, "src/[id].kt": misread, "src/Emptied.kt": "",
		"src/New.kt": broken + "// old\n", "src/Edited.kt": readable + "\nfun i() = 1\n",
		"src/Always.kt": broken + "\nfun i() = 1\n", "src/Added.kt": "class A { val x = 1 }\n",
		"build.gradle.kts": broken,
	})

	// Run from a subdirectory: the paths are the repository's whatever dir is.
	ch, err := Changes(context.Background(), filepath.Join(dir, "src"), base)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"src/Broken.kt", "src/New.kt", "src/[id].kt"}
	if !slices.Equal(ch.Unreadable, want) {
		t.Fatalf("Unreadable = %v, want %v", ch.Unreadable, want)
	}

	d := Decide(ch, File{Exemptions: []Exemption{{Name: "all", Reason: "r", Paths: []string{"**"}}}}, Evidence{})
	var vetoed []string
	for _, dq := range d.Disqualifications {
		if dq.Kind == "source became unreadable" {
			vetoed = append(vetoed, dq.Path)
		}
	}
	if !d.Referred || !slices.Equal(vetoed, want) {
		t.Errorf("Referred = %v over %v, want a referral over %v", d.Referred, vetoed, want)
	}
}

// A Kotlin file in any Gradle test source set is a test path, so deleting one
// is tests removed. The same directory names mean nothing for other files.
func TestKotlinTestSourceSetsAreTestPaths(t *testing.T) {
	for p, want := range map[string]bool{
		"src/test/kotlin/A.kt":            true,
		"app/src/androidTest/kotlin/A.kt": true,
		"src/jvmTest/kotlin/A.kt":         true,
		"src/commonTest/kotlin/A.kt":      true,
		"src/main/kotlin/A.kt":            false,
		"src/abTest/variant.ts":           false,
	} {
		if got := IsTestPath(p); got != want {
			t.Errorf("IsTestPath(%q) = %v, want %v", p, got, want)
		}
	}
}

// pytest's file names are test paths for Python source and nothing else.
func TestPytestFileNamesAreTestPaths(t *testing.T) {
	for p, want := range map[string]bool{
		"pkg/test_pay.py":    true,
		"pkg/pay_test.py":    true,
		"pkg/pay.py":         false,
		"pkg/test_data.json": false,
	} {
		if got := IsTestPath(p); got != want {
			t.Errorf("IsTestPath(%q) = %v, want %v", p, got, want)
		}
	}
}

// A pytest file outside any test directory is tests removed when it is deleted
// or replaced by an entry of another type, and so is a test renamed into a
// bench target.
func TestRemovingATestByNameOrIntoBenchesRefers(t *testing.T) {
	for name, ch := range map[string]Change{
		"deleted":      {Deleted: []string{"pkg/test_pay.py"}},
		"type changed": {TypeChanged: []string{"pkg/test_pay.py"}},
		"into benches": {Renamed: []Rename{{From: "tests/pay.rs", To: "benches/pay.rs"}}},
	} {
		d := Disqualifications(ch, Disqualifiers{})
		if len(d) != 1 || d[0].Kind != "tests removed" {
			t.Errorf("%s: got %+v, want tests removed", name, d)
		}
	}
}

// A Kotlin test replaced by a submodule or a symlink is unreadable and its tests
// removed, though git reports a type change and no deletion. The symlink's
// target is one the grammar would read as Kotlin.
func TestAKotlinTestReplacedByAnotherEntryTypeIsReferred(t *testing.T) {
	const p, linked = "src/test/kotlin/A.kt", "src/test/kotlin/B.kt"
	ctx := context.Background()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		r := executil.RunQuietEnv(ctx, dir, []string{
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		}, "git", args...)
		if !r.Ok() {
			t.Fatalf("git %v: %v: %s", args, r.Err, r.Stderr)
		}
		return strings.TrimSpace(r.Output)
	}
	git("init", "-q")
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0o750); err != nil {
		t.Fatal(err)
	}
	src := "class A {\n    @Test\n    fun f() {\n        g()\n    }\n}\n"
	for _, name := range []string{p, linked} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("commit", "-qm", "c")
	base := git("rev-parse", "HEAD")
	if err := os.Remove(filepath.Join(dir, linked)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("x", filepath.Join(dir, linked)); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("update-index", "--cacheinfo", "160000,"+base+","+p)
	git("commit", "-qm", "c")

	ch, err := Changes(ctx, dir, base)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{p, linked}; !slices.Equal(ch.Unreadable, want) {
		t.Errorf("Unreadable = %v, want %v", ch.Unreadable, want)
	}
	var kinds []string
	for _, dq := range Disqualifications(ch, Disqualifiers{}) {
		kinds = append(kinds, dq.Kind+": "+dq.Path)
	}
	slices.Sort(kinds)
	if want := []string{
		"source became unreadable: " + p, "source became unreadable: " + linked,
		"tests removed: " + p, "tests removed: " + linked,
	}; !slices.Equal(kinds, want) {
		t.Errorf("disqualifications = %q, want %q", kinds, want)
	}
}

// A submodule named like a Kotlin file is not one. A blob git cannot read is an
// error, never an empty or a readable file.
func TestReadingKotlinBlobs(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		r := executil.RunQuietEnv(ctx, dir, []string{
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		}, "git", args...)
		if !r.Ok() {
			t.Fatalf("git %v: %v: %s", args, r.Err, r.Stderr)
		}
		return strings.TrimSpace(r.Output)
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "A.kt"), []byte("fun f() = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "A.kt")
	git("commit", "-qm", "c")
	base := git("rev-parse", "HEAD")
	git("update-index", "--add", "--cacheinfo", "160000,"+base+",Sub.kt")
	git("commit", "-qm", "c")

	ch, err := Changes(ctx, dir, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Unreadable) != 0 {
		t.Errorf("Unreadable = %v, want none", ch.Unreadable)
	}

	id := git("rev-parse", "HEAD:A.kt")
	if err := os.Remove(filepath.Join(dir, ".git", "objects", id[:2], id[2:])); err != nil {
		t.Fatal(err)
	}
	if _, err := readFiles(ctx, dir, "HEAD", []string{"A.kt"}); err == nil {
		t.Error("readFiles over a missing blob succeeded, want an error")
	}
}

// An answer that ends with a blob's last byte, without the line break git writes
// after it, is truncated.
func TestAnAnswerCutAtTheEndOfABlobIsAnError(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\ncase $1 in\nls-tree) printf '100644 blob abc\\tA.kt\\000' ;;\n*) printf 'abc blob 3\\nxyz' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil { // #nosec G306 -- a stand-in git has to be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if _, err := readFiles(context.Background(), t.TempDir(), "HEAD", []string{"A.kt"}); err == nil || !strings.Contains(err.Error(), "truncated answer") {
		t.Errorf("error %v, want a truncated answer", err)
	}
}

// The tree refers a disabled or removed Kotlin test in the spellings no single
// diff line shows, and leaves alone what is on no test path or did not change.
func TestAKotlinAnnotationIsComparedThroughTheTree(t *testing.T) {
	const (
		tests   = "src/test/kotlin/"
		imports = "import org.junit.*\nimport org.junit.Ignore as Skip\nimport org.junit.jupiter.api.Disabled as Slow\nimport org.junit.jupiter.api.Test as Case\n\n"
	)
	// file is a class whose one function carries annotations.
	file := func(annotations string) string {
		return imports + "class A {\n" + annotations + "    fun f() {\n        g()\n    }\n}\n"
	}
	bare := file("")
	// overloads and extensions are two functions sharing a name, the first and
	// second carrying the given annotations.
	overloads := func(first, second string) string {
		return imports + "class A {\n" + first + "    fun f() {}\n" + second + "    fun f(x: Int) {}\n}\n"
	}
	extensions := func(first, second string) string {
		return imports + first + "fun String.f() {}\n" + second + "fun Int.f() {}\n"
	}
	// pair is a class holding two members as written, and nested one holding a
	// function beside a companion object's of the same signature.
	pair := func(first, second string) string {
		return imports + "class A {\n" + first + second + "}\n"
	}
	nested := func(outer, inner string) string {
		return pair(outer+"    fun f() {}\n", "    companion object {\n"+inner+"    fun f() {}\n    }\n")
	}
	// entity is a Room entity whose one property carries annotations, in a file
	// that imports a test framework too.
	entity := func(annotations string) string {
		return "import androidx.room.Ignore\nimport org.junit.*\n\nclass User {\n    " + annotations + "val isSelected: Boolean = false\n}\n"
	}
	const broken = "class B { val x = 1 }\n"
	// under is a test file with the given header, and lost one whose header the
	// parser cannot read.
	under := func(header string) string {
		return header + "\n\nclass A {\n    @Test\n    fun f() {\n        g()\n    }\n}\n"
	}
	lost := func(header string) string { return "@@file\n" + header }
	const (
		junit4, junit5, acme = "import org.junit.Test", "import org.junit.jupiter.api.Test", "import com.acme.Test"
		star4, star5         = "import org.junit.*", "import org.junit.jupiter.api.*"
	)
	// aliased is a test under @Slow, in a file with the given lines above it.
	aliased := func(above, annotations string) string {
		return above + "\nclass A {\n" + annotations + "    fun f() {}\n}\n"
	}
	const (
		fixtures = "src/testFixtures/kotlin/"
		testCase = "typealias Case = org.junit.Test\n"
		nopCase  = "typealias Case = com.acme.Nop\n"
	)
	const oneLine = "    @Case\n    fun f() = g()\n"
	group := func(name string) string { return file("    @[\n        " + name + "\n    ]\n") }
	// named is a file the grammar refuses, whose imports give Ignore two more
	// names, and whose one test carries annotations.
	named := func(annotations string) string {
		return "import org.junit.Ignore as Übé\nimport org.junit.Ignore as `not now`\n" + file(annotations) + broken
	}
	// testng is a test whose annotation spans lines, with the given argument lines.
	testng := func(arguments string) string {
		return "import org.testng.annotations.Test\n\nclass A {\n    @Test(\n        groups = [\"pay\"],\n" + arguments + "    )\n    fun f() {\n    }\n}\n"
	}
	const off, on = "        enabled = false,\n", "        enabled = true,\n"
	disabled, removed := "test disabled", "tests removed"
	cases := []struct {
		name, from, to, before, after string
		want                          []string
	}{
		{"alias", tests, tests, bare, file("    @Slow\n"), []string{disabled}},
		{"alias removed", tests, tests, file("    @Case\n"), bare, []string{removed}},
		{"import turned into an alias", tests, tests,
			strings.Replace(file("    @Slow\n"), "api.Disabled", "api.Tag", 1), file("    @Slow\n"), []string{disabled}},
		{"group added", tests, tests, bare, group("Ignore"), []string{disabled}},
		{"group removed", tests, tests, group("Test"), bare, []string{removed}},
		{"test replaced in a group", tests, tests, group("Test"), group("Ignore"), []string{disabled, removed}},
		{"backticks", tests, tests, bare, file("    @`Ignore`\n"), []string{disabled}},
		{"spaced dots", tests, tests, bare, file("    @org . junit . Ignore\n"), []string{disabled}},
		{"renamed file", tests + "old/", tests, group("Test"), bare, []string{removed}},
		{"renamed file unchanged", tests + "old/", tests, group("Test"), group("Test"), nil},
		{"new file", "", tests, "", file("    @Slow\n"), []string{disabled}},
		{"ignore in an instrumented variant test set", "src/androidTestDebug/kotlin/", "src/androidTestDebug/kotlin/", bare, file("    @Ignore\n"), []string{disabled}},
		{"ignore in a variant test set", "src/testDebug/kotlin/", "src/testDebug/kotlin/", bare, file("    @Ignore\n"), []string{disabled}},
		{"disabled off a test path", "src/main/kotlin/", "src/main/kotlin/", bare, file("    @Slow\n"), []string{disabled}},
		{"ignore off a test path", "src/smoke/kotlin/", "src/smoke/kotlin/", bare, file("    @Skip\n"), []string{disabled}},
		{"room ignore in a production set", "app/src/main/java/", "app/src/main/java/", entity(""), entity("@Ignore "), nil},
		{"room ignore in a fixture variant", "src/testFixturesDebug/kotlin/", "src/testFixturesDebug/kotlin/", entity(""), entity("@Ignore "), nil},
		{"room ignore in a test set", tests, tests, entity(""), entity("@Ignore "), nil},
		{"room ignore in an unreadable file", tests, tests, entity("") + broken, entity("@Ignore ") + broken, nil},
		{"ignore in an unreadable file", tests, tests, bare + broken, file("    @Ignore\n") + broken, []string{disabled}},
		{"backticks in an unreadable file", tests, tests, named(""), named("    @`Ignore`\n"), []string{disabled}},
		{"spaced dots in an unreadable file", tests, tests, named(""), named("    @org . junit . Ignore\n"), []string{disabled}},
		{"non-ASCII alias in an unreadable file", tests, tests, named(""), named("    @Übé\n"), []string{disabled}},
		{"backticked alias in an unreadable file", tests, tests, named(""), named("    @[Case `not now`]\n"), []string{disabled}},
		{"one of two aliased tests deleted in an unreadable file", tests, tests,
			pair(oneLine, "    @Case\n    fun h() = g()\n") + broken, pair(oneLine, "") + broken, []string{removed}},
		{"test switched off by an argument", tests, tests, testng(""), testng(off), []string{disabled, removed}},
		{"test switched from on to off", tests, tests, testng(on), testng(off), []string{disabled, removed}},
		{"test switched on by an argument", tests, tests, testng(""), testng(on), nil},
		{"argument switching a test off removed", tests, tests, testng(off), testng(""), nil},
		{"import moved from room to junit", tests, tests, entity("@Ignore "),
			strings.Replace(entity("@Ignore "), "androidx.room.Ignore", "org.junit.Ignore", 1), []string{disabled}},
		{"import moved from junit to room", tests, tests,
			strings.Replace(entity("@Ignore "), "androidx.room.Ignore", "org.junit.Ignore", 1), entity("@Ignore "), nil},
		{"fixture variant deleted", "src/testFixturesDebug/kotlin/", "", entity(""), "", nil},
		{"variant test deleted", "src/testDebug/kotlin/", "", bare, "", []string{removed}},
		{"test off a test path", "src/main/kotlin/", "src/main/kotlin/", group("Test"), bare, nil},
		{"alias moved between overloads", tests, tests,
			overloads("    @Slow\n", ""), overloads("", "    @Slow\n"), []string{disabled}},
		{"alias moved between extension receivers", tests, tests,
			extensions("@Slow\n", ""), extensions("", "@Slow\n"), []string{disabled}},
		{"alias moved between type-parameter bounds", tests, tests,
			pair("    @Slow\n    fun <T : A> f() {}\n", "    fun <T : B> f() {}\n"),
			pair("    fun <T : A> f() {}\n", "    @Slow\n    fun <T : B> f() {}\n"), []string{disabled}},
		{"test moved between type constraints", tests, tests,
			pair("    @Case\n    fun <T> f(x: T) where T : A {}\n", "    fun <T> f(x: T) where T : B {}\n"),
			pair("    fun <T> f(x: T) where T : A {}\n", "    @Case\n    fun <T> f(x: T) where T : B {}\n"), []string{removed}},
		{"alias moved between names differing in spaces", tests, tests,
			pair("    @Slow\n    fun `f g`() {}\n", "    fun `fg`() {}\n"),
			pair("    fun `f g`() {}\n", "    @Slow\n    fun `fg`() {}\n"), []string{disabled}},
		{"alias moved into a companion object", tests, tests,
			nested("    @Slow\n", ""), nested("", "    @Slow\n"), []string{disabled}},
		{"declaration under an alias deleted", tests, tests,
			pair("    @Slow\n    fun f() {}\n", "    fun h() {}\n"), pair("    @Slow\n", "    fun h() {}\n"), []string{disabled}},
		{"alias uncommented", tests, tests,
			file("    /*\n    @Slow\n    */\n"), file("    @Slow\n"), []string{disabled}},
		{"body and neighbouring annotation edited", tests, tests,
			file("    @Slow\n    @Case\n"), strings.Replace(file("    @Slow\n    @Tag(\"x\")\n    @Case\n"), "f() {", "f() = run {", 1), nil},
		{"test added above another", tests, tests,
			pair(oneLine, "    @Case\n    fun h() = g()\n"), pair(oneLine+"    @Case\n    fun i() = g()\n", "    @Case\n    fun h() = g()\n"), nil},
		{"enabled", tests, tests, file("    @Slow\n"), bare, nil},
		{"test added", tests, tests, bare, group("Test"), nil},
		{"test import moved to another annotation", tests, tests, under(junit5), under(acme), []string{removed}},
		{"test import moved to another annotation by alias", tests, tests, under(junit5), under("import com.acme.Nop as Test"), []string{removed}},
		{"test import moved between unknown annotations", tests, tests, under(acme), under("import com.evil.Test"), []string{removed}},
		{"test import dropped", tests, tests, under("package a\n" + junit5), under("package a"), []string{removed}},
		{"test package moved to another", tests, tests, under(star5), under("import com.acme.*"), []string{removed}},
		{"unknown import added over a test package", tests, tests, under(star5), under(star5 + "\n" + acme), []string{removed}},
		{"test import widened to its package", tests, tests, under(junit5), under(star5), []string{removed}},
		{"test import moved in an unreadable file", tests, tests, under(junit5) + broken, under(acme) + broken, []string{removed}},
		{"test import moved under a lost header", tests, tests, under(lost(junit5)), under(lost(acme)), []string{removed}},
		{"test import moved off a test path", "src/main/kotlin/", "src/main/kotlin/", under(junit5), under(acme), nil},
		{"junit 4 import moved to 5", tests, tests, under(junit4), under(junit5), nil},
		{"junit 4 package moved to 5", tests, tests, under(star4), under(star5), nil},
		{"junit 4 import moved to 5 in an unreadable file", tests, tests, under(junit4) + broken, under(junit5) + broken, nil},
		{"test package narrowed to an import", tests, tests, under(star5), under(junit5), nil},
		{"unknown test import moved to junit", tests, tests, under(acme), under(junit5), nil},
		{"unrelated import added", tests, tests, under(junit5), under("import java.util.*\n" + junit5), nil},
		{"annotation class nested under a test's name", tests, tests, under(junit5),
			strings.Replace(under(junit5), "class A {\n", "class A {\n    annotation class Test\n", 1), []string{removed}},
		{"ignore beside an imported function of its name", tests, tests, "import helpers.Ignore\n" + bare,
			"import helpers.Ignore\n" + file("    @Ignore\n"), []string{disabled}},
		{"ignore under a lost header", tests, tests, lost("import org.junit.Ignore\n") + aliased("", ""),
			lost("import org.junit.Ignore\n") + aliased("", "    @Ignore\n"), []string{disabled}},
		{"import moved from room to junit under a lost header", tests, tests, lost("import androidx.room.Ignore\n") + aliased("", "    @Ignore\n"),
			lost("import org.junit.Ignore\n") + aliased("", "    @Ignore\n"), []string{disabled}},
		{"typealias for a disabling annotation", tests, tests, aliased("", ""),
			aliased("typealias Slow = org.junit.jupiter.api.Disabled\n", "    @Slow\n"), []string{disabled}},
		{"typealias for a disabling annotation, unused", "src/main/kotlin/", "src/main/kotlin/", aliased("", ""),
			aliased("import org.junit.jupiter.api.Disabled as Off\ntypealias Slow =\n    Off\n", ""), []string{disabled}},
		{"typealias in place before it is used", tests, tests, aliased("import org.junit.*\ntypealias Slow = Ignore\n", ""),
			aliased("import org.junit.*\ntypealias Slow = Ignore\n", "    @Slow\n"), []string{disabled}},
		{"reversed typealiases in place before they are used", tests, tests, aliased("import org.junit.*\ntypealias Slow = Off\ntypealias Off = Ignore\n", ""),
			aliased("import org.junit.*\ntypealias Slow = Off\ntypealias Off = Ignore\n", "    @Slow\n"), []string{disabled}},
		{"test under reversed typealiases deleted", tests, tests, aliased("typealias Case = Check\ntypealias Check = org.junit.Test\n", "    @[\n    Case\n    ]\n"),
			aliased("typealias Case = Check\ntypealias Check = org.junit.Test\n", ""), []string{removed}},
		{"typealias of a disabling typealias above it", "src/main/kotlin/", "src/main/kotlin/", aliased("typealias Off = org.junit.Ignore\n", ""),
			aliased("typealias Off = org.junit.Ignore\ntypealias Slow = Off\n", ""), []string{disabled}},
		{"typealias of a disabling typealias below it", "src/main/kotlin/", "src/main/kotlin/", aliased("typealias Off = org.junit.Ignore\n", ""),
			aliased("typealias Slow = Off\ntypealias Off = org.junit.Ignore\n", ""), []string{disabled}},
		{"typealias of a test typealias above it removed", tests, tests, aliased("typealias Check = org.junit.Test\ntypealias Case = Check\n", ""),
			aliased("typealias Check = org.junit.Test\n", ""), []string{removed}},
		{"typealias of a test typealias below it removed", tests, tests, aliased("typealias Case = Check\ntypealias Check = org.junit.Test\n", ""),
			aliased("typealias Check = org.junit.Test\n", ""), []string{removed}},
		{"typealias for another annotation", tests, tests, aliased("", ""), aliased("typealias Slow = a.Tag\n", "    @Slow\n"), nil},
		{"typealias of a test moved to another annotation", tests, tests, aliased("typealias Case = org.junit.Test\n", ""),
			aliased("typealias Case = com.acme.Nop\n", ""), []string{removed}},
		{"typealias of a test moved to junit 5", tests, tests, aliased("typealias Case = org.junit.Test\n", "    @Case\n"),
			aliased("typealias Case = org.junit.jupiter.api.Test\n", "    @Case\n"), nil},
		{"typealias of a test added to fixtures", fixtures, fixtures, aliased("", ""), aliased(testCase, ""), nil},
		{"typealias of a test repointed in fixtures", fixtures, fixtures, aliased(testCase, ""), aliased(nopCase, ""), []string{removed}},
		{"typealias of a test repointed in a production set", "src/main/kotlin/", "src/main/kotlin/", aliased(testCase, ""), aliased(nopCase, ""), []string{removed}},
		{"typealias of a test repointed in an unreadable file", fixtures, fixtures,
			aliased(testCase, "") + broken, aliased(nopCase, "") + broken, []string{removed}},
		{"typealias of a test removed from fixtures", fixtures, fixtures, aliased(testCase, ""), aliased("", ""), []string{removed}},
		{"typealias of a test deleted with its file", fixtures, "", aliased(testCase, ""), "", []string{removed}},
		{"typealias of a test deleted with its unreadable file", fixtures, "", aliased(testCase, "") + broken, "", []string{removed}},
		{"typealias of a test moved to junit 5 in fixtures", fixtures, fixtures, aliased(testCase, ""),
			aliased("typealias Case = org.junit.jupiter.api.Test\n", ""), nil},
		{"typealias of a test moved to junit 5 in an unreadable file", fixtures, fixtures, aliased(testCase, "") + broken,
			aliased("typealias Case = org.junit.jupiter.api.Test\n", "") + broken, nil},
		{"use of a test typealias removed from fixtures", fixtures, fixtures, aliased(testCase, "    @Case\n"), aliased(testCase, ""), nil},
		{"unreadable at the base", tests, tests, file("    @Slow\n") + "class B { val x = 1 }\n", file("    @Slow\n"), nil},
	}

	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		r := executil.RunQuietEnv(context.Background(), dir, []string{
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		}, "git", args...)
		if !r.Ok() {
			t.Fatalf("git %v: %v: %s", args, r.Err, r.Stderr)
		}
		return strings.TrimSpace(r.Output)
	}
	// Each case keeps a tree of its own, and its name in the file so that a
	// rename is paired with the right one.
	at := func(i int, sub string) string { return fmt.Sprintf("c%d/%sA.kt", i, sub) }
	write := func(i int, sub, name, src string) {
		t.Helper()
		p := filepath.Join(dir, at(i, sub))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src+strings.Repeat("// "+name+"\n", 20)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "c")
	for i, c := range cases {
		if c.from != "" {
			write(i, c.from, c.name, c.before)
		}
	}
	git("add", "-A")
	git("commit", "-qm", "c")
	base := git("rev-parse", "HEAD")
	for i, c := range cases {
		if c.from != "" && c.from != c.to {
			git("rm", "-q", at(i, c.from))
		}
		if c.to != "" {
			write(i, c.to, c.name, c.after)
		}
	}
	git("add", "-A")
	git("commit", "-qm", "c")

	ch, err := Changes(context.Background(), dir, base)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, dq := range Disqualifications(ch, Disqualifiers{}) {
		if strings.Contains(dq.Evidence, "@") {
			t.Errorf("evidence %q mentions a user", dq.Evidence)
		}
		got[dq.Path] = append(got[dq.Path], dq.Kind)
	}
	for i, c := range cases {
		kinds := got[at(i, cmp.Or(c.to, c.from))]
		slices.Sort(kinds)
		if !slices.Equal(kinds, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, kinds, c.want)
		}
	}
}
