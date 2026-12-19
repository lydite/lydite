package reportstages

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func TestRenderRefusesABundleWithNoScriptAndADocumentThatIsNotJSON(t *testing.T) {
	if _, err := Render(context.Background(), RenderIn{Bundle: []byte("<p>no script</p>")}); err == nil {
		t.Error("a bundle with no script must be refused")
	}
	in := RenderIn{Bundle: []byte("<script></script>"), Documents: []json.RawMessage{json.RawMessage("{")}}
	if _, err := Render(context.Background(), in); err == nil {
		t.Error("a document that is not JSON must be refused")
	}
}

func TestBaseCommitIsEmptyWithoutABaseOrACommit(t *testing.T) {
	ctx := context.Background()
	if got := baseCommit(ctx, t.TempDir(), LocateOut{Commit: "c"}); got != "" {
		t.Errorf("no base: %q", got)
	}
	if got := baseCommit(ctx, t.TempDir(), LocateOut{Base: "main"}); got != "" {
		t.Errorf("no commit: %q", got)
	}
}

func TestBaseCommitIsTheTipOnTheBaseAndTheMergeBaseElsewhere(t *testing.T) {
	ctx := context.Background()
	dir := repo(t, "")
	tip := revParse(t, dir, "HEAD")
	if got := baseCommit(ctx, dir, LocateOut{Branch: "main", Base: "main", Commit: tip}); got != tip {
		t.Errorf("on the base: %q, want %q", got, tip)
	}
	git(t, dir, "checkout", "-q", "-b", "feature")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "work")
	head := revParse(t, dir, "HEAD")
	if got := baseCommit(ctx, dir, LocateOut{Branch: "feature", Base: "main", Commit: head}); got != tip {
		t.Errorf("off the base: %q, want the merge-base %q", got, tip)
	}
	if got := baseCommit(ctx, dir, LocateOut{Branch: "feature", Base: "gone", Commit: head}); got != "" {
		t.Errorf("unknown base: %q", got)
	}
}

func TestBaseBranchReadsTheRemoteDefaultThenAUniqueMainOrMaster(t *testing.T) {
	ctx := context.Background()
	dir := repo(t, "")
	if got := baseBranch(ctx, dir); got != "main" {
		t.Errorf("only main: %q", got)
	}
	git(t, dir, "branch", "master")
	if got := baseBranch(ctx, dir); got != "" {
		t.Errorf("both main and master: %q, want empty", got)
	}
	git(t, dir, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	git(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	if got := baseBranch(ctx, dir); got != "trunk" {
		t.Errorf("remote default: %q, want trunk", got)
	}
	if got := baseBranch(ctx, t.TempDir()); got != "" {
		t.Errorf("not a repository: %q", got)
	}
}

func revParse(t *testing.T, dir, ref string) string {
	t.Helper()
	out, err := gitOutput(dir, "rev-parse", ref)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}
