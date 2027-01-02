package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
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
	found, matched, err := matchReports(root.FS(), patterns)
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
	found, _, err := matchReports(root.FS(), patterns)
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

// MatchReports is FindReports for a caller to whom a pattern matching nothing is
// an answer: a filtered run writes reports for the modules it ran a test in.
func MatchReports(dir string, patterns []string) ([]string, error) {
	if len(patterns) == 0 {
		return nil, nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	found, _, err := matchReports(root.FS(), patterns)
	return found, err
}

// ErrReportsLost reports that reports set aside could not all be put back, so
// what is at their paths no longer describes the run that wrote them.
var ErrReportsLost = errors.New("not every report could be put back")

// SetAsideReports takes every file under dir that patterns match out of the
// way of a second run writing to the same paths. restore puts them back in
// place of whatever that run wrote there. One that cannot be taken fails the
// call, with those already taken put back.
//
// They are held in memory, since a copy in the tree could itself match a
// pattern and be read as the second run's.
func SetAsideReports(dir string, patterns []string) (restore func() error, err error) {
	names, err := MatchReports(dir, patterns)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	held := make(map[string][]byte, len(names))
	for _, name := range names {
		if held[name], err = root.ReadFile(name); err != nil {
			return nil, err
		}
	}
	if err := ClearReports(dir, patterns); err != nil {
		left, leftErr := MatchReports(dir, patterns)
		for _, name := range left {
			delete(held, name)
		}
		return nil, errors.Join(err, leftErr, putBack(dir, patterns, held))
	}
	return func() error {
		if err := ClearReports(dir, patterns); err != nil {
			return errors.Join(ErrReportsLost, err, putBack(dir, patterns, held))
		}
		return putBack(dir, patterns, held)
	}, nil
}

// putBack writes every held report, by name, where it was read from. One that
// cannot be written does not keep the rest from it, and its error holds
// ErrReportsLost.
//
// Each is looked for as a report is once all are written: one written through a
// directory the second run replaced with a symlink is where no reader finds it.
func putBack(dir string, patterns []string, held map[string][]byte) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return errors.Join(ErrReportsLost, err)
	}
	defer func() { _ = root.Close() }()
	var errs []error
	names := slices.Sorted(maps.Keys(held))
	for _, name := range names {
		err := root.MkdirAll(path.Dir(name), 0o750)
		if err == nil {
			err = replaceFile(root, name, held[name])
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	if len(errs) == 0 {
		found, err := MatchReports(dir, patterns)
		if err != nil {
			errs = append(errs, err)
		} else {
			for _, name := range names {
				if !slices.Contains(found, name) {
					errs = append(errs, fmt.Errorf("%s: not found where it was written", name))
				}
			}
		}
	}
	if len(errs) > 0 {
		return errors.Join(append([]error{ErrReportsLost}, errs...)...)
	}
	return nil
}

// replaceFile writes a new file at name, in place of whatever is there. A
// symlink left there is removed and not followed, and a named pipe is not
// opened, which would wait for a reader.
func replaceFile(root *os.Root, name string, data []byte) error {
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

// matchReports is the regular files of tree that patterns match, and which of
// the patterns matched one. A symlink is neither followed nor matched, so
// nothing outside tree is read or removed through it.
func matchReports(tree fs.FS, patterns []string) ([]string, []bool, error) {
	var found []string
	matched := make([]bool, len(patterns))
	err := fs.WalkDir(tree, ".", func(name string, d fs.DirEntry, err error) error {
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
