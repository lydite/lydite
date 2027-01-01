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
