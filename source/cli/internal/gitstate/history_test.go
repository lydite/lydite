package gitstate

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/ledger"
)

const recordLine = `{"branch":"main","commit":"abc"}` + "\n"

// historyRepo is a repository whose lydite branch holds files, checked out
// as the given ref.
func historyRepo(t *testing.T, ref string, files map[string]string) string {
	t.Helper()
	ctx := context.Background()
	run := gitRunner(t, ctx)
	dir := t.TempDir()
	run(dir, "init", "-b", "main", ".")
	run(dir, "config", "user.email", "t@t")
	run(dir, "config", "user.name", "t")
	run(dir, "commit", "--allow-empty", "-m", "base")
	if files != nil {
		run(dir, "checkout", "--orphan", "tmp-state")
		for name, content := range files {
			p := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		run(dir, "add", "-A")
		run(dir, "commit", "-m", "state")
		run(dir, "update-ref", ref, "HEAD")
		run(dir, "checkout", "main")
		run(dir, "branch", "-D", "tmp-state")
	}
	return dir
}

func TestNoLyditeRefReadsAsNoRef(t *testing.T) {
	dir := historyRepo(t, "", nil)
	if got := ReadLocalHistory(context.Background(), dir, "main"); got.State != contract.HistoryNoRef {
		t.Fatalf("state = %q, want no-ref", got.State)
	}
}

func TestAHistoryIsReadFromTheLocalBranchAndFromOrigin(t *testing.T) {
	for _, ref := range []string{"refs/heads/lydite", "refs/remotes/origin/lydite"} {
		dir := historyRepo(t, ref, map[string]string{ledger.Dir + "/2026-09.ndjson": recordLine + "not json\n"})
		got := ReadLocalHistory(context.Background(), dir, "main")
		if got.State != contract.HistoryRead || len(got.History.Records) != 1 || got.History.Skipped != 1 {
			t.Fatalf("%s: got state %q, %d records, %d skipped (%s)", ref, got.State, len(got.History.Records), got.History.Skipped, got.Detail)
		}
	}
}

func TestARefWithoutAHistoryDirectoryReadsAsNoHistory(t *testing.T) {
	dir := historyRepo(t, "refs/heads/lydite", map[string]string{"v4/x.json": "{}"})
	if got := ReadLocalHistory(context.Background(), dir, "main"); got.State != contract.HistoryNoHistory {
		t.Fatalf("state = %q, want no-history", got.State)
	}
}

func TestAnUnreadableRefIsUnavailable(t *testing.T) {
	dir := historyRepo(t, "refs/heads/lydite", map[string]string{ledger.Dir + "/2026-09.ndjson": recordLine})
	ref := filepath.Join(dir, ".git", "refs", "heads", "lydite")
	if err := os.WriteFile(ref, []byte("0123456789012345678901234567890123456789\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ReadLocalHistory(context.Background(), dir, "main"); got.State != contract.HistoryUnavailable || got.Detail == "" {
		t.Fatalf("state = %q detail %q, want unavailable with a detail", got.State, got.Detail)
	}
}

func TestADirectoryThatIsNoRepositoryIsUnavailable(t *testing.T) {
	if got := ReadLocalHistory(context.Background(), t.TempDir(), "main"); got.State != contract.HistoryUnavailable {
		t.Fatalf("state = %q, want unavailable", got.State)
	}
}
