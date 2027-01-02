package kotlin

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"lydite/lydite/internal/gitdiff"
)

const locked = "com.example:lib:1.0=compileClasspath,runtimeClasspath\nempty=annotationProcessor\n"

// none states that a directory has no dependencies of its own.
const none = "empty=compileClasspath,runtimeClasspath\n"

// tree writes files into a new git repository. Nothing is committed: git lists
// an untracked file that is not ignored.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	gitInit(t, dir)
	for name, content := range files {
		put(t, dir, name, content)
	}
	return dir
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
}

func put(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestModulesAndTheirLocks(t *testing.T) {
	for name, tc := range map[string]struct {
		files             map[string]string
		modules, unlocked []string
	}{
		"nothing": {files: map[string]string{"README.md": ""}},
		"a sole root needs a lock": {
			files:   map[string]string{"build.gradle.kts": ""},
			modules: []string{"."}, unlocked: []string{"."},
		},
		"a root needs one beside other modules": {
			files:   map[string]string{"build.gradle": "", "app/build.gradle": "", "app/gradle.lockfile": locked},
			modules: []string{".", "app"}, unlocked: []string{"."},
		},
		"a root with no build script is not a module": {
			files:   map[string]string{"settings.gradle": "", "app/build.gradle": "", "app/gradle.lockfile": locked},
			modules: []string{"app"},
		},
		"source directly in a locked module is its own": {
			files: map[string]string{
				"build.gradle": "", "gradle.lockfile": locked, "A.java": "",
				"app/build.gradle": "", "app/gradle.lockfile": locked, "app/B.kt": "",
			},
			modules: []string{".", "app"},
		},
		"a script under no src is not source": {
			files:   map[string]string{"build.gradle": "", "gradle.lockfile": locked, "gradle/tasks/a.gradle.kts": ""},
			modules: []string{"."},
		},
		"a lockfile that pins speaks for its own directory alone": {
			files: map[string]string{
				"app/app.gradle.kts": "", "app/gradle.lockfile": locked, "app/inner/kotlin/A.kt": "",
			},
			modules: []string{"app", "app/inner"}, unlocked: []string{"app/inner"},
		},
		"an empty lockfile beside a build script speaks for its own directory alone": {
			files: map[string]string{
				"libs/build.gradle": "", "libs/gradle.lockfile": none, "libs/tool/C.java": "",
			},
			modules: []string{"libs", "libs/tool"}, unlocked: []string{"libs/tool"},
		},
		"a root with source needs one beside other modules": {
			files:   map[string]string{"build.gradle": "", "src/main/kotlin/A.kt": "", "app/build.gradle": "", "app/gradle.lockfile": locked},
			modules: []string{".", "app"}, unlocked: []string{"."},
		},
		"empty= locks": {
			files:   map[string]string{"build.gradle": "", "gradle.lockfile": "empty=compileClasspath\n"},
			modules: []string{"."},
		},
		"a lockfile with no checked configuration does not lock": {
			files:   map[string]string{"build.gradle": "", "gradle.lockfile": "com.example:lib:1.0=kapt\n"},
			modules: []string{"."}, unlocked: []string{"."},
		},
		"a buildscript lockfile does not lock": {
			files:   map[string]string{"build.gradle": "", "buildscript-gradle.lockfile": locked},
			modules: []string{"."}, unlocked: []string{"."},
		},
		"source with no build script is a module": {
			files: map[string]string{
				"build.gradle": "", "core/src/main/java/A.java": "", "flat/src/B.kt": "",
				"docs/src/index.md": "", "tool/C.kt": "",
			},
			modules: []string{".", "core", "flat", "tool"}, unlocked: []string{".", "core", "flat", "tool"},
		},
		"a package named src is not a module": {
			files:   map[string]string{"a/src/main/kotlin/com/src/A.kt": ""},
			modules: []string{"a"}, unlocked: []string{"a"},
		},
		"the first src directory is the module's where none is laid out": {
			files:   map[string]string{"a/b/src/c/src/A.kt": "", "src/d/src/B.kt": ""},
			modules: []string{".", "a/b"}, unlocked: []string{".", "a/b"},
		},
		"modules under a src directory are their own": {
			files: map[string]string{
				"build.gradle": "", "src/app/build.gradle": "", "src/app/src/main/kotlin/A.kt": "",
				"src/lib/src/main/kotlin/B.kt": "",
			},
			modules: []string{".", "src/app", "src/lib"}, unlocked: []string{".", "src/app", "src/lib"},
		},
		"a lockfile beside a renamed build script is a module": {
			files: map[string]string{
				"build.gradle": "", "gradle.lockfile": locked,
				"dist/dist.gradle.kts": "", "dist/gradle.lockfile": locked,
				"build/gradle.lockfile":    "com.example:lib:1.0=kapt\n",
				"buildSrc/gradle.lockfile": locked, "node_modules/x/gradle.lockfile": locked,
			},
			modules: []string{".", "build", "dist"}, unlocked: []string{"build"},
		},
		"the build's own code is not a module": {
			files: map[string]string{
				"build.gradle": "", "gradle.lockfile": locked,
				"buildSrc/build.gradle.kts": "", "buildSrc/src/main/kotlin/A.kt": "",
				"build-logic/convention/build.gradle.kts": "",
			},
			modules: []string{"."},
		},
		"a node dependency's build script is not a module": {
			files: map[string]string{
				"build.gradle": "", "gradle.lockfile": locked,
				"node_modules/x/android/build.gradle": "",
			},
			modules: []string{"."},
		},
		"a build directory is skipped only without a build script": {
			files: map[string]string{
				"app/build.gradle": "", "app/build/generated/src/main/kotlin/A.kt": "",
				"tools/build/build.gradle": "",
			},
			modules: []string{"app", "tools/build"}, unlocked: []string{"app", "tools/build"},
		},
		"ignored source is not a module, and an ignored build script is": {
			files:   map[string]string{".gitignore": "gen/\n", "gen/a/src/main/kotlin/A.kt": "", "gen/b/build.gradle": ""},
			modules: []string{"gen/b"}, unlocked: []string{"gen/b"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := tree(t, tc.files)
			found, err := modules(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			var dirs []string
			for _, m := range found {
				dirs = append(dirs, m.dir)
			}
			if !reflect.DeepEqual(dirs, tc.modules) {
				t.Errorf("modules = %q, want %q", dirs, tc.modules)
			}
			if got := unlocked(found); !reflect.DeepEqual(got, tc.unlocked) {
				t.Errorf("unlocked = %q, want %q", got, tc.unlocked)
			}
			full, err := FullyLocked(t.Context(), dir)
			if want := tc.modules != nil && tc.unlocked == nil; err != nil || full != want {
				t.Errorf("FullyLocked = %v, %v, want %v", full, err, want)
			}
		})
	}
}

func TestSymlinksAreNotFollowed(t *testing.T) {
	outside := tree(t, map[string]string{"build.gradle": "", "gradle.lockfile": locked})
	dir := tree(t, map[string]string{"app/build.gradle": "", "lock": locked})
	for name, target := range map[string]string{"linked": outside, "app/gradle.lockfile": "../lock"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	found, err := modules(t.Context(), dir)
	if err != nil || len(found) != 1 || !reflect.DeepEqual(unlocked(found), []string{"app"}) {
		t.Errorf("modules = %+v, %v", found, err)
	}
}

func TestANestedRepositorysSourceIsListed(t *testing.T) {
	dir := tree(t, map[string]string{"build.gradle": "", "libs/core/src/main/kotlin/A.kt": ""})
	gitInit(t, filepath.Join(dir, "libs", "core"))
	found, err := modules(t.Context(), dir)
	if err != nil || !reflect.DeepEqual(unlocked(found), []string{".", "libs/core"}) {
		t.Errorf("modules = %+v, %v", found, err)
	}
}

func TestSourceBesideNoBuildScriptInASubdirectoryOfARepositoryIsListed(t *testing.T) {
	dir := tree(t, map[string]string{"app/A.kt": "", "app/src/main/kotlin/B.kt": "", "A.kt": ""})
	found, err := modules(t.Context(), filepath.Join(dir, "app"))
	if err != nil || !reflect.DeepEqual(unlocked(found), []string{"."}) {
		t.Errorf("modules = %+v, %v, want the component's own directory", found, err)
	}
}

func TestATreeInNoRepositoryIsAnError(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "build.gradle", "")
	put(t, dir, "gradle.lockfile", locked)
	if full, err := FullyLocked(t.Context(), dir); full || !errors.Is(err, gitdiff.ErrNoRepository) {
		t.Errorf("FullyLocked = %v, %v, want no repository", full, err)
	}
}

// Without the error, a module whose files cannot be looked up reads as no module.
func TestAnEntryThatCannotBeLookedUpIsNotAbsent(t *testing.T) {
	tree, err := os.OpenRoot(tree(t, map[string]string{"file": ""}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tree.Close() }()
	if found, err := holds(tree, "file", "build.gradle"); found || err == nil {
		t.Errorf("holds under a regular file = %v, %v, want an error", found, err)
	}
	if found, err := holds(tree, ".", "build.gradle"); found || err != nil {
		t.Errorf("holds of an absent name = %v, %v, want false", found, err)
	}
}

func TestAnUnreadableEntryIsAnErrorNamingIt(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file whatever its mode")
	}
	for name, unreadable := range map[string]string{
		"a directory": "app", "a lockfile": "app/gradle.lockfile",
	} {
		t.Run(name, func(t *testing.T) {
			dir := tree(t, map[string]string{"app/build.gradle": "", "app/gradle.lockfile": locked})
			entry := filepath.Join(dir, filepath.FromSlash(unreadable))
			if err := os.Chmod(entry, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(entry, 0o700) }) // #nosec G302 -- the directory has to be removable
			if full, err := FullyLocked(t.Context(), dir); full || !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), unreadable) {
				t.Errorf("FullyLocked = %v, %v, want a refusal naming %s", full, err, unreadable)
			}
		})
	}
}

func TestATreeThatCannotBeReadIsNotLocked(t *testing.T) {
	dir := tree(t, map[string]string{"app/build.gradle": "", "app/gradle.lockfile": "<<<<<<< HEAD\n"})
	if full, err := FullyLocked(t.Context(), dir); full || err == nil || !strings.Contains(err.Error(), "app/gradle.lockfile: line 1") {
		t.Errorf("FullyLocked = %v, %v", full, err)
	}
	if full, err := FullyLocked(t.Context(), filepath.Join(dir, "absent")); full || err == nil {
		t.Errorf("FullyLocked of no directory = %v, %v", full, err)
	}
}

// A directory the walk does not enter, or cannot examine, marks no module.
func TestADirectoryNotReadHoldsNeitherScriptNorLockfile(t *testing.T) {
	tree, err := os.OpenRoot(tree(t, map[string]string{
		"buildSrc/build.gradle": "", "buildSrc/gradle.lockfile": locked, "file": "",
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tree.Close() }()

	enter, script, lock, err := entry(tree, "buildSrc")
	if enter || script || lock || err != nil {
		t.Errorf("entry(buildSrc) = %v, %v, %v, %v, want skipped", enter, script, lock, err)
	}
	enter, script, lock, err = entry(tree, "file")
	if enter || script || lock || err == nil {
		t.Errorf("entry(file) = %v, %v, %v, %v, want only an error", enter, script, lock, err)
	}
}
