package gitstate

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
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

func TestAHistoryIsReadFromASubdirectoryOfTheCheckout(t *testing.T) {
	dir := historyRepo(t, "refs/heads/lydite", map[string]string{ledger.Dir + "/2026-09.ndjson": recordLine})
	sub := filepath.Join(dir, "nested", "deeper")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	got := ReadLocalHistory(context.Background(), sub, "main")
	if got.State != contract.HistoryRead || len(got.History.Records) != 1 {
		t.Fatalf("got state %q, %d records (%s)", got.State, len(got.History.Records), got.Detail)
	}
}

// commitOn adds a commit holding a ledger file named name on top of parent
// (a ref), and points ref at it.
func commitOn(t *testing.T, dir, parent, ref, name string) {
	t.Helper()
	run := gitRunner(t, context.Background())
	run(dir, "checkout", "--detach", parent)
	if err := os.WriteFile(filepath.Join(dir, ledger.Dir, name), []byte(recordLine), 0o600); err != nil {
		t.Fatal(err)
	}
	run(dir, "add", "-A")
	run(dir, "commit", "-m", "more state")
	run(dir, "update-ref", ref, "HEAD")
	run(dir, "checkout", "main")
}

func TestWhenBothRefsExistTheOneDescendingFromTheOtherIsRead(t *testing.T) {
	const local, origin = "refs/heads/lydite", "refs/remotes/origin/lydite"
	cases := []struct {
		name    string
		build   func(t *testing.T, dir string)
		records int
	}{
		{"local behind origin reads origin", func(t *testing.T, dir string) {
			commitOn(t, dir, local, origin, "2026-10.ndjson")
		}, 2},
		{"local ahead of origin reads local", func(t *testing.T, dir string) {
			run := gitRunner(t, context.Background())
			run(dir, "update-ref", origin, local)
			commitOn(t, dir, local, local, "2026-10.ndjson")
		}, 2},
		{"diverged reads origin", func(t *testing.T, dir string) {
			run := gitRunner(t, context.Background())
			run(dir, "update-ref", "refs/tmp/base", local)
			commitOn(t, dir, "refs/tmp/base", origin, "2026-10.ndjson")
			commitOn(t, dir, origin, origin, "2026-11.ndjson")
			commitOn(t, dir, "refs/tmp/base", local, "2026-12.ndjson")
		}, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := historyRepo(t, local, map[string]string{ledger.Dir + "/2026-09.ndjson": recordLine})
			tc.build(t, dir)
			got := ReadLocalHistory(context.Background(), dir, "main")
			if got.State != contract.HistoryRead || len(got.History.Records) != tc.records {
				t.Fatalf("state %q, %d records (%s), want read with %d", got.State, len(got.History.Records), got.Detail, tc.records)
			}
		})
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

// tarOf is a tar holding entries, in order.
func tarOf(t *testing.T, entries []tar.Header, bodies []string) string {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for i := range entries {
		entries[i].Size = int64(len(bodies[i]))
		if err := tw.WriteHeader(&entries[i]); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(bodies[i])); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "a.tar")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExtractUnpacksDirectoriesAndFiles(t *testing.T) {
	archive := tarOf(t, []tar.Header{
		{Name: "pax", Typeflag: tar.TypeXGlobalHeader},
		{Name: "d/", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: "d/sub/f.txt", Typeflag: tar.TypeReg, Mode: 0o644},
	}, []string{"", "", "hello"})
	dir := t.TempDir()
	if err := extract(archive, dir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "d", "sub", "f.txt"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestExtractRefusesWhatItCannotPlaceInsideTheDirectory(t *testing.T) {
	cases := map[string][]tar.Header{
		"an escaping file":    {{Name: "../out.txt", Typeflag: tar.TypeReg, Mode: 0o644}},
		"an escaping dir":     {{Name: "../d", Typeflag: tar.TypeDir, Mode: 0o755}},
		"a symlink":           {{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "/etc"}},
		"a file under a file": {{Name: "f", Typeflag: tar.TypeReg, Mode: 0o644}, {Name: "f/g", Typeflag: tar.TypeReg, Mode: 0o644}},
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			bodies := make([]string, len(entries))
			if err := extract(tarOf(t, entries, bodies), dir); err == nil {
				t.Fatal("extracted, want a refusal")
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "out.txt")); err == nil {
				t.Fatal("a file was written outside the directory")
			}
		})
	}
}

func TestExtractFailsOnAMissingOrCorruptArchiveOrDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := extract(filepath.Join(dir, "none.tar"), dir); err == nil {
		t.Error("a missing archive extracted")
	}
	good := tarOf(t, []tar.Header{{Name: "f", Typeflag: tar.TypeReg, Mode: 0o644}}, []string{"x"})
	if err := extract(good, filepath.Join(dir, "none")); err == nil {
		t.Error("a missing directory extracted into")
	}
	bad := filepath.Join(dir, "bad.tar")
	if err := os.WriteFile(bad, bytes.Repeat([]byte("x"), 1024), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extract(bad, dir); err == nil {
		t.Error("a corrupt archive extracted")
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

func TestCopyEntryReportsAFailedCopy(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := copyEntry(root, "f", failingReader{}); err == nil {
		t.Fatal("a failed copy reported success")
	}
	if err := copyEntry(root, "g", strings.NewReader("ok")); err != nil {
		t.Fatal(err)
	}
	if err := copyEntry(root, "g", strings.NewReader("ok")); err == nil {
		t.Fatal("an existing file was overwritten")
	}
}

func TestUnavailableCarriesTheTrimmedDetailElseTheError(t *testing.T) {
	err := errors.New("boom")
	if got := unavailable(err, "  stderr text \n"); got.State != contract.HistoryUnavailable || got.Detail != "stderr text" {
		t.Errorf("got %+v, want the trimmed stderr", got)
	}
	if got := unavailable(err, " \n"); got.Detail != "boom" {
		t.Errorf("got %+v, want the error text", got)
	}
}

func TestABranchThatCannotNameAHistoryPathIsUnavailable(t *testing.T) {
	dir := historyRepo(t, "refs/heads/lydite", map[string]string{ledger.Dir + "/2026-09.ndjson": recordLine})
	got := ReadLocalHistory(context.Background(), dir, "../escape")
	if got.State != contract.HistoryUnavailable || got.Detail == "" {
		t.Fatalf("state = %q detail %q, want unavailable with a detail", got.State, got.Detail)
	}
}

func TestAMissingRefIsUnavailableToList(t *testing.T) {
	dir := historyRepo(t, "", nil)
	if got := readRef(context.Background(), dir, "refs/heads/absent", "main"); got.State != contract.HistoryUnavailable {
		t.Fatalf("state = %q, want unavailable", got.State)
	}
}

func TestAHistoryIsUnavailableWhenNoScratchDirectoryCanBeMade(t *testing.T) {
	dir := historyRepo(t, "refs/heads/lydite", map[string]string{ledger.Dir + "/2026-09.ndjson": recordLine})
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "absent"))
	if got := ReadLocalHistory(context.Background(), dir, "main"); got.State != contract.HistoryUnavailable {
		t.Fatalf("state = %q, want unavailable", got.State)
	}
}
