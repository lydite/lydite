package runner

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
	if got, err := FindReports(dir, patterns); err == nil {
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
