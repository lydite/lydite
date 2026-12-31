package treesitter_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/referral"
	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/treesitter"
)

// A Kotlin function that a change takes out of the tree is either still scored
// or its file is referred as unreadable. The tables read a modifier and an
// expression-bodied extension function on a generic type, after a property
// with a bare `private set`, as an assignment with no error node.
func TestAKotlinFunctionReadAsAnAssignmentIsNotLostSilently(t *testing.T) {
	const (
		file = "src/main/kotlin/Hits.kt"
		tail = "\nprivate fun List<Int>.total() = if (size > 3) sum() else 0\n"
		base = "package a\n\nvar hits = 0\n" + tail
		head = "package a\n\nvar hits = 0\n    private set\n" + tail
	)
	scored := func(src string) (names []string, err error) {
		funcs, _, err := treesitter.ScoredFunctions(runner.Kotlin, file, []byte(src))
		for _, f := range funcs {
			names = append(names, f.Name)
		}
		return names, err
	}
	want := []string{"List<Int>.total"}
	if got, err := scored(base); err != nil || !slices.Equal(got, want) {
		t.Fatalf("base: scored %v, err %v, want %v", got, err, want)
	}
	if got, err := scored(head); err == nil && !slices.Equal(got, want) {
		root, language, _ := treesitter.Kotlin.Parse(file, []byte(head))
		var types []string
		for i := range root.ChildCount() {
			types = append(types, root.Child(i).Type(language))
		}
		t.Errorf("head: scored %v with no error, want %v or ErrUnparsed; top level is %v", got, want, types)
	}

	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		r := executil.RunQuietEnv(context.Background(), dir, []string{
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		}, "git", args...)
		if !r.Ok() {
			t.Fatalf("git %v: %v: %s", args, r.Err, r.Stderr)
		}
	}
	commit := func(src string) {
		t.Helper()
		p := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", "-A")
		git("commit", "-qm", "c")
	}
	git("init", "-q")
	commit(base)
	commit(head)
	ch, err := referral.Changes(context.Background(), dir, "HEAD~1")
	if err != nil {
		t.Fatal(err)
	}
	exempt := referral.File{Exemptions: []referral.Exemption{{Name: "all", Reason: "r", Paths: []string{"**"}}}}
	d := referral.Decide(ch, exempt, referral.Evidence{})
	if !d.Referred {
		t.Errorf("Referred = false, Unreadable = %v, want a referral over %s", ch.Unreadable, file)
	}
}
