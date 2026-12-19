package mutationstages

import (
	"bufio"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/junit"
)

// packageTimes is how long each of a Go component's packages took in its
// baseline, keyed by the package's directory relative to the component
// directory — `./internal/a`, or `.` for the component's own — which is the
// spelling the Go backend names a narrowed phase's unit by.
//
// The report names each package by its import path, which nothing about a
// mutant carries, so the two are joined through `go list` over the component's
// packages: its import path for its directory. A package the report does not
// time — it has no tests, or its result came from the test cache — is absent,
// and absent is what tells the executor to hold that package's phase to the
// whole suite's budget instead.
//
// report is the instrumented variant's JUnit path, relative to dir as every
// report a runner declares is.
func packageTimes(ctx context.Context, dir string, env []string, report string) (map[string]time.Duration, error) {
	byImport, err := junit.ReadSuiteTimesFile(filepath.Join(dir, filepath.FromSlash(report)))
	if err != nil {
		return nil, err
	}
	if len(byImport) == 0 {
		return nil, nil
	}
	dirs, err := goPackageDirs(ctx, dir, env)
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

// goPackageDirs maps the import path of every package under dir to its
// directory relative to dir, as `./a/b` or `.`.
func goPackageDirs(ctx context.Context, dir string, env []string) (map[string]string, error) {
	res := executil.RunQuietEnv(ctx, dir, env, "go", "list", "-f", "{{.ImportPath}}\t{{.Dir}}", "./...")
	if !res.Ok() {
		return nil, fmt.Errorf("go list: %v: %s", res.Err, strings.TrimSpace(res.Stderr))
	}
	// Absolute, because go list reports every directory absolutely and a
	// component's own directory arrives relative to the working directory
	// under `--dir .`; a relative root and an absolute directory share no
	// path filepath.Rel can find.
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	lines := bufio.NewScanner(strings.NewReader(res.Output))
	for lines.Scan() {
		importPath, pkgDir, ok := strings.Cut(lines.Text(), "\t")
		if !ok {
			continue
		}
		// Both sides resolved, because go list reports a directory as the
		// filesystem holds it and a component directory can be reached
		// through a symlink — darwin's /var is one — that would otherwise
		// put every package outside it.
		resolved, err := filepath.EvalSymlinks(pkgDir)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(root, resolved)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if rel == "." {
			out[importPath] = "."
		} else {
			out[importPath] = "./" + filepath.ToSlash(rel)
		}
	}
	return out, lines.Err()
}
