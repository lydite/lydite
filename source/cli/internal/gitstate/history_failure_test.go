package gitstate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/ledger"
)

// failingGit puts a git on PATH that fails with status 128 whenever one of
// its arguments equals fail, and otherwise runs the real one.
func failingGit(t *testing.T, fail string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = '" + fail + "' ]; then echo boom >&2; exit 128; fi\ndone\nexec " +
		real + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil { //nolint:gosec // an executable test shim
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestAFailedRefLookupIsUnavailableAndAnswersNo(t *testing.T) {
	ctx := context.Background()
	notRepo := t.TempDir()
	if ok, fail := refExists(ctx, notRepo, "refs/heads/x"); ok || fail == nil || fail.State != contract.HistoryUnavailable {
		t.Fatalf("refExists = %v, %+v", ok, fail)
	}
	if ok, fail := isAncestor(ctx, notRepo, "a", "b"); ok || fail == nil || fail.State != contract.HistoryUnavailable {
		t.Fatalf("isAncestor = %v, %+v", ok, fail)
	}
}

func TestAGitFailureAtAnyStepIsUnavailable(t *testing.T) {
	for _, tc := range []struct{ name, fail string }{
		{"top level", "--show-toplevel"},
		{"local ref", "refs/heads/lydite"},
		{"origin ref", "refs/remotes/origin/lydite"},
		{"ancestry", "--is-ancestor"},
		{"tree listing", "ls-tree"},
		{"archive", "archive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := historyRepo(t, "refs/heads/lydite", map[string]string{ledger.Dir + "/2026-09.ndjson": recordLine})
			run := gitRunner(t, context.Background())
			run(dir, "update-ref", "refs/remotes/origin/lydite", "refs/heads/lydite")
			failingGit(t, tc.fail)
			got := ReadLocalHistory(context.Background(), dir, "main")
			if got.State != contract.HistoryUnavailable || got.Detail == "" {
				t.Fatalf("got %+v, want unavailable with a detail", got)
			}
		})
	}
}
