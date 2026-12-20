package mutationstages

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/junit"
)

// packageListTimeout bounds the go list that joins a report's packages to
// their directories. The join only shortens budgets, so a lookup that cannot
// answer quickly is one the run is better off without.
const packageListTimeout = 2 * time.Minute

// packageTimes is how long each of a Go component's packages took in its
// baseline, keyed by the package's directory relative to the component
// directory — `./internal/a`, or `.` for the component's own — which is the
// spelling the Go backend names a narrowed phase's unit by.
//
// The report names each package by its import path, which nothing about a
// mutant carries, so the two are joined through a go list of exactly the
// packages the report timed, under the suite's own build-selection flags
// (runner.GoListFlags). A package the report does not time — it has no
// tests, or its result came from the test cache — is absent, and absent is
// what tells the executor to hold that package's phase to the whole suite's
// budget instead.
//
// report is the instrumented variant's JUnit path, relative to dir as every
// report a runner declares is.
func packageTimes(ctx context.Context, dir string, env, listFlags []string, report string) (map[string]time.Duration, error) {
	byImport, err := junit.ReadSuiteTimesFile(filepath.Join(dir, filepath.FromSlash(report)))
	if err != nil {
		return nil, err
	}
	if len(byImport) == 0 {
		return nil, nil
	}
	dirs, err := goPackageDirs(ctx, dir, env, listFlags, importPaths(byImport))
	if err != nil {
		return nil, err
	}
	out := map[string]time.Duration{}
	for importPath, d := range byImport {
		if unit, ok := dirs[importPath]; ok {
			out[unit] = d
		}
	}
	// A report that timed packages none of which is the component's is a
	// join that failed, not a component without tests, and a silent fall
	// back to the whole budget would hide it for good.
	if len(out) == 0 {
		return nil, fmt.Errorf("none of the %d package(s) the report times is under %s", len(byImport), dir)
	}
	return out, nil
}

// importPaths is the report's suite names that can be import paths, sorted.
// A name starting with a dash cannot be one, and on go list's command line it
// would be read as a flag, so it is left out.
func importPaths(byImport map[string]time.Duration) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(byImport)) {
		if !strings.HasPrefix(name, "-") {
			out = append(out, name)
		}
	}
	return out
}

// lookupEnv keeps the lookup off the network entirely: GOPROXY=off refuses
// the module proxy, but a module GOPRIVATE or GONOPROXY names bypasses the
// proxy and is fetched straight from its repository. Both are set to a
// pattern no module path matches rather than emptied, because go reads an
// empty variable as unset and falls back to a value `go env -w` saved.
// GOVCS refuses every version-control fetch as well, and GOSUMDB=off the
// checksum database, which go otherwise asks directly about a cached module
// go.sum has no line for once GOPROXY is off.
var lookupEnv = []string{"GOPROXY=off", "GOPRIVATE=" + noModule, "GONOPROXY=" + noModule, "GOVCS=*:off", "GOSUMDB=off"}

// noModule is a module path pattern nothing matches: '#' is not a character
// a module path may hold, so no prefix of one can equal it.
const noModule = "#lydite-offline"

// goPackageDirs maps each of importPaths to its directory relative to dir, as
// `./a/b` or `.`.
//
// The lookup never fetches anything: every package it is asked about is one
// the baseline just built, so its module is already in the cache, and with
// lookupEnv a package that somehow is not answers an error instead of a
// request to anywhere. -e keeps a package go list cannot load in the
// answer with its directory.
func goPackageDirs(ctx context.Context, dir string, env, listFlags, importPaths []string) (map[string]string, error) {
	// Absolute, because go list reports every directory absolutely and a
	// component's own directory arrives relative to the working directory
	// under `--dir .`; a relative root and an absolute directory share no
	// path filepath.Rel can find.
	root, err := resolvedDir(dir)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, packageListTimeout)
	defer cancel()
	// -race=false as the baseline ran, so the lookup selects the files the
	// timed run built even when GOFLAGS asks for the race detector. Both
	// fields are quoted, so a directory whose name holds a newline or a tab
	// still reads back as one field of one record.
	args := append(append([]string{"list", "-e", "-race=false"}, listFlags...), "-f", `{{printf "%q" .ImportPath}}	{{printf "%q" .Dir}}`)
	args = append(args, importPaths...)
	// Grouped, so the bound kills anything go list started too: a helper
	// holding its output pipe open would otherwise outlive the deadline and
	// hold the component with it.
	res := executil.RunOutputBounded(ctx, dir, append(slices.Clone(env), lookupEnv...), io.Discard, 0, "go", args...)
	if !res.Ok() {
		return nil, fmt.Errorf("go list: %v: %s", res.Err, strings.TrimSpace(res.Output))
	}
	// Exited zero with something still writing: what was read may be only
	// part of the answer, and a partial join saved as the baseline's would
	// hold the missing packages to the whole budget on every resume.
	if res.OutputHeldOpen {
		return nil, errors.New("go list exited with its output still held open, so its answer may be incomplete")
	}
	out := map[string]string{}
	lines := bufio.NewScanner(strings.NewReader(res.Output))
	for lines.Scan() {
		importPath, pkgDir, ok := unquotedPair(lines.Text())
		if !ok {
			continue
		}
		if unit, ok := unitOf(root, pkgDir); ok {
			out[importPath] = unit
		}
	}
	return out, lines.Err()
}

// unquotedPair is a lookup record's two quoted fields, and two empty fields
// and false for a line that is not one, such as a warning go printed beside
// the answer.
func unquotedPair(line string) (string, string, bool) {
	a, b, ok := strings.Cut(line, "\t")
	if !ok {
		return "", "", false
	}
	first, err := strconv.Unquote(a)
	if err != nil {
		return "", "", false
	}
	second, err := strconv.Unquote(b)
	if err != nil {
		return "", "", false
	}
	return first, second, true
}

// resolvedDir is dir as an absolute path with every symlink in it resolved.
func resolvedDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err == nil {
		abs, err = filepath.EvalSymlinks(abs)
	}
	return abs, err
}

// unitOf is a package directory's spelling relative to root, and false for
// one that is not under it or that does not exist.
func unitOf(root, pkgDir string) (string, bool) {
	// Resolved, because go list reports a directory as the filesystem holds
	// it and a component directory can be reached through a symlink —
	// darwin's /var is one — that would otherwise put every package outside
	// it.
	resolved, err := filepath.EvalSymlinks(pkgDir)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	if rel == "." {
		return ".", true
	}
	return "./" + filepath.ToSlash(rel), true
}
