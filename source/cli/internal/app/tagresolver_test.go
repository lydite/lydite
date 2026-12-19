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

// A TMPDIR that is itself a checkout is never read as the repository git runs
// in: its configuration redirects the server's URL to a place with no tags,
// and the resolution is unaffected.
func TestATagIsResolvedOutsideARepositoryHoldingTheTemporaryDirectory(t *testing.T) {
	server, commit, _ := tagServer(t)
	nowhere := "file://" + t.TempDir() + "/"
	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if out, err := exec.Command("git", "-C", repo, "config", "url."+nowhere+".insteadOf", server+"/").CombinedOutput(); err != nil {
		t.Fatalf("git config: %v\n%s", err, out)
	}
	t.Setenv("TMPDIR", repo)

	sha, err := newTagResolver(server).ResolveTag(context.Background(), "o/r", "v1.0.0")
	if err != nil || sha != commit {
		t.Errorf("resolved %q, %v; want %s with the temporary directory's repository unread", sha, err, commit)
	}
}

// The child's environment holds PATH, the proxy and CA settings this process
// holds, unchanged, and the lookup's own settings — never any other variable
// this process holds, a token or a parent git's command-scope configuration
// among them — and its HOME is the directory it is given — so
// a .netrc under this process's HOME is never one libcurl reads. Its PATH holds
// only absolute entries, since the child resolves a relative or empty one
// against its own working directory, and its ceiling is home's parent, so
// discovery stops at home.
func TestAnLsRemoteEnvironmentCarriesNothingThisProcessHolds(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", "rel:/usr/bin::/bin")
	t.Setenv("GIT_CONFIG_PARAMETERS", "'http.extraheader'='Authorization: x'")
	t.Setenv("GITHUB_TOKEN", "leaked-if-this-test-fails")
	for _, name := range inheritedNetworkEnv {
		t.Setenv(name, "")
	}
	t.Setenv("HTTPS_PROXY", "http://proxy.example:3128")
	t.Setenv("SSL_CERT_FILE", "/etc/ssl/private-ca.pem")
	home := t.TempDir()
	inherited := map[string]bool{}
	for _, kv := range lsRemoteEnv(home) {
		key, value, _ := strings.Cut(kv, "=")
		switch key {
		case "HTTPS_PROXY", "SSL_CERT_FILE":
			if want := os.Getenv(key); value != want {
				t.Errorf("%s = %q, want this process's %q", key, value, want)
			}
			inherited[key] = true
		case "HOME", "XDG_CONFIG_HOME":
			if value != home {
				t.Errorf("%s = %q, want the given %q", key, value, home)
			}
		case "PATH":
			if value != "/usr/bin:/bin" {
				t.Errorf("PATH = %q, want only the absolute entries /usr/bin:/bin", value)
			}
		case "GIT_CEILING_DIRECTORIES":
			if value != filepath.Dir(home) {
				t.Errorf("GIT_CEILING_DIRECTORIES = %q, want home's parent %q", value, filepath.Dir(home))
			}
		case "GIT_TERMINAL_PROMPT", "GIT_ASKPASS", "GIT_CONFIG_NOSYSTEM", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_COUNT":
		default:
			t.Errorf("the child's environment carries %s", kv)
		}
	}
	if !inherited["HTTPS_PROXY"] || !inherited["SSL_CERT_FILE"] {
		t.Errorf("inherited = %v, want HTTPS_PROXY and SSL_CERT_FILE", inherited)
	}
}

// A resolution that fails answers no commit alongside its error.
func TestAFailedResolutionAnswersNoCommit(t *testing.T) {
	server, _, _ := tagServer(t)
	r := newTagResolver(server)
	for _, c := range []struct{ repository, tag string }{
		{"o/r", "v9.9.9"},
		{"o/missing", "v1.0.0"},
		{"-o/r", "v1.0.0"},
		{"o/r", ""},
		{"o/r", "v1 v2"},
	} {
		if sha, err := r.lsRemote(context.Background(), c.repository, c.tag); err == nil || sha != "" {
			t.Errorf("%s@%s answered %q, %v; want an error and no commit", c.repository, c.tag, sha, err)
		}
	}
}
