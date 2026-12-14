package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"lydite/lydite/internal/executil"
)

// defaultServerURL is the host a tag is resolved on when the run names none.
const defaultServerURL = "https://github.com"

// tagResolveTimeout bounds one `git ls-remote`: a host that never answers
// leaves the pin unmeasured rather than the review waiting on it.
const tagResolveTimeout = 30 * time.Second

// repositoryPattern is an "owner/name" a URL is built from, and safeTag what
// a tag may hold. Neither admits a leading '-', whitespace or anything git
// reads as revision syntax, so neither can reach git as an option or a
// different ref than the one named.
var (
	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*/[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	unsafeTag         = regexp.MustCompile(`[\x00-\x20\x7f~^:?*\[\\]|\.\.|^-|@\{`)
)

// gitTagResolver resolves a tag with an unauthenticated `git ls-remote`
// against the run's server, and remembers every answer — a failure included —
// per (repository, tag) for the life of the run. It is safe for concurrent use.
type gitTagResolver struct {
	server string

	mu    sync.Mutex
	cache map[string]*tagAnswer
}

type tagAnswer struct {
	once sync.Once
	sha  string
	err  error
}

// newTagResolver resolves tags on server, a base URL such as
// GITHUB_SERVER_URL holds; empty is github.com.
func newTagResolver(server string) *gitTagResolver {
	if server == "" {
		server = defaultServerURL
	}
	return &gitTagResolver{server: strings.TrimRight(server, "/"), cache: map[string]*tagAnswer{}}
}

func (r *gitTagResolver) ResolveTag(ctx context.Context, repository, tag string) (string, error) {
	r.mu.Lock()
	a, ok := r.cache[repository+"\x00"+tag]
	if !ok {
		a = &tagAnswer{}
		r.cache[repository+"\x00"+tag] = a
	}
	r.mu.Unlock()
	a.once.Do(func() { a.sha, a.err = r.lsRemote(ctx, repository, tag) })
	return a.sha, a.err
}

// lsRemote asks the host for the tag and its peeled form. An annotated tag's
// `^{}` line names the commit it finally points at, through any nesting of
// tag objects, so it wins over the tag object's own line; a lightweight tag
// has only the one line, naming the commit itself.
func (r *gitTagResolver) lsRemote(ctx context.Context, repository, tag string) (string, error) {
	if !repositoryPattern.MatchString(repository) || strings.Contains(repository, "..") {
		return "", fmt.Errorf("%q is not an owner/name repository", repository)
	}
	if tag == "" || unsafeTag.MatchString(tag) {
		return "", fmt.Errorf("%q is not a tag name", tag)
	}
	ctx, cancel := context.WithTimeout(ctx, tagResolveTimeout)
	defer cancel()
	ref := "refs/tags/" + tag
	// No credential of any kind is offered. git runs in a directory that is no
	// repository, with the system and global configuration switched off, so a
	// header or helper the checkout persisted (actions/checkout writes an
	// http.extraheader carrying the job's token) is never read; a helper and
	// an extra header are also cleared outright, and nothing can prompt, so a
	// private repository fails rather than waiting on an answer nobody gives.
	env := []string{
		"GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_COUNT=0",
		"GIT_DIR=", "GIT_CEILING_DIRECTORIES=" + os.TempDir(),
	}
	res := executil.RunOutputBounded(ctx, os.TempDir(), env, io.Discard, 0,
		"git", "-c", "credential.helper=", "-c", "http.extraheader=", "ls-remote", "--", r.server+"/"+repository, ref, ref+"^{}")
	if !res.Ok() {
		return "", fmt.Errorf("resolving %s@%s: %w", repository, tag, res.Err)
	}
	var direct, peeled string
	for line := range strings.Lines(res.Output) {
		sha, name, ok := strings.Cut(strings.TrimSpace(line), "\t")
		switch {
		case !ok:
		case name == ref:
			direct = sha
		case name == ref+"^{}":
			peeled = sha
		}
	}
	if peeled != "" {
		return peeled, nil
	}
	if direct != "" {
		return direct, nil
	}
	return "", fmt.Errorf("%s has no tag %s", repository, tag)
}
