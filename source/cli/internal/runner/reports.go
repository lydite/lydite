package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/pathmatch"
)

// WritesCoverage reports whether the invocation names a coverage report at
// all, as one path or as patterns.
func (inv Invocation) WritesCoverage() bool {
	return inv.CoverageReport != "" || len(inv.CoverageReports) > 0
}

// Run executes the invocation in dir, honouring OwnProcessGroup.
func (inv Invocation) Run(ctx context.Context, dir string, env []string, out io.Writer) executil.Result {
	if inv.OwnProcessGroup {
		return executil.RunOutputBounded(ctx, dir, env, out, 0, inv.Name, inv.Args...)
	}
	return executil.RunOutput(ctx, dir, env, out, inv.Name, inv.Args...)
}

// FindReports is the files under dir that patterns match, relative to dir with
// forward slashes, each once and in lexical order.
//
// A pattern matching nothing is an error, as a missing single report is: the
// caller would otherwise read the reports that did arrive as the whole of what
// the run measured.
func FindReports(dir string, patterns []string) ([]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	found, matched, err := matchReports(root, patterns)
	if err != nil {
		return nil, err
	}
	for i, p := range patterns {
		if !matched[i] {
			return nil, fmt.Errorf("no report matches %q", p)
		}
	}
	return found, nil
}

// ClearReports removes every file under dir that patterns match, so what
// FindReports answers after a run was written by that run.
func ClearReports(dir string, patterns []string) error {
	if len(patterns) == 0 {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	found, _, err := matchReports(root, patterns)
	if err != nil {
		return err
	}
	for _, name := range found {
		if err := root.Remove(name); err != nil {
			return err
		}
	}
	return nil
}

// matchReports is the regular files under root that patterns match, and which
// of the patterns matched one. A symlink is neither followed nor matched, so
// nothing outside root is read or removed through it.
func matchReports(root *os.Root, patterns []string) ([]string, []bool, error) {
	var found []string
	matched := make([]bool, len(patterns))
	err := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			// A service still running may remove its own files under the walk.
			if name != "." && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			// A service's data directory may belong to another user. Under a
			// build directory, an unreadable one can hide a report.
			if name != "." && errors.Is(err, fs.ErrPermission) && !slices.Contains(strings.Split(name, "/"), "build") {
				return fs.SkipDir
			}
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		hit := false
		for i, p := range patterns {
			if pathmatch.Match(p, name) {
				matched[i], hit = true, true
			}
		}
		if hit {
			found = append(found, name)
		}
		return nil
	})
	return found, matched, err
}
