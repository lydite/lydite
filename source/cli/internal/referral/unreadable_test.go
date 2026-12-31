package referral

import (
	"context"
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
