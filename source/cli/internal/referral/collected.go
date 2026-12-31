package referral

import (
	"path"
	"strings"

	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/treesitter"
)

// collectors answer, one per test runner, whether the runner's default discovery
// takes a file into its suite. Each reads the whole path, so where a runner goes
// by the file's name, its directory or its extension is settled here alone.
var collectors = []func(p string) bool{
	// go test skips a file or directory whose name starts with `_` or `.`, and
	// `testdata`.
	func(p string) bool {
		for segment := range strings.SplitSeq(p, "/") {
			if segment == "testdata" || strings.HasPrefix(segment, "_") || strings.HasPrefix(segment, ".") {
				return false
			}
		}
		return strings.HasSuffix(p, "_test.go")
	},
	// pytest goes by the name, whatever the directory.
	func(p string) bool { return writtenIn(runner.Python, p) && treesitter.Python.TestFile(path.Base(p)) },
	// vitest goes by the name, whatever the directory.
	func(p string) bool {
		return writtenIn(runner.TypeScript, p) && treesitter.TypeScript.TestFile(path.Base(p))
	},
	// jest goes by the name or by a `__tests__` directory.
	func(p string) bool { return writtenIn(runner.TypeScript, p) && treesitter.TypeScript.TestFile(p) },
	// cargo test goes by the directory, whatever the name.
	func(p string) bool { return writtenIn(runner.Rust, p) && strings.Contains("/"+p, "/tests/") },
	// Gradle goes by the source set.
	func(p string) bool { return writtenIn(runner.Kotlin, p) && treesitter.Kotlin.TestFile(p) },
}

// leavesSuite reports whether a rename takes a file out of what a runner
// collects. Which runner a component uses is not known here, so losing any one
// that collected the file counts.
//
// A test path no runner collects by default can still be collected through a
// runner's own configuration, or by a runner lydite does not know. It leaves the
// suite when it stops being a test path, or stops being source. A file that is
// not source is no test for being named like one, as `pay.test.json` is.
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
	if _, source := langOf(from); !source {
		return !IsTestPath(path.Base(from)) && !IsTestPath(to)
	}
	_, source := langOf(to)
	return !source || !IsTestPath(to)
}

// langOf is the language p's extension belongs to, in any case.
func langOf(p string) (runner.Lang, bool) {
	return runner.LangForExt(strings.ToLower(path.Ext(p)))
}

func writtenIn(lang runner.Lang, p string) bool {
	l, ok := langOf(p)
	return ok && l == lang
}
