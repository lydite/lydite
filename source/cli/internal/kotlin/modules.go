package kotlin

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/gradle"
)

// module is a directory whose dependencies only a lockfile can state: a Gradle
// module, or one that holds source whose module cannot be told from the tree.
type module struct {
	// dir is the module's directory relative to the component, "." for the
	// component's own.
	dir string
	// lock is its gradle.lockfile, and the zero value when it has none.
	lock gradle.Lockfile
	// nested is whether it lies in a submodule or other repository below the
	// component's directory, whose files a checkout of the component's own
	// repository does not hold.
	nested bool
}

func (m module) lockfile() string { return path.Join(m.dir, gradle.LockfileName) }

// FullyLocked reports whether the component at dir has a Gradle module and
// every module has a lockfile naming a checked configuration. It reads the tree
// alone and queries nothing. A count of advisories or licences taken over a tree
// that is not fully locked is not a count of the component's.
func FullyLocked(ctx context.Context, dir string) (bool, error) {
	found, err := modules(ctx, dir)
	return len(found) > 0 && len(unlocked(found)) == 0, err
}

// unlocked is the directory of every module with no lockfile naming a checked
// configuration. None is excused: whether a module has dependencies of its own
// is known only to Gradle, or from a lockfile that says it has none.
func unlocked(found []module) []string {
	var out []string
	for _, m := range found {
		if !m.lock.Locks() {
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

	scripted, repositories, sources, err := walk(ctx, tree, dir)
	if err != nil {
		return nil, fmt.Errorf("finding the Gradle modules: %w", err)
	}
	marked := map[string]gradle.Lockfile{}
	for _, d := range slices.Sorted(maps.Keys(scripted)) {
		if marked[d], err = readLockfile(tree, path.Join(d, gradle.LockfileName)); err != nil {
			return nil, err
		}
	}
	locks := maps.Clone(marked)
	for _, file := range sources {
		// A directory the walk did not mark holds no lockfile.
		if d := sourceModule(file, scripted, marked); d != "" {
			locks[d] = marked[d]
		}
	}
	out := make([]module, 0, len(locks))
	for _, d := range slices.Sorted(maps.Keys(locks)) {
		out = append(out, module{dir: d, lock: locks[d], nested: below(d, repositories)})
	}
	return out, nil
}

// below reports whether dir is one of the repositories or lies in one.
func below(dir string, repositories map[string]bool) bool {
	for ; dir != "."; dir = path.Dir(dir) {
		if repositories[dir] {
			return true
		}
	}
	return false
}

// walk returns the directories holding a build script or a lockfile, each with
// whether it holds a build script, the root of every repository nested below the
// component's directory, and the Kotlin and Java files git lists.
// Either marks a module, whether git lists it or not: a build may name its script
// anything, and its lockfile still pins what it depends on. Entries are read
// without following symlinks.
func walk(ctx context.Context, tree *os.Root, dir string) (scripted, repositories map[string]bool, sources []string, err error) {
	scripted, repositories = map[string]bool{}, map[string]bool{}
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
		enter, script, lock, err := entry(tree, name)
		if err != nil {
			return err
		}
		if !enter {
			return fs.SkipDir
		}
		if script || lock {
			scripted[name] = script
		}
		// git lists a submodule's or nested checkout's directory and none of
		// its files, so each repository is asked for its own.
		nested, err := holds(tree, name, ".git")
		if err != nil {
			return err
		}
		if nested && name != "." {
			repositories[name] = true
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
	return scripted, repositories, sources, err
}

// entry reports whether the walk enters the directory name, and whether it
// holds a build script and a lockfile.
func entry(tree *os.Root, name string) (enter, script, lock bool, err error) {
	base := path.Base(name)
	switch base {
	case ".git", "buildSrc", "build-logic", "node_modules":
		return false, false, false, nil
	}
	if script, err = holds(tree, name, "build.gradle", "build.gradle.kts"); err != nil {
		return false, false, false, err
	}
	if lock, err = holds(tree, name, gradle.LockfileName); err != nil {
		return false, false, false, err
	}
	// A `build` directory with neither is Gradle's output.
	return base != "build" || script || lock, script, lock, nil
}

// Reads reports whether the checks of the component at dir read the
// gradle.lockfile at lockfile, a slash-separated path relative to dir. A tree
// that cannot be examined reads none.
func Reads(dir, lockfile string) bool {
	tree, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer func() { _ = tree.Close() }()

	for d := path.Dir(lockfile); d != "."; d = path.Dir(d) {
		if enter, _, _, err := entry(tree, d); err != nil || !enter {
			return false
		}
	}
	return true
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

// sourceModule is the module a source file belongs to, and empty for a script
// under no `src` directory.
//
// Only `src` directories below the nearest build script or lockfile are read,
// since that module may itself sit under one. Of those, the first laid out as
// `src/<set>/kotlin` or `src/<set>/java` is the module's own, and failing that
// the first: a later one is a package directory.
//
// Below that module but under no `src`, a file may be its source, a sample, or
// the source of a subproject that another script configures. Only Gradle can
// tell, so the directory next below the module is taken for one of its own,
// which a lockfile there settles.
func sourceModule(file string, scripted map[string]bool, marked map[string]gradle.Lockfile) string {
	parts := strings.Split(file, "/")
	dirs := len(parts) - 1
	from := dirs
	for from > 0 {
		if _, ok := marked[path.Join(parts[:from]...)]; ok {
			break
		}
		from--
	}
	// The file's own name ends in an extension, so it is none of the names
	// looked for here.
	first := -1
	for i := from; i < len(parts); i++ {
		if parts[i] != "src" {
			continue
		}
		if first < 0 {
			first = i
		}
		if i+2 < len(parts) && (parts[i+2] == "kotlin" || parts[i+2] == "java") {
			first = i
			break
		}
	}
	if first >= 0 {
		return path.Join(".", path.Join(parts[:first]...))
	}
	if path.Ext(file) == ".kts" {
		return ""
	}
	nearest := path.Join(".", path.Join(parts[:from]...))
	if from == dirs || statesNone(nearest, scripted, marked) {
		return nearest
	}
	return path.Join(parts[:from+1]...)
}

// statesNone reports whether the lockfile in dir states that the source below it
// has no dependencies of its own: it pins nothing, and nothing but the lockfile
// makes dir a module. Beside a build script, or at the component's root, such a
// lockfile speaks for that module alone, which may have subprojects.
func statesNone(dir string, scripted map[string]bool, marked map[string]gradle.Lockfile) bool {
	lock := marked[dir]
	return dir != "." && !scripted[dir] && lock.Locks() && len(lock.Pins) == 0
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
