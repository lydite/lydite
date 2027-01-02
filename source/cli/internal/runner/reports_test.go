package runner

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"
)

func writeFiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAnInvocationWritesCoverageWhenItNamesAReport(t *testing.T) {
	for _, tc := range []struct {
		inv  Invocation
		want bool
	}{
		{Invocation{}, false},
		{Invocation{CoverageReport: "cover.out"}, true},
		{Invocation{CoverageReports: []string{"*.xml"}}, true},
	} {
		if got := tc.inv.WritesCoverage(); got != tc.want {
			t.Errorf("%+v: WritesCoverage = %v, want %v", tc.inv, got, tc.want)
		}
	}
}

// vanishing is a tree whose directory gone is removed between being listed and
// being read.
type vanishing struct {
	fstest.MapFS
	gone string
}

func (v vanishing) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == v.gone {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	return v.MapFS.ReadDir(name)
}

func TestADirectoryRemovedUnderTheWalkFailsOnlyWhenItIsTheRoot(t *testing.T) {
	files := fstest.MapFS{"build/r/TEST-a.xml": {}, "data/file": {}}
	patterns := []string{"**/build/r/TEST-*.xml"}
	got, _, err := matchReports(vanishing{files, "data"}, patterns)
	if want := []string{"build/r/TEST-a.xml"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("matchReports = %v, %v, want %v", got, err, want)
	}
	if _, _, err := matchReports(vanishing{files, "."}, patterns); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err = %v, want the missing root reported", err)
	}
}

func TestReportsAreMatchedInsideTheComponentAndClearedThere(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	writeFiles(t, dir, "app/build/r/TEST-a.xml", "build/r/TEST-b.xml", "build/r/other.xml")
	writeFiles(t, outside, "build/r/TEST-c.xml")
	if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "build/r/TEST-c.xml"), filepath.Join(dir, "build/r/TEST-d.xml")); err != nil {
		t.Fatal(err)
	}

	// The two patterns overlap, and a file both match is one report.
	patterns := []string{"**/build/r/TEST-*.xml", "app/build/r/TEST-a.xml"}
	want := []string{"app/build/r/TEST-a.xml", "build/r/TEST-b.xml"}
	got, err := FindReports(dir, patterns)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("FindReports = %v, %v, want %v", got, err, want)
	}
	if _, err := FindReports(dir, append(patterns, "lib/*.xml")); err == nil || !strings.Contains(err.Error(), "lib/*.xml") {
		t.Errorf("err = %v, want it to name the pattern that matched nothing", err)
	}

	if err := ClearReports(dir, patterns); err != nil {
		t.Fatal(err)
	}
	// The first pattern matches both reports, so one left behind answers it.
	if got, err := FindReports(dir, patterns[:1]); err == nil {
		t.Errorf("reports left after clearing: %v", got)
	}
	for _, kept := range []string{filepath.Join(dir, "build/r/other.xml"), filepath.Join(outside, "build/r/TEST-c.xml")} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("clearing removed a file no pattern names: %v", err)
		}
	}
}

// The background sleep holds the output open, so a run that kills only its
// leader waits the whole of it out.
func TestAnInvocationWithItsOwnProcessGroupIsKilledWhole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	inv := Invocation{Name: "sh", Args: []string{"-c", "sleep 4 & wait"}, OwnProcessGroup: true}
	start := time.Now()
	res := inv.Run(ctx, t.TempDir(), nil, io.Discard)
	if res.Ok() || time.Since(start) > 3*time.Second {
		t.Errorf("ok = %v after %s, want the group killed at the deadline", res.Ok(), time.Since(start))
	}
}

func TestAnUnreadableDirectoryFailsOnlyWhereItCanHideAReport(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every directory")
	}
	dir := t.TempDir()
	writeFiles(t, dir, "app/build/r/TEST-a.xml", "data/pg/file")
	lock := func(name string) {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.Chmod(full, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(full, 0o700) }) // #nosec G302 -- the directory has to be removable
	}
	patterns := []string{"**/build/r/TEST-*.xml"}
	lock("data/pg")
	if got, err := FindReports(dir, patterns); err != nil || len(got) != 1 {
		t.Errorf("FindReports = %v, %v, want the one report", got, err)
	}
	if err := ClearReports(dir, patterns); err != nil {
		t.Errorf("ClearReports: %v", err)
	}
	lock("app/build")
	if _, err := FindReports(dir, patterns); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("FindReports err = %v, want permission denied", err)
	}
	if err := ClearReports(dir, patterns); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("ClearReports err = %v, want permission denied", err)
	}
}

func TestReportsSetAsideComeBackInPlaceOfTheSecondRuns(t *testing.T) {
	dir := t.TempDir()
	patterns := []string{"**/build/*.xml"}
	put := func(name, body string) {
		t.Helper()
		writeFiles(t, dir, name)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("app/build/a.xml", "run 1")
	restore, err := SetAsideReports(dir, patterns)
	if err != nil {
		t.Fatal(err)
	}
	if left, err := MatchReports(dir, patterns); err != nil || len(left) != 0 {
		t.Fatalf("%v (%v) left for the second run to be read from", left, err)
	}
	// The second run drops run 1's directory and writes a report of its own.
	if err := os.RemoveAll(filepath.Join(dir, "app")); err != nil {
		t.Fatal(err)
	}
	put("lib/build/b.xml", "run 2")
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	if got, err := MatchReports(dir, patterns); err != nil || !slices.Equal(got, []string{"app/build/a.xml"}) {
		t.Errorf("reports = %v (%v), want run 1's alone", got, err)
	}
	if body, err := os.ReadFile(filepath.Join(dir, "app/build/a.xml")); err != nil || string(body) != "run 1" { // #nosec G304 -- under the test's own temporary directory
		t.Errorf("the report holds %q (%v), want run 1's", body, err)
	}
}

func TestReportsInADirectoryThatIsGoneCannotBeSetAside(t *testing.T) {
	for _, patterns := range [][]string{{"*.xml"}, nil} {
		if _, err := SetAsideReports(filepath.Join(t.TempDir(), "gone"), patterns); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("patterns %q: err = %v, want the missing directory reported", patterns, err)
		}
	}
}

// A report that cannot be read is not held, so nothing is removed.
func TestAReportThatCannotBeReadIsNotSetAside(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	dir := t.TempDir()
	patterns := []string{"**/build/*.xml"}
	names := []string{"app/build/a.xml", "lib/build/b.xml"}
	writeFiles(t, dir, names...)
	if err := os.Chmod(filepath.Join(dir, names[1]), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := SetAsideReports(dir, patterns); !errors.Is(err, fs.ErrPermission) || errors.Is(err, ErrReportsLost) {
		t.Errorf("err = %v, want permission denied with nothing lost", err)
	}
	if got, err := MatchReports(dir, patterns); err != nil || !slices.Equal(got, names) {
		t.Errorf("reports = %v (%v), want both left in place", got, err)
	}
}

// Reports whose whole directory the second run removed have nowhere to go back
// to, which is a loss and not a restore with nothing to do.
func TestReportsWhoseDirectoryIsGoneAreLost(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "component")
	writeFiles(t, dir, "build/a.xml")
	restore, err := SetAsideReports(dir, []string{"**/build/*.xml"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := restore(); !errors.Is(err, ErrReportsLost) || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("restore = %v, want the reports lost with their directory", err)
	}
}

// What holds a report's path and cannot be replaced loses that report by name.
func TestAReportWhosePathCannotBeReplacedIsNamed(t *testing.T) {
	const report = "app/build/a.xml"
	patterns := []string{"**/build/*.xml"}
	for name, tc := range map[string]struct {
		asRoot bool
		leave  func(dir string) error
	}{
		"a directory holding a file": {true, func(dir string) error {
			if err := os.Mkdir(filepath.Join(dir, report), 0o750); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, report, "kept"), nil, 0o600)
		}},
		"a directory nothing can be written in": {false, func(dir string) error {
			return os.Chmod(filepath.Join(dir, "app/build"), 0o500) // #nosec G302 -- a directory nothing can be created in
		}},
	} {
		t.Run(name, func(t *testing.T) {
			if !tc.asRoot && os.Geteuid() == 0 {
				t.Skip("root writes in every directory")
			}
			dir := t.TempDir()
			writeFiles(t, dir, report, "lib/build/b.xml")
			restore, err := SetAsideReports(dir, patterns)
			if err != nil {
				t.Fatal(err)
			}
			if err := tc.leave(dir); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "app/build"), 0o700) }) // #nosec G302 -- the directory has to be removable
			if err := restore(); !errors.Is(err, ErrReportsLost) || !strings.Contains(err.Error(), report+": ") || strings.Contains(err.Error(), "b.xml") {
				t.Errorf("restore = %v, want %s alone named as lost", err, report)
			}
			if got, err := MatchReports(dir, patterns); err != nil || !slices.Equal(got, []string{"lib/build/b.xml"}) {
				t.Errorf("reports = %v (%v), want the other put back", got, err)
			}
		})
	}
}

// Nothing runs after reports that could not all be set aside, and what is
// measured next reads them where the suite left them.
func TestReportsThatCannotAllBeSetAsideAreLeftInPlace(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes a file from every directory")
	}
	dir := t.TempDir()
	patterns := []string{"**/build/*.xml"}
	names := []string{"app/build/a.xml", "lib/build/b.xml"}
	writeFiles(t, dir, names...)
	if err := os.WriteFile(filepath.Join(dir, names[0]), []byte("run 1"), 0o600); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(dir, "lib/build")
	if err := os.Chmod(locked, 0o500); err != nil { // #nosec G302 -- a directory nothing can be removed from
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) }) // #nosec G302 -- the directory has to be removable
	if _, err := SetAsideReports(dir, patterns); !errors.Is(err, fs.ErrPermission) || errors.Is(err, ErrReportsLost) {
		t.Errorf("err = %v, want permission denied with nothing lost", err)
	}
	if got, err := MatchReports(dir, patterns); err != nil || !slices.Equal(got, names) {
		t.Errorf("reports = %v (%v), want both", got, err)
	}
	if body, err := os.ReadFile(filepath.Join(dir, names[0])); err != nil || string(body) != "run 1" { // #nosec G304 -- under the test's own temporary directory
		t.Errorf("the report holds %q (%v), want run 1's", body, err)
	}
}

// One report that cannot be put back does not cost the others, and every one
// that could not is named.
func TestEveryReportSetAsideIsPutBackOrNamed(t *testing.T) {
	dir := t.TempDir()
	patterns := []string{"**/build/*.xml"}
	writeFiles(t, dir, "a/build/a.xml", "b/build/b.xml", "c/build/c.xml")
	restore, err := SetAsideReports(dir, patterns)
	if err != nil {
		t.Fatal(err)
	}
	for _, module := range []string{"a", "b"} {
		if err := os.RemoveAll(filepath.Join(dir, module)); err != nil {
			t.Fatal(err)
		}
		writeFiles(t, dir, module)
	}
	err = restore()
	if !errors.Is(err, ErrReportsLost) || !strings.Contains(err.Error(), "a/build/a.xml") || !strings.Contains(err.Error(), "b/build/b.xml") {
		t.Errorf("err = %v, want both lost reports named", err)
	}
	if got, err := MatchReports(dir, patterns); err != nil || !slices.Equal(got, []string{"c/build/c.xml"}) {
		t.Errorf("reports = %v (%v), want the third put back", got, err)
	}
}

// What the second run leaves at a report's path is replaced and never written
// through: a symlink's target keeps its content, and a pipe with no reader does
// not hold the run up.
func TestAReportReplacesWhatTheSecondRunLeftInItsPlace(t *testing.T) {
	const report = "app/build/report.xml"
	patterns := []string{"**/build/*.xml"}
	for name, tc := range map[string]struct {
		leave func(dir string) error
		lost  bool
	}{
		"a symlink": {func(dir string) error {
			return os.Symlink("../../src/A.kt", filepath.Join(dir, report))
		}, false},
		"a dangling symlink": {func(dir string) error {
			return os.Symlink("nowhere", filepath.Join(dir, report))
		}, false},
		"a named pipe": {func(dir string) error {
			return syscall.Mkfifo(filepath.Join(dir, report), 0o600)
		}, false},
		"a symlink for its directory": {func(dir string) error {
			if err := os.Remove(filepath.Join(dir, "app/build")); err != nil {
				return err
			}
			return os.Symlink("../src", filepath.Join(dir, "app/build"))
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, report, "src/A.kt")
			for file, body := range map[string]string{report: "run 1", "src/A.kt": "source"} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			restore, err := SetAsideReports(dir, patterns)
			if err != nil {
				t.Fatal(err)
			}
			if err := tc.leave(dir); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- restore() }()
			select {
			case err = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("putting the report back never finished")
			}
			if errors.Is(err, ErrReportsLost) != tc.lost || !tc.lost && err != nil {
				t.Errorf("restore = %v, want lost: %v", err, tc.lost)
			}
			if body, err := os.ReadFile(filepath.Join(dir, "src/A.kt")); err != nil || string(body) != "source" { // #nosec G304 -- under the test's own temporary directory
				t.Errorf("the source holds %q (%v), want it untouched", body, err)
			}
			if got, err := MatchReports(dir, patterns); err != nil || tc.lost != (len(got) == 0) {
				t.Errorf("reports = %v (%v), want none lost: %v", got, err, !tc.lost)
			}
			if body, err := os.ReadFile(filepath.Join(dir, report)); err != nil || string(body) != "run 1" { // #nosec G304 -- under the test's own temporary directory
				t.Errorf("the report holds %q (%v), want run 1's", body, err)
			}
		})
	}
}
