package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// tagServer is a file:// server holding one bare repository, o/r, with a
// lightweight tag, an annotated tag, and a tag of that annotated tag.
func tagServer(t *testing.T) (server, commit, annotatedObject string) {
	t.Helper()
	root := t.TempDir()
	work := filepath.Join(root, "work")
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.MkdirAll(work, 0o750); err != nil {
		t.Fatal(err)
	}
	git(work, "init", "-q")
	git(work, "commit", "-q", "--allow-empty", "-m", "c")
	commit = git(work, "rev-parse", "HEAD")
	git(work, "tag", "v1.0.0")
	git(work, "tag", "-a", "-m", "a", "v1.1.0")
	git(work, "tag", "-a", "-m", "n", "v1.2.0", "v1.1.0")
	annotatedObject = git(work, "rev-parse", "v1.1.0")
	git(root, "clone", "-q", "--bare", work, filepath.Join(root, "o", "r"))
	return "file://" + root, commit, annotatedObject
}

func TestATagResolvesToTheCommitItNames(t *testing.T) {
	server, commit, object := tagServer(t)
	if object == commit {
		t.Fatal("the annotated tag's object is the commit itself; the fixture proves nothing")
	}
	r := newTagResolver(server)
	for _, tag := range []string{"v1.0.0", "v1.1.0", "v1.2.0"} {
		sha, err := r.ResolveTag(context.Background(), "o/r", tag)
		if err != nil {
			t.Fatalf("%s: %v", tag, err)
		}
		if sha != commit {
			t.Errorf("%s resolved to %s, want the commit %s", tag, sha, commit)
		}
	}
}

func TestATagThatCannotBeResolvedIsAnError(t *testing.T) {
	server, _, _ := tagServer(t)
	r := newTagResolver(server)
	for _, c := range []struct{ repository, tag string }{
		{"o/r", "v9.9.9"},
		{"o/missing", "v1.0.0"},
		{"-o/r", "v1.0.0"},
		{"o/r", "--upload-pack=x"},
		{"o/r", "v1 v2"},
		{"../r", "v1.0.0"},
		{"o", "v1.0.0"},
	} {
		if sha, err := r.ResolveTag(context.Background(), c.repository, c.tag); err == nil {
			t.Errorf("%s@%s resolved to %q, want an error", c.repository, c.tag, sha)
		}
	}
}

func TestATagIsResolvedOncePerRun(t *testing.T) {
	server, commit, _ := tagServer(t)
	r := newTagResolver(server)
	if _, err := r.ResolveTag(context.Background(), "o/r", "v1.0.0"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(strings.TrimPrefix(server, "file://")); err != nil {
		t.Fatal(err)
	}
	sha, err := r.ResolveTag(context.Background(), "o/r", "v1.0.0")
	if err != nil || sha != commit {
		t.Errorf("a second resolution answered %q, %v; want the remembered %s", sha, err, commit)
	}
}

func TestAnEmptyServerIsGitHub(t *testing.T) {
	if got := newTagResolver("").server; got != "https://github.com" {
		t.Errorf("server = %q", got)
	}
}

// Neither the working directory's repository configuration nor the global
// configuration is read: both redirect the server's URL to a place with no
// tags, and the resolution is unaffected.
func TestATagIsResolvedWithoutReadingAnyGitConfiguration(t *testing.T) {
	server, commit, _ := tagServer(t)
	nowhere := "file://" + t.TempDir() + "/"

	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if out, err := exec.Command("git", "-C", repo, "config", "url."+nowhere+".insteadOf", server+"/").CombinedOutput(); err != nil {
		t.Fatalf("git config: %v\n%s", err, out)
	}
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, []byte("[url \""+nowhere+"\"]\n\tinsteadOf = "+server+"/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Chdir(repo)

	sha, err := newTagResolver(server).ResolveTag(context.Background(), "o/r", "v1.0.0")
	if err != nil || sha != commit {
		t.Errorf("resolved %q, %v; want %s with no git configuration read", sha, err, commit)
	}
}

// Command-scope configuration a parent git exported is not inherited: it
// redirects the server's URL to a place with no tags, and the resolution is
// unaffected.
func TestATagIsResolvedWithoutInheritedCommandScopeConfiguration(t *testing.T) {
	server, commit, _ := tagServer(t)
	nowhere := "file://" + t.TempDir() + "/"
	t.Setenv("GIT_CONFIG_PARAMETERS", "'url."+nowhere+".insteadOf'='"+server+"/'")
	if out, err := exec.Command("git", "ls-remote", "--", server+"/o/r").CombinedOutput(); err == nil {
		t.Fatalf("an inheriting git still reached the server, so the fixture proves nothing:\n%s", out)
	}

	sha, err := newTagResolver(server).ResolveTag(context.Background(), "o/r", "v1.0.0")
	if err != nil || sha != commit {
		t.Errorf("resolved %q, %v; want %s with no inherited configuration applied", sha, err, commit)
	}
}

// The child's environment holds PATH and the lookup's own settings, never a
// variable this process holds, and its HOME is the directory it is given — so
// a .netrc under this process's HOME is never one libcurl reads.
func TestAnLsRemoteEnvironmentCarriesNothingThisProcessHolds(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_PARAMETERS", "'http.extraheader'='Authorization: x'")
	t.Setenv("GITHUB_TOKEN", "leaked-if-this-test-fails")
	home := t.TempDir()
	for _, kv := range lsRemoteEnv(home) {
		key, value, _ := strings.Cut(kv, "=")
		switch key {
		case "HOME", "XDG_CONFIG_HOME":
			if value != home {
				t.Errorf("%s = %q, want the given %q", key, value, home)
			}
		case "PATH", "GIT_TERMINAL_PROMPT", "GIT_ASKPASS", "GIT_CONFIG_NOSYSTEM", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_COUNT", "GIT_CEILING_DIRECTORIES":
		default:
			t.Errorf("the child's environment carries %s", kv)
		}
	}
}
