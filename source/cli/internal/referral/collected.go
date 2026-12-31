package referral

import (
	"go/build"
	"io"
	"path"
	"slices"
	"strings"

	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/treesitter"
)

// collectors answer, each for one test runner, whether the runner's default
// discovery takes a file into its suite. Each reads the whole path, so where a
// runner goes by the file's name, its directory or its extension is settled here
// alone. A runner whose answer depends on the platform or on a common setting has
// one for each case, so a file lost to any of them counts as lost.
var collectors = slices.Concat(goCollectors(), []func(p string) bool{
	pytestCollects,
	// pytest under `testpaths`, which commonly names the test directory.
	func(p string) bool {
		return pytestCollects(p) && inDir(p, func(dir string) bool { return dir == "test" || dir == "tests" })
	},
	// vitest goes by the name, whatever the directory but `node_modules`.
	func(p string) bool {
		return writtenIn(runner.TypeScript, p) && !inNodeModules(p) && treesitter.TypeScript.TestFile(path.Base(p))
	},
	// jest goes by the name or by a `__tests__` directory, outside `node_modules`.
	func(p string) bool {
		return writtenIn(runner.TypeScript, p) && !inNodeModules(p) && treesitter.TypeScript.TestFile(p)
	},
	cargoCollects,
	// A Rust file elsewhere under `tests` is a module of a target there, or a
	// target the manifest names.
	func(p string) bool {
		return writtenIn(runner.Rust, p) && inDir(p, func(dir string) bool { return dir == "tests" })
	},
	// Gradle goes by the source set.
	func(p string) bool { return writtenIn(runner.Kotlin, p) && treesitter.Kotlin.TestFile(p) },
})

// goCollectors answer for `go test` on each platform a suite commonly runs on. A
// name such as `pay_windows_test.go` is a build constraint, so one platform can
// lose a file that another keeps.
func goCollectors() []func(p string) bool {
	var out []func(p string) bool
	for _, goos := range []string{"linux", "darwin", "windows"} {
		for _, goarch := range []string{"amd64", "arm64"} {
			platform := build.Context{
				GOOS: goos, GOARCH: goarch,
				// Only the name is in question, so every file reads as one that
				// constrains nothing.
				OpenFile: func(string) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("package p")), nil
				},
			}
			out = append(out, func(p string) bool {
				if !strings.HasSuffix(p, "_test.go") || inDir(p, goSkips) {
					return false
				}
				match, err := platform.MatchFile(path.Dir(p), path.Base(p))
				return err == nil && match
			})
		}
	}
	return out
}

// goSkips reports whether `./...` passes over a directory of this name.
func goSkips(dir string) bool {
	return dir == "testdata" || strings.HasPrefix(dir, "_") || strings.HasPrefix(dir, ".")
}

// pytestCollects goes by the name, in any directory pytest recurses into.
func pytestCollects(p string) bool {
	return writtenIn(runner.Python, p) && treesitter.Python.TestFile(path.Base(p)) && !inDir(p, pytestSkips)
}

// pytestSkips reports whether a directory's name matches pytest's default
// `norecursedirs`.
func pytestSkips(dir string) bool {
	switch dir {
	case "_darcs", "build", "CVS", "dist", "node_modules", "venv", "{arch}":
		return true
	}
	return strings.HasPrefix(dir, ".") || strings.HasSuffix(dir, ".egg")
}

// cargoCollects reports whether Cargo discovers p as an integration test target:
// `tests/*.rs` or `tests/*/main.rs`, neither one hidden.
func cargoCollects(p string) bool {
	target := p
	if path.Base(p) == "main.rs" && path.Base(path.Dir(p)) != "tests" {
		target = path.Dir(p)
	}
	return path.Ext(p) == ".rs" && path.Base(path.Dir(target)) == "tests" && !strings.HasPrefix(path.Base(target), ".")
}

func inNodeModules(p string) bool {
	return inDir(p, func(dir string) bool { return dir == "node_modules" })
}

// inDir reports whether any directory above p has a name that matches.
func inDir(p string, matches func(dir string) bool) bool {
	segments := strings.Split(p, "/")
	return slices.ContainsFunc(segments[:len(segments)-1], matches)
}

// leavesSuite reports whether a rename takes a file out of what a runner
// collects. Which runner a component uses is not known here, so losing any one
// that collected the file counts.
//
// A test path no runner collects by default can still be collected through a
// runner's own configuration, or by a runner lydite does not know. It leaves the
// suite when it stops being a test path, or takes another extension that is no
// source's: `pay_test.rb.off` is run by nothing that ran `pay_test.rb`. A data
// file is no test for being named like one, as `pay.test.json` is, and counts
// only for the test directory it is in.
func leavesSuite(from, to string) bool {
	collected := false
	for _, collects := range collectors {
		if !collects(from) {
			continue
		}
		if !collects(to) {
			return true
		}
		collected = true
	}
	if collected || !IsTestPath(from) {
		return false
	}
	if dataExts[extOf(from)] {
		return IsTestPath(path.Join(path.Dir(from), "data")) && !IsTestPath(to)
	}
	_, source := langOf(to)
	return !IsTestPath(to) || !source && extOf(to) != extOf(from)
}

// dataExts are the extensions of files that hold data and never a test. Any other
// one lydite does not know can be a test in a language it has no runner for.
var dataExts = map[string]bool{
	".json": true, ".yaml": true, ".yml": true, ".toml": true, ".xml": true,
	".csv": true, ".txt": true, ".md": true, ".snap": true,
}

// extOf is p's extension in lower case.
func extOf(p string) string { return strings.ToLower(path.Ext(p)) }

// langOf is the language p's extension belongs to, in any case.
func langOf(p string) (runner.Lang, bool) {
	return runner.LangForExt(extOf(p))
}

func writtenIn(lang runner.Lang, p string) bool {
	l, ok := langOf(p)
	return ok && l == lang
}
