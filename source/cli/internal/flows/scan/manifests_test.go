package scanflow

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"lydite/lydite/internal/executil"
)

// The answer is read off the change since the base it is given, and a base
// that names no commit is an error rather than an answer.
func TestManifestsChangedReadsTheChangeSinceTheBase(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if r := executil.RunQuiet(context.Background(), dir, "git", args...); !r.Ok() {
			t.Fatalf("git %v: %v\n%s", args, r.Err, r.Stderr)
		}
	}
	git("init", "-b", "main", ".")
	for _, file := range []string{"a.go", "go.mod", "b.go"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", "-A")
		git("-c", "user.email=t@t", "-c", "user.name=t", "commit", "-m", file)
	}
	for base, want := range map[string]bool{"HEAD~1": false, "HEAD~2": true} {
		if got, err := ManifestsChanged(context.Background(), dir, base, ""); err != nil || got.Changed != want {
			t.Errorf("since %s = (%v, %v), want %v", base, got.Changed, err, want)
		}
	}
	if _, err := ManifestsChanged(context.Background(), dir, "no-such-commit", ""); err == nil {
		t.Error("a base that names no commit was answered")
	}
}
