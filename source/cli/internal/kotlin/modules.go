package kotlin

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/gradle"
)

// module is one Gradle module of a component.
type module struct {
	// dir is the module's directory relative to the component, "." for the
	// component's own.
	dir string
	// lock is its gradle.lockfile, and the zero value when it has none.
	lock gradle.Lockfile
	// needsLock is false only for a root that builds nothing of its own beside
	// other modules.
	needsLock bool
}

func (m module) lockfile() string { return path.Join(m.dir, gradle.LockfileName) }

// FullyLocked reports whether the component at dir has a Gradle module and
// every module that needs a lockfile has one naming a checked configuration. It
// reads the tree alone and queries nothing. A count of advisories taken over a
// tree that is not fully locked is not a count of the component's advisories.
func FullyLocked(ctx context.Context, dir string) (bool, error) {
	found, err := modules(ctx, dir)
	return len(found) > 0 && len(unlocked(found)) == 0, err
}

// unlocked is the directory of every module that needs a lockfile and has none
// naming a checked configuration.
func unlocked(found []module) []string {
	var out []string
	for _, m := range found {
		if m.needsLock && !m.lock.Locks() {
			out = append(out, m.dir)
		}
	}
	return out
}

// modules finds the component's Gradle modules, sorted by directory, and reads
// each one's lockfile.
func modules(ctx context.Context, dir string) ([]module, error) {
	tree, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tree.Close() }()

	scripted, sources, err := walk(ctx, tree, dir)
	if err != nil {
		return nil, fmt.Errorf("finding the Gradle modules: %w", err)
	}
	custom := map[string]bool{}
	for d := range scripted {
		if custom[d], err = customSource(tree, d); err != nil {
			return nil, err
		}
	}
	sourced := map[string]bool{}
	for _, file := range sources {
		if m, ok := sourceModule(file, scripted, custom); ok {
			sourced[m] = true
		}
	}
	var dirs []string
	for d := range scripted {
		dirs = append(dirs, d)
	}
	for d := range sourced {
		dirs = append(dirs, d)
	}
	slices.Sort(dirs)
	dirs = slices.Compact(dirs)

	out := make([]module, 0, len(dirs))
	for _, d := range dirs {
		m := module{dir: d, needsLock: d != "." || len(dirs) == 1 || sourced[d]}
		if m.lock, err = readLockfile(tree, m.lockfile()); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// walk returns the directories holding a build script, and the Kotlin and Java
// files git lists. A build script counts whether git lists it or not. Entries
// are read without following symlinks.
func walk(ctx context.Context, tree *os.Root, dir string) (scripted map[string]bool, sources []string, err error) {
	scripted = map[string]bool{}
	listed := map[string]bool{}
	err = fs.WalkDir(tree.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			switch path.Ext(name) {
			case ".kt", ".kts", ".java":
				if d.Type().IsRegular() && listed[name] {
					sources = append(sources, name)
				}
			}
			return nil
		}
		switch d.Name() {
		case ".git", "buildSrc", "build-logic", "node_modules":
			return fs.SkipDir
		}
		script, err := holds(tree, name, "build.gradle", "build.gradle.kts")
		if err != nil {
			return err
		}
		if script {
			scripted[name] = true
		} else if d.Name() == "build" {
			return fs.SkipDir
		}
		// git lists a submodule's or nested checkout's directory and none of
		// its files, so each repository is asked for its own.
		nested, err := holds(tree, name, ".git")
		if err != nil {
			return err
		}
		if name == "." || nested {
			files, err := gitdiff.Tracked(ctx, filepath.Join(dir, filepath.FromSlash(name)))
			if err != nil {
				return err
			}
			for _, f := range files {
				listed[path.Join(name, f)] = true
			}
		}
		return nil
	})
	return scripted, sources, err
}

// holds reports whether dir has an entry of any of the names.
func holds(tree *os.Root, dir string, names ...string) (bool, error) {
	for _, name := range names {
		_, err := tree.Lstat(path.Join(dir, name))
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

// sourceModule is the module a source file belongs to, and false for a file
// that belongs to none.
//
// Only `src` directories below the nearest build script are read, since that
// script's module may itself sit under one. Of those, the first laid out as
// `src/<set>/kotlin` or `src/<set>/java` is the module's own, and failing that
// the first: a later one is a package directory.
//
// A `.kt` or `.java` file under no `src` directory belongs to the nearest
// directory holding a build script, when custom says that script declares a
// source directory of its own. Without that it is a sample or the like, which
// no module compiles. A `.kts` file there belongs to none: build and settings
// scripts would give every such root source of its own.
func sourceModule(file string, scripted, custom map[string]bool) (string, bool) {
	parts := strings.Split(file, "/")
	dirs := len(parts) - 1
	from, script := 0, ""
	for i := dirs; i >= 0; i-- {
		if d := path.Join(".", path.Join(parts[:i]...)); scripted[d] {
			from, script = i, d
			break
		}
	}
	first := -1
	for i := from; i < dirs; i++ {
		if parts[i] != "src" {
			continue
		}
		if first < 0 {
			first = i
		}
		if i+2 < dirs && (parts[i+2] == "kotlin" || parts[i+2] == "java") {
			first = i
			break
		}
	}
	if first < 0 {
		ext := path.Ext(file)
		return script, custom[script] && (ext == ".kt" || ext == ".java")
	}
	return path.Join(".", path.Join(parts[:first]...)), true
}

var (
	// scriptComment matches string literals too, so that a // or /* inside one
	// does not open a comment.
	scriptComment = regexp.MustCompile(`("(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*')|//[^\n]*|(?s:/\*.*?\*/)`)
	sourceSetting = regexp.MustCompile(`(?i)srcDir|sourceSets`)
)

// customSource reports whether a build script in dir declares a source
// directory. A script that is not a regular file declares none.
// Limit: a source directory set by a convention plugin or applied script is not seen.
func customSource(tree *os.Root, dir string) (bool, error) {
	for _, script := range []string{"build.gradle", "build.gradle.kts"} {
		name := path.Join(dir, script)
		info, err := tree.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
			continue
		}
		if err != nil {
			return false, err
		}
		content, err := tree.ReadFile(name)
		if err != nil {
			return false, err
		}
		if sourceSetting.Match(scriptComment.ReplaceAll(content, []byte("$1"))) {
			return true, nil
		}
	}
	return false, nil
}

// readLockfile reads a module's lockfile, and answers the zero value for one
// that does not exist or is not a regular file.
func readLockfile(tree *os.Root, name string) (gradle.Lockfile, error) {
	info, err := tree.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
		return gradle.Lockfile{}, nil
	}
	if err != nil {
		return gradle.Lockfile{}, err
	}
	content, err := tree.ReadFile(name)
	if err != nil {
		return gradle.Lockfile{}, err
	}
	l, err := gradle.Parse(name, content)
	if err != nil {
		return gradle.Lockfile{}, fmt.Errorf("%s: %w", name, err)
	}
	return l, nil
}
