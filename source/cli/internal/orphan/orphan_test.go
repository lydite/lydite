package orphan_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/orphan"
	"lydite/lydite/internal/runner"
)

// The gate is the guard on a declared list, so the case it exists for is a
// source file in a directory nobody declared — including one holding no
// manifest at all, which is what detection could never see.
func TestAnUndeclaredDirectoryIsOrphaned(t *testing.T) {
	root := repo(t, map[string]string{
		"cli/main.go":     "package main\n",
		"scripts/seed.ts": "export const seed = 1\n",
	})
	res := find(t, root, component.File{Components: []component.Component{{Name: "cli", Dir: "cli"}}})
	if want := []string{"scripts/seed.ts"}; !equal(res.Orphans, want) {
		t.Errorf("orphans = %v, want %v", res.Orphans, want)
	}
}

// Only a language lydite recognises as source. Prose, a licence, a build
// file and a data document are not code any component claims, and demanding
// an exclude for one is paperwork that trains people to stop reading the list.
func TestOnlySourceOfALanguageLyditeRecognisesCounts(t *testing.T) {
	root := repo(t, map[string]string{
		"cli/main.go":       "package main\n",
		"README.md":         "# hi\n",
		"LICENSE":           "MIT\n",
		"VERSION":           "1.0.0\n",
		"Makefile":          "all:\n",
		"docs/openapi.json": "{}\n",
		"assets/logo.svg":   "<svg/>\n",
		".github/ci.yml":    "on: push\n",
	})
	res := find(t, root, component.File{Components: []component.Component{{Name: "cli", Dir: "cli"}}})
	if len(res.Orphans) != 0 {
		t.Errorf("orphans = %v, want none — none of these is code a component could test", res.Orphans)
	}
	if res.Scanned != 1 {
		t.Errorf("scanned = %d, want 1", res.Scanned)
	}
}

// A component declaring a raw command claims the files under its directory
// whatever they are written in, so a script it covers is nobody's orphan —
// and the suite that command runs is the only thing lydite could have asked
// about it either way.
func TestACommandComponentClaimsAScriptItCovers(t *testing.T) {
	root := repo(t, map[string]string{
		"tools/build.py":   "print('x')\n",
		"tools/release.sh": "#!/bin/sh\n",
		"tools/lib.bash":   "true\n",
	})
	f := component.File{Components: []component.Component{
		{Name: "tools", Dir: "tools", Command: []string{"make", "check"}},
	}}
	res := find(t, root, f)
	if len(res.Orphans) != 0 {
		t.Errorf("orphans = %v, want none — the component covers all three", res.Orphans)
	}
	if res.Scanned != 3 {
		t.Errorf("scanned = %d, want 3 — a .py, a .sh and a .bash are source", res.Scanned)
	}
}

// A script under no component and no exclude is the gate's own case: code
// tested by nobody, in a repository whose every run still reports green. The
// author clears it by declaring the component that runs it or by writing the
// exclude that says nothing does.
func TestAnUnclaimedScriptIsOrphaned(t *testing.T) {
	root := repo(t, map[string]string{
		"cli/main.go":          "package main\n",
		"scripts/release.py":   "print('x')\n",
		"scripts/install.sh":   "#!/bin/sh\n",
		"scripts/helpers.bash": "true\n",
	})
	f := component.File{Components: []component.Component{{Name: "cli", Dir: "cli"}}}
	res := find(t, root, f)
	want := []string{"scripts/helpers.bash", "scripts/install.sh", "scripts/release.py"}
	if !equal(res.Orphans, want) {
		t.Errorf("orphans = %v, want %v", res.Orphans, want)
	}

	// And an exclude clears them, exactly as it clears any other source file.
	f.Excludes = []string{"scripts/**"}
	if res := find(t, root, f); len(res.Orphans) != 0 {
		t.Errorf("orphans = %v, want none once the exclude covers them", res.Orphans)
	}
}

// Every language with a runner is seen, or the gate is blind to a whole
// ecosystem while reporting a clean pass.
func TestEveryRunnableLanguageIsSeen(t *testing.T) {
	root := repo(t, map[string]string{
		"a/thing.go":  "package a\n",
		"b/thing.rs":  "fn main() {}\n",
		"c/thing.ts":  "export const x = 1\n",
		"d/thing.tsx": "export const y = 1\n",
		"e/thing.mjs": "export const z = 1\n",
	})
	res := find(t, root, component.File{})
	if res.Scanned != 5 {
		t.Errorf("scanned = %d, want 5: %v", res.Scanned, res.Orphans)
	}
}

// A repository declaring nothing is the failure at its purest: every source
// file is under no component, and a run that passed would be the declared
// list failing open exactly as designed.
func TestNoComponentsOrphansEverything(t *testing.T) {
	root := repo(t, map[string]string{"cli/main.go": "package main\n"})
	res := find(t, root, component.File{})
	if want := []string{"cli/main.go"}; !equal(res.Orphans, want) {
		t.Errorf("orphans = %v, want %v", res.Orphans, want)
	}
}

// A component rooted at the scan root covers the whole tree. "." is not a
// prefix any cleaned path carries, so this is the one dir that needs saying.
func TestAComponentAtTheRootCoversEverything(t *testing.T) {
	root := repo(t, map[string]string{"a/thing.go": "package a\n", "b/thing.rs": "fn main() {}\n"})
	res := find(t, root, component.File{Components: []component.Component{{Name: "all", Dir: "."}}})
	if len(res.Orphans) != 0 {
		t.Errorf("orphans = %v, want none", res.Orphans)
	}
}

// A component dir must not cover a sibling whose name it is a prefix of.
func TestComponentDirMatchesWholeSegments(t *testing.T) {
	root := repo(t, map[string]string{"web/a.ts": "export const a = 1\n", "website/b.ts": "export const b = 1\n"})
	res := find(t, root, component.File{Components: []component.Component{{Name: "web", Dir: "web"}}})
	if want := []string{"website/b.ts"}; !equal(res.Orphans, want) {
		t.Errorf("orphans = %v, want %v", res.Orphans, want)
	}
}

// Excludes are anchored, like every other path pattern lydite declares. A
// bare directory name covers the path of that name and nothing inside it,
// which is stricter than gitignore and is the point: a pattern that silently
// covers more than it appears to is what the gate exists to prevent.
func TestExcludesAreAnchoredAndReportedWhenTheyCoverNothing(t *testing.T) {
	root := repo(t, map[string]string{"scripts/seed.ts": "export const s = 1\n"})

	res := find(t, root, component.File{Excludes: []string{"scripts"}})
	if want := []string{"scripts/seed.ts"}; !equal(res.Orphans, want) {
		t.Errorf("orphans = %v, want %v — a bare directory name is not a subtree", res.Orphans, want)
	}
	if want := []string{"scripts"}; !equal(res.UnusedExcludes, want) {
		t.Errorf("unused = %v, want %v", res.UnusedExcludes, want)
	}

	res = find(t, root, component.File{Excludes: []string{"scripts/**"}})
	if len(res.Orphans) != 0 {
		t.Errorf("orphans = %v, want none", res.Orphans)
	}
	if len(res.UnusedExcludes) != 0 {
		t.Errorf("unused = %v, want none", res.UnusedExcludes)
	}
}

// Build output and installed dependencies are not the repository's source,
// and a gate reporting node_modules as untested is one that gets switched
// off on its first run. git already holds that judgement in .gitignore.
func TestIgnoredFilesAreNotSource(t *testing.T) {
	root := repo(t, map[string]string{
		".gitignore":                    "node_modules/\ntarget/\n",
		"web/node_modules/dep/index.js": "module.exports = 1\n",
		"rust/target/debug/build.rs":    "fn main() {}\n",
		// A declared component, so the tree is not empty: an empty one is
		// its own state and would not exercise the skipping this is about.
		"cli/main.go": "package main\n",
	})
	res := find(t, root, component.File{Components: []component.Component{{Name: "cli", Dir: "cli"}}})
	if len(res.Orphans) != 0 {
		t.Errorf("orphans = %v, want none", res.Orphans)
	}
	if res.Scanned != 1 {
		t.Errorf("scanned = %d, want 1 — only cli/main.go is the repository's source", res.Scanned)
	}
}

// A file written but not yet staged is the moment the author can most
// cheaply act on the answer, so the gate sees it. It is not ignored, only
// unstaged, which is a different thing from build output.
func TestAnUntrackedFileIsStillSource(t *testing.T) {
	root := repo(t, map[string]string{"cli/main.go": "package main\n"})
	if err := os.WriteFile(filepath.Join(root, "loose.go"), []byte("package loose\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := find(t, root, component.File{Components: []component.Component{{Name: "cli", Dir: "cli"}}})
	if want := []string{"loose.go"}; !equal(res.Orphans, want) {
		t.Errorf("orphans = %v, want %v", res.Orphans, want)
	}
}

// Without a repository the set of files the repository contains is not a
// question that can be answered, and the caller renders that as a gate that
// did not run rather than one that passed.
func TestOutsideAGitRepositoryIsItsOwnError(t *testing.T) {
	if _, err := orphan.Find(context.Background(), t.TempDir(), component.File{}); !errors.Is(err, orphan.ErrNoRepository) {
		t.Errorf("err = %v, want ErrNoRepository", err)
	}
}

func find(t *testing.T, root string, f component.File) orphan.Result {
	t.Helper()
	res, err := orphan.Find(context.Background(), root, f)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	return res
}

// repo writes the files and makes the tree a git repository, because that is
// what the gate reads the file list from.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run("init", "--quiet")
	run("add", "-A")
	return root
}

func equal(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// An exclude covers files whether or not a component also covers them, so a
// pattern whose every match happens to sit inside a component's dir has not
// "covered no file". Warning about it would put a line on stderr on every run
// of a correct declaration, which is how a diagnostic teaches people to
// ignore it.
func TestAnExcludeMatchingInsideAComponentIsNotUnused(t *testing.T) {
	root := repo(t, map[string]string{"cli/api.gen.go": "package cli\n", "cli/main.go": "package cli\n"})
	res := find(t, root, component.File{
		Components: []component.Component{{Name: "cli", Dir: "cli"}},
		Excludes:   []string{"**/*.gen.go"},
	})
	if len(res.UnusedExcludes) != 0 {
		t.Errorf("unused = %v, want none — the pattern matches cli/api.gen.go", res.UnusedExcludes)
	}
}

// Two excludes that overlap are both used. Stopping at the first match would
// report the second as covering nothing, on a declaration that is correct.
func TestOverlappingExcludesAreBothUsed(t *testing.T) {
	root := repo(t, map[string]string{"generated/client.ts": "export const c = 1\n"})
	res := find(t, root, component.File{Excludes: []string{"generated/**", "generated/client.ts"}})
	if len(res.Orphans) != 0 {
		t.Errorf("orphans = %v, want none", res.Orphans)
	}
	if len(res.UnusedExcludes) != 0 {
		t.Errorf("unused = %v, want none — both patterns match the file", res.UnusedExcludes)
	}
}

// A component answers for what is under its directory, less what an exclude
// names and what a component rooted deeper claims. One sharing its directory,
// or of another language, takes nothing from it.
func TestAComponentsFilesElsewhereAreTheDeeperComponentsAndTheExcluded(t *testing.T) {
	f := component.File{
		Components: []component.Component{
			{Name: "root", Dir: ".", Runner: runner.GradleKotlin},
			{Name: "twin", Dir: "./", Runner: runner.GradleKotlin},
			{Name: "mobile", Dir: "mobile", Runner: runner.GradleKotlin},
			{Name: "scripts", Dir: "app", DeclaredLang: runner.Shell},
			{Name: "web", Dir: "web", Runner: runner.Vitest},
		},
		Excludes: []string{"testdata/**"},
	}
	for file, want := range map[string]bool{
		"mobile/app/A.kt": true, "testdata/gradle/P.kt": true, "app/A.kt": false, "mobiles/A.kt": false, "A.kt": false, "web/A.kt": false,
	} {
		if got := orphan.Elsewhere(f, f.Components[0])(file); got != want {
			t.Errorf("root: elsewhere(%s) = %v, want %v", file, got, want)
		}
	}
	if orphan.Elsewhere(f, f.Components[2])("mobile/app/A.kt") {
		t.Error("mobile's own file reads as the root component's")
	}
}

// git's diagnostics go to stderr, so an error built from stdout is an empty
// string and the reader is left with a bare exit status and no reason.
func TestAGitFailureIsReportedWithItsMessage(t *testing.T) {
	root := repo(t, map[string]string{"a.go": "package a\n"})
	// A corrupt index, rather than a broken .git: `git rev-parse` never
	// reads the index, so it still reports a work tree and the run reaches
	// the failure this is about instead of ErrNoRepository.
	if err := os.WriteFile(filepath.Join(root, ".git", "index"), []byte("not an index"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := orphan.Find(context.Background(), root, component.File{})
	if err == nil {
		t.Fatal("want an error")
	}
	if errors.Is(err, orphan.ErrNoRepository) {
		t.Fatalf("err = %v, want the ls-files failure rather than a missing repository", err)
	}
	if !strings.Contains(err.Error(), "index") {
		t.Errorf("err = %v, want git's own message naming the bad index, not a bare exit status", err)
	}
}

// git refuses a checkout owned by another user, failing even the probe that
// asks whether this is a work tree. That is a repository git will not read,
// not a missing one, so the reader must be told git's reason rather than
// "not a git repository" — the one thing that would send them looking in the
// wrong place. GIT_TEST_ASSUME_DIFFERENT_OWNER reproduces the state without
// changing who owns the files.
func TestADubiousOwnershipIsReportedWithGitsMessage(t *testing.T) {
	root := repo(t, map[string]string{"a.go": "package a\n"})
	// A system or global config that trusts the directory (safe.directory)
	// lifts the refusal, so the test ignores both and sees git's own check.
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	_, err := orphan.Find(context.Background(), root, component.File{})
	if err == nil {
		t.Fatal("want an error")
	}
	if errors.Is(err, orphan.ErrNoRepository) {
		t.Fatalf("err = %v, want git's ownership failure rather than a missing repository", err)
	}
	if !strings.Contains(err.Error(), "dubious ownership") {
		t.Errorf("err = %v, want git's own message naming the ownership failure", err)
	}
}

// A scan root that is itself ignored is inside a work tree and lists nothing,
// exiting zero. Reported as its own state rather than as a clean pass: a gate
// that examined no file at all must never read as one that examined the
// repository and found everything declared.
func TestAnIgnoredScanRootIsNotACleanPass(t *testing.T) {
	root := repo(t, map[string]string{
		".gitignore":    "vendored/\n",
		"a.go":          "package a\n",
		"vendored/b.go": "package b\n",
	})
	_, err := orphan.Find(context.Background(), filepath.Join(root, "vendored"), component.File{})
	if !errors.Is(err, orphan.ErrNoFiles) {
		t.Errorf("err = %v, want ErrNoFiles", err)
	}
}

// A repository holding no code in any language lydite runs is the same
// state, reached honestly rather than by a misdirected --dir.
func TestARepositoryWithNoSourceIsUnmeasurable(t *testing.T) {
	root := repo(t, map[string]string{"README.md": "# docs\n", "LICENSE": "MIT\n"})
	if _, err := orphan.Find(context.Background(), root, component.File{}); !errors.Is(err, orphan.ErrNoFiles) {
		t.Errorf("err = %v, want ErrNoFiles", err)
	}
}

// A language the repository has disabled for scanning is still code a
// component ought to test, and the gate deliberately does not read those
// flags. Honouring them would let a repository drop a whole language out of
// the gate by changing what its linter runs on.
func TestScanningOptOutsDoNotNarrowTheGate(t *testing.T) {
	root := repo(t, map[string]string{"web/app.ts": "export const a = 1\n"})
	res := find(t, root, component.File{})
	if want := []string{"web/app.ts"}; !equal(res.Orphans, want) {
		t.Errorf("orphans = %v, want %v", res.Orphans, want)
	}
}

// A component declaring only lang: runs no suite, so it claims its language's
// files under its directory and nothing else. By containment, a `lang: shell`
// component would clear the gate for every file beside the scripts while
// testing none of them.
func TestANoSuiteComponentClaimsOnlyItsDeclaredLanguage(t *testing.T) {
	root := repo(t, map[string]string{
		"scripts/install.sh":   "#!/bin/sh\n",
		"scripts/helpers.bash": "true\n",
		"scripts/gen.go":       "package scripts\n",
		"scripts/seed.py":      "print('x')\n",
	})
	f := component.File{Components: []component.Component{
		{Name: "scripts", Dir: "scripts", DeclaredLang: runner.Shell},
	}}
	res := find(t, root, f)
	if want := []string{"scripts/gen.go", "scripts/seed.py"}; !equal(res.Orphans, want) {
		t.Errorf("orphans = %v, want %v — a lang: shell component claims the shell and only the shell", res.Orphans, want)
	}
}

// Kotlin source is a .kt file: it has to be claimed, a lang: kotlin component
// claims it, and source under no such component is one nothing scans. A .kts
// script is not Kotlin source, so a Java build script is neither.
func TestUncoveredKotlinSourceIsAnOrphanAndUnscanned(t *testing.T) {
	root := repo(t, map[string]string{
		"app/Main.kt":      "fun main() {}\n",
		"lib/Other.kt":     "fun other() = 1\n",
		"build.gradle.kts": "plugins {}\n",
	})
	f := component.File{Components: []component.Component{
		{Name: "app", Dir: "app", DeclaredLang: runner.Kotlin},
	}}
	if res := find(t, root, f); !equal(res.Orphans, []string{"lib/Other.kt"}) {
		t.Errorf("orphans = %v, want only lib/Other.kt", res.Orphans)
	}
	gaps := unscanned(t, root, f)
	if len(gaps) != 1 || gaps[0].Lang != runner.Kotlin || !equal(gaps[0].Files, []string{"lib/Other.kt"}) {
		t.Errorf("gaps = %+v, want kotlin's lib/Other.kt alone", gaps)
	}
}

// At the scan root the no-suite rule is what keeps the gate standing at all:
// the component claims every shell file in the repository and leaves the rest
// exactly as orphaned as it was without it.
func TestANoSuiteComponentAtTheRootDoesNotClaimTheRepository(t *testing.T) {
	root := repo(t, map[string]string{
		"install.sh":  "#!/bin/sh\n",
		"cli/main.go": "package main\n",
	})
	f := component.File{Components: []component.Component{
		{Name: "shell", Dir: ".", DeclaredLang: runner.Shell},
	}}
	res := find(t, root, f)
	if want := []string{"cli/main.go"}; !equal(res.Orphans, want) {
		t.Errorf("orphans = %v, want %v", res.Orphans, want)
	}
}

// A command component that states its language still runs a suite over its
// directory, so it keeps claiming by containment: the lang: it states narrows
// what is scanned, not what the suite it runs is answerable for.
func TestACommandComponentWithALanguageClaimsByContainment(t *testing.T) {
	root := repo(t, map[string]string{
		"svc/main.go":    "package main\n",
		"svc/deploy.sh":  "#!/bin/sh\n",
		"svc/web/app.ts": "export const a = 1\n",
	})
	f := component.File{Components: []component.Component{
		{Name: "svc", Dir: "svc", Command: []string{"make", "test"}, DeclaredLang: runner.Go},
	}}
	res := find(t, root, f)
	if len(res.Orphans) != 0 {
		t.Errorf("orphans = %v, want none — a command component claims everything under its dir", res.Orphans)
	}
}

// Unscanned matches a component on the language it is scanned as. A `lang:
// shell` component rooted beside Go source is not a Go component, so the Go
// is still reported as scanned by nothing — while the shell it does cover is
// no gap, since the component's own declared language claims it.
func TestAShellComponentDoesNotCoverGoForTheScan(t *testing.T) {
	root := repo(t, map[string]string{
		"go.mod":     "module x\n",
		"main.go":    "package main\n",
		"install.sh": "#!/bin/sh\n",
	})
	f := component.File{Components: []component.Component{
		{Name: "shell", Dir: ".", DeclaredLang: runner.Shell},
	}}
	gaps := unscanned(t, root, f)
	if len(gaps) != 1 || gaps[0].Lang != runner.Go || !equal(gaps[0].Files, []string{"main.go"}) {
		t.Errorf("gaps = %+v, want only main.go under go", gaps)
	}
}

// A command component that states lang: is scanned as that language, so it
// covers that language's files beside it for the scan — and not another
// scanned language's, which a raw command with no lang: would.
func TestACommandComponentIsScannedAsItsDeclaredLanguage(t *testing.T) {
	root := repo(t, map[string]string{
		"go.mod":     "module x\n",
		"main.go":    "package main\n",
		"web/app.ts": "export const a = 1\n",
	})
	stated := component.File{Components: []component.Component{
		{Name: "all", Dir: ".", Command: []string{"make", "test"}, DeclaredLang: runner.Go},
	}}
	gaps := unscanned(t, root, stated)
	if len(gaps) != 1 || gaps[0].Lang != runner.TypeScript || !equal(gaps[0].Files, []string{"web/app.ts"}) {
		t.Errorf("gaps = %+v, want only web/app.ts under typescript", gaps)
	}

	raw := component.File{Components: []component.Component{
		{Name: "all", Dir: ".", Command: []string{"make", "test"}},
	}}
	if gaps := unscanned(t, root, raw); len(gaps) != 0 {
		t.Errorf("gaps = %+v, want none — a raw command states no language to hold its files against", gaps)
	}
}

// Unscanned skips a language lydite has no scanner for, whether or not it has
// a runner: no declaration could close that gap. Python has a runner and no
// scanner.
func TestALanguageWithNoScannerIsNeverUnscanned(t *testing.T) {
	root := repo(t, map[string]string{
		"tools/seed.py": "print('x')\n",
		"cli/main.go":   "package main\n",
	})
	f := component.File{Components: []component.Component{
		{Name: "cli", Dir: "cli", Runner: runner.GoTest},
	}}
	if gaps := unscanned(t, root, f); len(gaps) != 0 {
		t.Errorf("gaps = %+v, want none — python has no scanner to point", gaps)
	}
}

func unscanned(t *testing.T, root string, f component.File) []orphan.Gap {
	t.Helper()
	gaps, err := orphan.Unscanned(context.Background(), root, f, nil)
	if err != nil {
		t.Fatalf("Unscanned: %v", err)
	}
	return gaps
}
