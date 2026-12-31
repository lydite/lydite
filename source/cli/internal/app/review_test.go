package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lydite/lydite/internal/cargotool"
	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/referral"
	"lydite/lydite/internal/reviewdecision"
	"lydite/lydite/internal/rust"
	"lydite/lydite/internal/ui"
)

// reviewRepo commits baseFiles as the base revision, then headFiles on top,
// and returns the repo directory and the base SHA.
func reviewRepo(t *testing.T, baseFiles, headFiles map[string]string) (string, string) {
	t.Helper()
	return reviewRepoSaying(t, baseFiles, headFiles, "head")
}

// reviewRepoSaying is reviewRepo with the head commit's message spelled out,
// which is one of the two places a breaking change is declared.
func reviewRepoSaying(t *testing.T, baseFiles, headFiles map[string]string, message string) (string, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		r := executil.RunQuiet(ctx, dir, "git", args...)
		if !r.Ok() {
			t.Fatalf("git %v: %v\n%s", args, r.Err, r.Output)
		}
		return strings.TrimSpace(r.Output)
	}
	write := func(files map[string]string) {
		t.Helper()
		for name, body := range files {
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	run("init", "-b", "main")
	run("config", "user.email", "t@example.com")
	run("config", "user.name", "t")
	write(baseFiles)
	run("add", "-A")
	run("commit", "-m", "base")
	base := run("rev-parse", "HEAD")
	write(headFiles)
	run("add", "-A")
	run("commit", "-m", message)
	return dir, base
}

// runReview runs review against dir and base, returning everything it wrote
// to either stream and the error its run returned. A command line refused
// before the run starts returns an error naming its exit code, so a refusal
// is never read as a run that succeeded.
func runReview(t *testing.T, dir, base string, extra ...string) (string, error) {
	t.Helper()
	args := append([]string{"review", "--dir", dir, "--base", base, "--no-color"}, extra...)
	run := executeCmd(context.Background(), newReviewCmd(), args...)
	out := run.Stdout + run.Stderr
	if run.Err == nil && run.Code != 0 {
		return out, fmt.Errorf("review exited %d before running: %s", run.Code, run.Stderr)
	}
	return out, run.Err
}

// The exemption set is read from the base commit, never from the branch. A
// change that widens the gate must get no benefit from its own widening —
// otherwise one pull request can declare itself exempt, which is the entire
// attack this ordering removes.
func TestReviewReadsExemptionsFromTheBaseNotTheBranch(t *testing.T) {
	selfServing := "exemptions:\n  - name: anything\n    reason: it is fine, trust me\n    paths: [\"**\"]\n"
	dir, base := reviewRepo(t,
		map[string]string{"README.md": "hello"},
		map[string]string{referral.FileName: selfServing, "src/auth.go": "package src"},
	)

	out, err := runReview(t, dir, base)
	if err == nil {
		t.Fatalf("a branch that exempts itself must not pass:\n%s", out)
	}
	// The isolation gate fires first here, because a branch writing itself
	// an exemption alongside the code it wants exempted is exactly the shape
	// isolation refuses. What this pins either way is that the branch's own
	// file never granted anything.
	if strings.Contains(out, "exempt:") {
		t.Errorf("the branch's own exemption file must never grant a pass:\n%s", out)
	}
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code == 0 {
		t.Fatalf("expected a non-zero verdict, got %v", err)
	}
}

// With the exemption in place at the base, the same shape of change goes
// through unattended.
func TestReviewPassesWhenTheBaseDeclaresAMatchingExemption(t *testing.T) {
	exemptions := "exemptions:\n  - name: readme-only\n    reason: prose changes nothing executable\n    paths: [\"README.md\"]\n"
	dir, base := reviewRepo(t,
		map[string]string{referral.FileName: exemptions, "README.md": "hello"},
		map[string]string{"README.md": "hello again"},
	)

	out, err := runReview(t, dir, base)
	if err != nil {
		t.Fatalf("expected an unattended pass, got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "exempt: readme-only") {
		t.Errorf("a pass must name the declaration that allowed it, got:\n%s", out)
	}
}

// An uncovered path and an unsatisfied condition are different things to act
// on, and the referral must say which happened: a declared exemption that
// simply does not cover the change must never be reported as one that
// covered it and then failed its condition.
func TestReviewNamesUncoveredPathsRatherThanAnUnsatisfiedCondition(t *testing.T) {
	exemptions := "exemptions:\n  - name: readme-only\n    reason: prose changes nothing executable\n    paths: [\"README.md\"]\n"
	dir, base := reviewRepo(t,
		map[string]string{referral.FileName: exemptions, "README.md": "hello"},
		map[string]string{"src/auth.go": "package src"},
	)

	out, err := runReview(t, dir, base)
	if err == nil {
		t.Fatalf("a path no exemption covers must refer:\n%s", out)
	}
	if strings.Contains(out, "conditional exemption covers the paths") {
		t.Errorf("nothing declared covers this change, so no exemption's condition went unmet, got:\n%s", out)
	}
	if !strings.Contains(out, "path(s) covered by no exemption") || !strings.Contains(out, "src/auth.go") {
		t.Errorf("the referral must name the uncovered path, got:\n%s", out)
	}
}

// Day one: no file at all. Every change is referred, and the report says why
// rather than leaving the reader to guess that the feature is broken.
func TestReviewWithNoExemptionsFileRefersAndSaysSo(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{"README.md": "hello"},
		map[string]string{"README.md": "hello again"},
	)

	out, err := runReview(t, dir, base)
	if err == nil {
		t.Fatalf("with nothing declared, everything is referred:\n%s", out)
	}
	if !strings.Contains(out, "no exemptions declared") {
		t.Errorf("expected the report to name the empty set, got:\n%s", out)
	}
}

// A disqualifier vetoes a match, and the report distinguishes that from
// "nothing matched" — the two have different remedies, and only one of them
// is a remedy the author can apply.
func TestReviewDisqualifierVetoesAMatchAndNamesTheEvidence(t *testing.T) {
	exemptions := "exemptions:\n  - name: go-source\n    reason: ordinary source edits\n    paths: [\"src/**\"]\n"
	dir, base := reviewRepo(t,
		map[string]string{referral.FileName: exemptions, "src/a.go": "package src\n"},
		map[string]string{"src/a.go": "package src\n\nvar x = eval() // #nosec G204\n"},
	)

	out, err := runReview(t, dir, base)
	if err == nil {
		t.Fatalf("a net-new suppression must veto the match:\n%s", out)
	}
	if !strings.Contains(out, "suppression added") || !strings.Contains(out, "src/a.go") {
		t.Errorf("expected the veto to name its evidence, got:\n%s", out)
	}
	if !strings.Contains(out, "go-source matched, then disqualified") {
		t.Errorf("expected the report to distinguish a vetoed match from no match, got:\n%s", out)
	}
}

func TestReviewJSONKeepsToolchainOutputOffStdout(t *testing.T) {
	semverChecksStub(t, semverChecksUnbroken)
	files := crateBase(crateOptIn)
	delete(files, config.FileName) // allow provisioning
	files["probe/rust-toolchain.toml"] = "[toolchain]\nchannel = \"stable\"\n"
	dir, base := reviewRepo(t, files, map[string]string{"README.md": "hello again"})

	bin := t.TempDir()
	const rustup = `#!/bin/sh
if [ "$1 $2" = "toolchain install" ]; then echo installed-toolchain; fi
`
	if err := os.WriteFile(filepath.Join(bin, "rustup"), []byte(rustup), 0o700); err != nil { // #nosec G306 -- a stub the test is about to execute
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	var stdout bytes.Buffer
	executil.StreamTo(&stdout)
	t.Cleanup(func() { executil.StreamTo(os.Stdout) })
	stderr := capturedStderr(t, func() {
		result := executeCmd(t.Context(), newReviewCmd(), "review", "--dir", dir, "--base", base, "--json")
		stdout.WriteString(result.Stdout)
	})
	if !json.Valid(stdout.Bytes()) {
		t.Errorf("expected just the review document on stdout, got:\n%s", stdout.String())
	}
	if !strings.Contains(stderr, "installed-toolchain") {
		t.Errorf("missing toolchain output on stderr:\n%s", stderr)
	}
}

func TestReviewJSONCarriesTheVerdict(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{"README.md": "hello"},
		map[string]string{"README.md": "hello again"},
	)

	// Stdout alone: the document is the whole of what that stream carries.
	out := executeCmd(context.Background(), newReviewCmd(), "review", "--dir", dir, "--base", base, "--json").Stdout
	var got struct {
		Command string `json:"command"`
		Verdict string `json:"verdict"`
		Exit    int    `json:"exit"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("the machine report must be valid JSON: %v\n%s", err, out)
	}
	if got.Command != "review" || got.Verdict != "refer" || got.Exit != 4 {
		t.Errorf("got %+v, want review/refer/4", got)
	}
}

// The verdict is computed from HEAD so it matches the one CI will reach.
// Silently deciding on HEAD while the developer is looking at edited files is
// the one way this command gives a confidently wrong answer, so it says so.
func TestReviewWarnsWhenTheWorkingTreeIsDirty(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{"README.md": "hello"},
		map[string]string{"README.md": "hello again"},
	)
	if err := os.WriteFile(filepath.Join(dir, "src.go"), []byte("package main"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, _ := runReview(t, dir, base)
	if !strings.Contains(out, "uncommitted changes") {
		t.Errorf("expected the report to exclude and name uncommitted work, got:\n%s", out)
	}
}

// A base that does not name a commit is refused rather than passed to git.
//
// Each of these turns the gate into a rubber stamp: an empty base makes the
// range read "..HEAD", which is an empty diff that nothing can disqualify,
// and makes the exemptions spec read ":<path>", which git resolves against
// the index — handing the branch the allowlist the merge-base read exists to
// deny it. A base beginning with "-" lands where git reads an option.
func TestReviewRefusesABaseThatIsNotACommit(t *testing.T) {
	dir, _ := reviewRepo(t,
		map[string]string{"README.md": "hello"},
		map[string]string{"src/auth.go": "package src"},
	)
	for _, base := range []string{"", "--output=/tmp/lydite-should-not-exist", "refs/heads/nope"} {
		t.Run(base, func(t *testing.T) {
			out, err := runReview(t, dir, base)
			if err == nil {
				t.Fatalf("base %q must be refused, got a verdict:\n%s", base, out)
			}
			var exit ui.ExitError
			if errors.As(err, &exit) {
				t.Fatalf("base %q produced a verdict (exit %d) rather than an error", base, exit.Code)
			}
		})
	}
	if _, err := os.Stat("/tmp/lydite-should-not-exist"); err == nil {
		t.Fatal("a base beginning with \"-\" reached git as an option and wrote a file")
	}
}

// The diff has to describe what this branch introduces, so a base off the
// branch's own history is refused.
func TestReviewRefusesABaseThatIsNotAnAncestor(t *testing.T) {
	dir, _ := reviewRepo(t,
		map[string]string{"README.md": "hello"},
		map[string]string{"README.md": "hello again"},
	)
	ctx := context.Background()
	run := func(args ...string) string {
		t.Helper()
		r := executil.RunQuiet(ctx, dir, "git", args...)
		if !r.Ok() {
			t.Fatalf("git %v: %v\n%s", args, r.Err, r.Output)
		}
		return strings.TrimSpace(r.Output)
	}
	run("checkout", "-q", "-b", "sibling", "HEAD~1")
	if err := os.WriteFile(filepath.Join(dir, "other.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-m", "sibling")
	sibling := run("rev-parse", "HEAD")
	run("checkout", "-q", "main")

	if out, err := runReview(t, dir, sibling); err == nil {
		t.Fatalf("a base off this branch's history must be refused:\n%s", out)
	}
}

// --base defaults to "auto", which is what every CI invocation uses, so the
// merge-base path needs exercising and not just the explicit-SHA one.
func TestReviewAutoResolvesTheMergeBase(t *testing.T) {
	dir, _ := reviewRepo(t,
		map[string]string{"README.md": "hello"},
		map[string]string{"src/auth.go": "package src"},
	)
	ctx := context.Background()
	origin := t.TempDir()
	// origin/main carries the base commit only, so HEAD is genuinely ahead
	// of it and the merge-base is something to gate against. Pushing HEAD
	// would make the merge-base HEAD itself, which is a run on main — a
	// different case, and the one that legitimately passes.
	for _, args := range [][]string{
		{"init", "--bare", "-b", "main", origin},
		{"remote", "add", "origin", origin},
		{"push", "-q", "origin", "HEAD~1:refs/heads/main"},
	} {
		if r := executil.RunQuiet(ctx, dir, "git", args...); !r.Ok() {
			t.Fatalf("git %v: %v\n%s", args, r.Err, r.Output)
		}
	}

	out, err := runReview(t, dir, "auto")
	if err == nil {
		t.Fatalf("an unexempt change must be referred:\n%s", out)
	}
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("--base auto must reach a referral verdict, got %v:\n%s", err, out)
	}
}

// An unresolvable "auto" is an error rather than a silent fallback: guessing
// a base would quietly change which paths the verdict was computed from.
func TestReviewAutoWithNoOriginIsAnError(t *testing.T) {
	dir, _ := reviewRepo(t,
		map[string]string{"README.md": "hello"},
		map[string]string{"README.md": "hello again"},
	)
	out, err := runReview(t, dir, "auto")
	if err == nil {
		t.Fatalf("an unresolvable auto must error, got a verdict:\n%s", out)
	}
	var exit ui.ExitError
	if errors.As(err, &exit) {
		t.Fatalf("an unresolvable auto produced a verdict (exit %d) rather than an error", exit.Code)
	}
}

// Bundling a widening of the exemption set into a larger change fails,
// rather than being referred: splitting the pull request is work the author
// can do, which is what makes this a gate and not a referral.
func TestReviewFailsWhenAnExemptionChangeIsBundled(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{"README.md": "hello"},
		map[string]string{
			referral.FileName: "exemptions:\n  - name: wide\n    reason: r\n    paths: [\"**\"]\n",
			"src/app.go":      "package src",
		},
	)

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != 1 {
		t.Fatalf("a bundled exemption change must fail (exit 1), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "not isolated") || !strings.Contains(out, "src/app.go") {
		t.Errorf("the failure must name what rode along, got:\n%s", out)
	}
}

// On its own it is the isolated change the rule asks for, so it is referred
// for a human to read — not failed.
func TestReviewRefersAnIsolatedExemptionChange(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{"README.md": "hello"},
		map[string]string{referral.FileName: "exemptions:\n  - name: wide\n    reason: r\n    paths: [\"**\"]\n"},
	)

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("an isolated exemption change must be referred (exit 4), got %v:\n%s", err, out)
	}
	if strings.Contains(out, "not isolated") {
		t.Errorf("an isolated change must not report a bundling failure:\n%s", out)
	}
}

// An exemptions file that exists at the base and cannot be read is not the
// same as one that is absent. Collapsing them is safe only while the
// allowlist is empty, because the safe answer happens to coincide.
func TestReviewErrorsWhenTheExemptionsFileCannotBeRead(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{"README.md": "hello", referral.FileName: "exemptions: [not-a-list-of-maps]\n"},
		map[string]string{"README.md": "hello again"},
	)

	out, err := runReview(t, dir, base)
	if err == nil {
		t.Fatalf("an unparseable exemptions file must be an error, got a verdict:\n%s", out)
	}
	var exit ui.ExitError
	if errors.As(err, &exit) {
		t.Fatalf("an unreadable allowlist produced a verdict (exit %d) rather than an error", exit.Code)
	}
}

// A module whose exported API the gate compares, and the declaration that
// opts it in. `go 1.26` rather than a patch version so the comparison runs
// under whatever Go the machine already has, without provisioning one.
const (
	sdkGoMod = "module example.com/sdk\n\ngo 1.26\n"
	sdkAPI   = "package sdk\n\n// Do runs the thing.\nfunc Do(n int) error { return nil }\n"
	sdkOptIn = "components:\n  - name: sdk\n    dir: sdk\n    runner: go-test\n    api_surface: {}\n"
	sdkPlain = "components:\n  - name: sdk\n    dir: sdk\n    runner: go-test\n"
)

func sdkBase(componentsYML string) map[string]string {
	return map[string]string{
		"README.md":        "hello",
		component.FileName: componentsYML,
		"sdk/go.mod":       sdkGoMod,
		"sdk/api.go":       sdkAPI,
		referral.FileName:  "exemptions:\n  - name: sdk-source\n    reason: ordinary source edits\n    paths: [\"sdk/**\"]\n",
	}
}

// An undeclared break is a gate, not a referral: the author clears it by
// restoring the API or by declaring the break, and both are work they can do.
func TestReviewFailsAnUndeclaredAPIBreak(t *testing.T) {
	dir, base := reviewRepo(t, sdkBase(sdkOptIn),
		map[string]string{"sdk/api.go": "package sdk\n"})

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != 1 {
		t.Fatalf("an undeclared break must fail (exit 1), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "undeclared") || !strings.Contains(out, "sdk/api.go") {
		t.Errorf("the failure must name the break and where it was, got:\n%s", out)
	}
}

// The same break, declared, reaches a person instead: every breaking change
// should, and the declaration decides which verdict a break gets rather than
// whether it is reported at all.
func TestReviewRefersADeclaredAPIBreak(t *testing.T) {
	dir, base := reviewRepoSaying(t, sdkBase(sdkOptIn),
		map[string]string{"sdk/api.go": "package sdk\n"},
		"feat(sdk)!: drop Do")

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("a declared break must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, referral.DisqualificationAPIBreakDeclared) {
		t.Errorf("the referral must name the declaration it read, got:\n%s", out)
	}
	if strings.Contains(out, "undeclared") {
		t.Errorf("a declared break must not also fire the gate:\n%s", out)
	}
	// The disqualification row above is the verdict; this one is what a
	// reader actually reviews — the break itself, not the claim that there
	// is one. Removing it would leave the report saying something broke
	// without ever saying what.
	if !strings.Contains(out, gateAPISurface+"(sdk)") || !strings.Contains(out, ", declared") {
		t.Errorf("the per-component row naming the declared break is missing, got:\n%s", out)
	}
	if !strings.Contains(out, "merge-base sdk/api.go") {
		t.Errorf("a removed symbol must be located at its merge-base declaration, got:\n%s", out)
	}
}

// A symbol that changed but was not removed is located in the head's own
// tree, never the merge-base's — a reader who opens the path this names
// must find the line that means what the report says, and the merge-base's
// copy is not that line for anything still there.
func TestReviewLocatesAChangedSymbolAtHead(t *testing.T) {
	dir, base := reviewRepoSaying(t, sdkBase(sdkOptIn),
		map[string]string{"sdk/api.go": "package sdk\n\n// Do runs the thing.\nfunc Do(n int, extra string) error { return nil }\n"},
		"feat(sdk)!: widen Do's signature")

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("a declared break must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "sdk/api.go:4") {
		t.Errorf("a changed-but-present symbol must be located in the head tree, got:\n%s", out)
	}
	if strings.Contains(out, "merge-base sdk/api.go") {
		t.Errorf("a symbol still in head must not be located at the merge-base, got:\n%s", out)
	}
}

// Ordinary growth is not a break. An added function is a compatible change,
// and a gate that fired on one would fire on every release.
func TestReviewPassesAnAdditiveAPIChange(t *testing.T) {
	dir, base := reviewRepo(t, sdkBase(sdkOptIn),
		map[string]string{"sdk/api.go": sdkAPI + "\n// Also runs the thing.\nfunc Also() {}\n"})

	out, err := runReview(t, dir, base)
	if err != nil {
		t.Fatalf("an additive change must merge unattended, got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "no incompatible change") {
		t.Errorf("a compared component must say it was compared, got:\n%s", out)
	}
}

// Nil means not measured. A component that did not ask has its API compared
// by nothing, and nothing is said about it — the comparison costs a worktree
// and a toolchain, and most components are binaries nobody imports.
func TestReviewComparesNothingForAComponentThatDidNotOptIn(t *testing.T) {
	dir, base := reviewRepo(t, sdkBase(sdkPlain),
		map[string]string{"sdk/api.go": "package sdk\n"})

	out, err := runReview(t, dir, base)
	if err != nil {
		t.Fatalf("a component that did not opt in must not be gated, got %v:\n%s", err, out)
	}
	if strings.Contains(out, gateAPISurface) {
		t.Errorf("nothing asked for a comparison, so nothing may be reported about one:\n%s", out)
	}
}

// Neither pass nor fail is true of a surface that could not be computed.
// Failing is a gate the author cannot clear, since the merge-base's tree is
// not theirs to fix, and passing is a gate that could not run rendering as
// one that ran and found nothing.
func TestReviewRefersASurfaceItCouldNotCompare(t *testing.T) {
	base := sdkBase(sdkOptIn)
	base["sdk/api.go"] = "package sdk\n\nfunc Do(n int) error { return \n"
	dir, baseSHA := reviewRepo(t, base,
		map[string]string{"sdk/api.go": sdkAPI})

	out, err := runReview(t, dir, baseSHA)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("an uncomputable surface must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, referral.DisqualificationAPISurfaceUncomputable) || !strings.Contains(out, "sdk") {
		t.Errorf("the referral must name the component and why, got:\n%s", out)
	}
}

// A major bump is spelled as a new module path, so every package reads as
// removed and added again. The range is out of scope and the report says so,
// rather than reporting an entire module removed.
func TestReviewRefersAModulePathThatMoved(t *testing.T) {
	dir, base := reviewRepo(t, sdkBase(sdkOptIn),
		map[string]string{"sdk/go.mod": "module example.com/sdk/v2\n\ngo 1.26\n"})

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("a moved module path must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "module path changed") {
		t.Errorf("the referral must name the module path as the reason, got:\n%s", out)
	}
}

// The declaration is honoured on its own, with no corroboration from a
// surface diff and in a repository where no component opted in at all. That
// is the one-way ratchet the marker is only safe under: the claim adds a
// referral and can never remove one, so a change an exemption covers is
// referred the moment its author says it breaks something.
func TestReviewRefersADeclarationWithNothingCompared(t *testing.T) {
	exemptions := "exemptions:\n  - name: readme-only\n    reason: prose changes nothing executable\n    paths: [\"README.md\"]\n"
	dir, base := reviewRepoSaying(t,
		map[string]string{referral.FileName: exemptions, "README.md": "hello"},
		map[string]string{"README.md": "hello again"},
		"docs: reword\n\nBREAKING CHANGE: the wording is load-bearing\n")

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("a declared break must be referred even with nothing compared (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, referral.DisqualificationAPIBreakDeclared) {
		t.Errorf("the referral must name the declaration, got:\n%s", out)
	}
}

// d.Empty alone is not "nothing to report": the API-surface check can refer a
// change from its commit messages with no path in the diff at all — an empty
// commit, or (since the edited trigger re-runs the whole check) a title
// edited after the last push with no new commit either. The summary row must
// not read as a pass next to the refer row the declaration produced.
func TestReviewRefersADeclaredBreakEvenWithAnEmptyDiff(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		r := executil.RunQuiet(ctx, dir, "git", args...)
		if !r.Ok() {
			t.Fatalf("git %v: %v\n%s", args, r.Err, r.Output)
		}
		return strings.TrimSpace(r.Output)
	}
	exemptions := "exemptions:\n  - name: readme-only\n    reason: prose changes nothing executable\n    paths: [\"README.md\"]\n"
	run("init", "-b", "main")
	run("config", "user.email", "t@example.com")
	run("config", "user.name", "t")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, referral.FileName)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, referral.FileName), []byte(exemptions), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-m", "base")
	base := run("rev-parse", "HEAD")
	// No path changes at all — an empty commit, carrying only the declaration.
	run("commit", "--allow-empty", "-m", "feat!: nothing changed, but say so anyway")

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("a declared break must be referred even with an empty diff (exit 4), got %v:\n%s", err, out)
	}
	if strings.Contains(out, "no changes against the base") {
		t.Errorf("the summary must not read as a pass beside the refer row it contradicts, got:\n%s", out)
	}
	// The reason and detail text are their own claims, not just the row's
	// status: naming an exemption outcome ("no exemption matched") would
	// describe a step Decide never ran, since it returns before that loop on
	// an empty diff, and the remedy must not tell the author the declaration
	// is undroppable when they wrote it themselves.
	if !strings.Contains(out, "no path in the diff at all") {
		t.Errorf("the reason must not describe the exemption match, which never ran, got:\n%s", out)
	}
	if strings.Contains(out, "no exemption matched") || strings.Contains(out, "no exemptions declared") {
		t.Errorf("the reason must not claim the exemption match ran, got:\n%s", out)
	}
	if strings.Contains(out, "not annotations a change can drop") {
		t.Errorf("the remedy must not claim the declaration cannot be dropped, got:\n%s", out)
	}
	if !strings.Contains(out, "does not clear a real break") {
		t.Errorf("the remedy must say what dropping the declaration actually does, got:\n%s", out)
	}
}

// Squash merge makes the title the commit that lands, so a break declared
// only there — in commits that are about to be squashed away — still refers.
func TestReviewReadsTheDeclarationFromThePullRequestTitle(t *testing.T) {
	exemptions := "exemptions:\n  - name: readme-only\n    reason: prose changes nothing executable\n    paths: [\"README.md\"]\n"
	dir, base := reviewRepo(t,
		map[string]string{referral.FileName: exemptions, "README.md": "hello"},
		map[string]string{"README.md": "hello again"})
	event := filepath.Join(t.TempDir(), "event.json")
	if err := os.WriteFile(event, []byte(`{"number":7,"pull_request":{"title":"refactor!: move the thing"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := runReview(t, dir, base, "--event", event)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("a title-declared break must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "the pull request title") {
		t.Errorf("the referral must name the source it read, got:\n%s", out)
	}
}

// A malformed .lydite/components.yml is review's to refuse, the same way
// scan and test already do — silently ignoring it would mean api_surface
// opted a component in without anyone knowing whether the file was even
// read.
func TestReviewErrorsOnAMalformedComponentsFile(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{
			referral.FileName:  "exemptions:\n  - name: readme-only\n    reason: prose changes nothing executable\n    paths: [\"README.md\"]\n",
			component.FileName: "components:\n  - name: sdk\n    dir: sdk\n    runner: go-test\n    not_a_real_key: true\n",
			"README.md":        "hello",
		},
		map[string]string{"README.md": "hello again"})

	_, err := runReview(t, dir, base)
	if err == nil {
		t.Fatal("a malformed components.yml must fail the run, got nil")
	}
	var exit ui.ExitError
	if errors.As(err, &exit) {
		t.Errorf("a load error is not a verdict and must not carry an ExitError, got %v", err)
	}
}

// A malformed .lydite/config.yml is only reached once a component opts in —
// api_surface is the first thing in review that needs it at all.
func TestReviewErrorsOnAMalformedConfigFile(t *testing.T) {
	dir, base := reviewRepo(t, sdkBase(sdkOptIn),
		map[string]string{
			"sdk/api.go":    sdkAPI,
			config.FileName: "coverage:\n  tolerance: -1\n",
		})

	_, err := runReview(t, dir, base)
	if err == nil {
		t.Fatal("a malformed config.yml must fail the run once a component opts in, got nil")
	}
}

// A Rust crate whose public API the gate compares, the declaration that opts
// it in, and the config that keeps provisioning out of the run: the comparison
// is the stub below, so nothing here needs a rustup channel and none is
// downloaded to find that out.
const (
	crateCargoToml = "[package]\nname = \"probe\"\nversion = \"0.1.0\"\nedition = \"2021\"\n"
	crateAPI       = "pub fn do_thing(n: i32) -> i32 {\n    n\n}\n"
	crateOptIn     = "components:\n  - name: probe\n    dir: probe\n    runner: cargo-nextest\n    api_surface: {}\n"
	cratePlain     = "components:\n  - name: probe\n    dir: probe\n    runner: cargo-nextest\n"
	noProvisioning = "toolchain:\n  enabled: false\n"
)

func crateBase(componentsYML string) map[string]string {
	return map[string]string{
		"README.md":        "hello",
		component.FileName: componentsYML,
		config.FileName:    noProvisioning,
		"probe/Cargo.toml": crateCargoToml,
		"probe/src/lib.rs": crateAPI,
		referral.FileName:  "exemptions:\n  - name: probe-source\n    reason: ordinary source edits\n    paths: [\"probe/**\"]\n",
	}
}

// The three answers cargo-semver-checks gives, as the stub that gives them.
//
// Each is the exit code and the stdout shape internal/rustapisurface reads,
// which that package's own tests tie to runs recorded from the real tool. What
// these stand in for here is the tool, not its output: what is under test is
// the verdict each answer reaches.
const (
	// semverChecksBroken reports one removed function, located in the baseline
	// tree the invocation names — which is what makes the finding a removal,
	// and its line the merge-base's.
	semverChecksBroken = `#!/bin/sh
base=
while [ $# -gt 0 ]; do
  if [ "$1" = "--baseline-root" ]; then base=$2; fi
  shift
done
printf '%s\n' "--- failure function_missing: pub fn removed or renamed ---" "" "Failed in:" "  function probe::do_thing, previously in file $base/src/lib.rs:1"
exit 100
`
	semverChecksUnbroken = "#!/bin/sh\nexit 0\n"
	// semverChecksRefused is the crate with no library target: exit 101, and
	// the tool's own account of why on stderr.
	semverChecksRefused = "#!/bin/sh\necho 'error: no crates with library targets selected, nothing to semver-check' >&2\nexit 101\n"
)

// semverChecksStub puts a stand-in cargo-semver-checks in the version-keyed
// tool cache, so the comparison is a real invocation with nothing installed,
// nothing fetched and no cargo on the machine involved.
func semverChecksStub(t *testing.T, script string) {
	t.Helper()
	// rustup keeps its channels under RUSTUP_HOME, which defaults to a
	// directory beneath $HOME. Read before the home below replaces it: the
	// toolchain probe asks rustup which channel the component resolves to, and
	// pointed at an empty home rustup answers by downloading a whole toolchain.
	rustupHome := os.Getenv("RUSTUP_HOME")
	if rustupHome == "" {
		if home, err := os.UserHomeDir(); err == nil {
			rustupHome = filepath.Join(home, ".rustup")
		}
	}
	home := t.TempDir()
	// Both, because os.UserCacheDir reads XDG_CACHE_HOME on Linux and
	// $HOME/Library/Caches on macOS.
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	if rustupHome != "" {
		t.Setenv("RUSTUP_HOME", rustupHome)
	}
	bin, err := (cargotool.Tool{Name: "cargo-semver-checks", Version: rust.CargoSemverChecksVersion}).Binary()
	if err != nil {
		t.Fatalf("locating the cached binary: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(bin), 0o750); err != nil {
		t.Fatalf("creating the cache directory: %v", err)
	}
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil { // #nosec G306 -- a stub the test is about to execute
		t.Fatalf("writing the stub: %v", err)
	}
}

// removeSemverChecksStub deletes the stub semverChecksStub installed, so a
// test can prove a later step never runs cargo-semver-checks again: with
// nothing left to execute, a step that tried would fail outright.
func removeSemverChecksStub(t *testing.T) {
	t.Helper()
	bin, err := (cargotool.Tool{Name: "cargo-semver-checks", Version: rust.CargoSemverChecksVersion}).Binary()
	if err != nil {
		t.Fatalf("locating the cached binary: %v", err)
	}
	if err := os.Remove(bin); err != nil {
		t.Fatalf("removing the stub: %v", err)
	}
}

// An undeclared break is a gate for a Rust component exactly as it is for a Go
// one: the author clears it by restoring the API or by declaring the break,
// and both are work they can do.
func TestReviewFailsAnUndeclaredRustAPIBreak(t *testing.T) {
	semverChecksStub(t, semverChecksBroken)
	dir, base := reviewRepo(t, crateBase(crateOptIn),
		map[string]string{"probe/src/lib.rs": "pub fn other() {}\n"})

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != 1 {
		t.Fatalf("an undeclared break must fail (exit 1), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "undeclared") || !strings.Contains(out, "probe/src/lib.rs") {
		t.Errorf("the failure must name the break and where it was, got:\n%s", out)
	}
}

// The same break, declared, reaches a person instead. The declaration decides
// which verdict a break gets and never whether it is reported at all: the
// break is still named, and the run is still not one that may merge unread.
func TestReviewRefersADeclaredRustAPIBreak(t *testing.T) {
	semverChecksStub(t, semverChecksBroken)
	dir, base := reviewRepoSaying(t, crateBase(crateOptIn),
		map[string]string{"probe/src/lib.rs": "pub fn other() {}\n"},
		"feat(probe)!: drop do_thing")

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("a declared break must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, referral.DisqualificationAPIBreakDeclared) {
		t.Errorf("the referral must name the declaration it read, got:\n%s", out)
	}
	if strings.Contains(out, "undeclared") {
		t.Errorf("a declared break must not also fire the gate:\n%s", out)
	}
	// The claim adds a referral and removes nothing: the break itself is still
	// the row a reader reviews, located at its merge-base declaration. A
	// declaration that made the break disappear from the report would be the
	// author clearing a gate by writing a title.
	if !strings.Contains(out, gateAPISurface+"(probe)") || !strings.Contains(out, ", declared") {
		t.Errorf("the per-component row naming the declared break is missing, got:\n%s", out)
	}
	if !strings.Contains(out, "merge-base probe/src/lib.rs:1") {
		t.Errorf("a removed symbol must be located at its merge-base declaration, got:\n%s", out)
	}
}

// A declaration with no break behind it is not free. It is honoured on its own
// evidence — the author's — and the component that was compared says what the
// comparison found, which is nothing.
func TestReviewRefersARustDeclarationWithNoBreak(t *testing.T) {
	semverChecksStub(t, semverChecksUnbroken)
	dir, base := reviewRepoSaying(t, crateBase(crateOptIn),
		map[string]string{"probe/src/lib.rs": crateAPI + "\npub fn also() {}\n"},
		"feat(probe)!: say it breaks")

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("a declaration with nothing behind it must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, referral.DisqualificationAPIBreakDeclared) {
		t.Errorf("the referral must name the declaration, got:\n%s", out)
	}
	if !strings.Contains(out, "no incompatible change") {
		t.Errorf("a compared component must say it was compared, got:\n%s", out)
	}
}

// Ordinary growth, undeclared, is the one combination that merges unattended:
// the comparison ran, and it found nothing.
func TestReviewPassesAnAdditiveRustAPIChange(t *testing.T) {
	semverChecksStub(t, semverChecksUnbroken)
	dir, base := reviewRepo(t, crateBase(crateOptIn),
		map[string]string{"probe/src/lib.rs": crateAPI + "\npub fn also() {}\n"})

	out, err := runReview(t, dir, base)
	if err != nil {
		t.Fatalf("an additive change must merge unattended, got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "no incompatible change") {
		t.Errorf("a compared component must say it was compared, got:\n%s", out)
	}
}

// A run the tool would not make is neither pass nor fail. Failing is a gate
// the author cannot clear, and passing is a comparison that never happened
// rendering as one that happened and found nothing.
func TestReviewRefersARustSurfaceItCouldNotCompare(t *testing.T) {
	semverChecksStub(t, semverChecksRefused)
	dir, base := reviewRepo(t, crateBase(crateOptIn),
		map[string]string{"probe/src/lib.rs": "pub fn other() {}\n"})

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("an uncomputable surface must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, referral.DisqualificationAPISurfaceUncomputable) || !strings.Contains(out, "probe") {
		t.Errorf("the referral must name the component and why, got:\n%s", out)
	}
	if !strings.Contains(out, "nothing to semver-check") {
		t.Errorf("the referral must carry the tool's own account, got:\n%s", out)
	}
}

// Nil means not measured, for Rust as for Go. A component that did not ask has
// its API compared by nothing — the stub here would report a break, and is
// never run.
func TestReviewComparesNothingForARustComponentThatDidNotOptIn(t *testing.T) {
	semverChecksStub(t, semverChecksBroken)
	dir, base := reviewRepo(t, crateBase(cratePlain),
		map[string]string{"probe/src/lib.rs": "pub fn other() {}\n"})

	out, err := runReview(t, dir, base)
	if err != nil {
		t.Fatalf("a component that did not opt in must not be gated, got %v:\n%s", err, out)
	}
	if strings.Contains(out, gateAPISurface) {
		t.Errorf("nothing asked for a comparison, so nothing may be reported about one:\n%s", out)
	}
}

// A TypeScript package whose public API the gate compares, the declaration
// that opts it in, and the surface each tree declares.
//
// surface.txt is what the stub api-extractor below reads out of a tree, in
// place of the declarations a real one reads out of that tree's build. The
// config keeps provisioning out of the run, so no Node toolchain is downloaded
// to find out what the surface is.
const (
	webPackageJSON = "{\n  \"name\": \"@probe/web\",\n  \"version\": \"0.1.0\",\n  \"types\": \"dist/index.d.ts\"\n}\n"
	webSurface     = "export declare function doThing(n: number): number;\n"
	webOptIn       = "components:\n  - name: web\n    dir: web\n    runner: vitest\n    api_surface: {}\n"
)

func webBase(componentsYML string) map[string]string {
	return map[string]string{
		"README.md":        "hello",
		component.FileName: componentsYML,
		config.FileName:    noProvisioning,
		"web/package.json": webPackageJSON,
		"web/surface.txt":  webSurface,
		referral.FileName:  "exemptions:\n  - name: web-source\n    reason: ordinary source edits\n    paths: [\"web/**\"]\n",
	}
}

// fencePlaceholder stands where the report's own fence goes: a Go raw string
// cannot hold a backtick, and the stub has to write the fence api-extractor
// writes or the report holds no declarations at all.
const fencePlaceholder = "@@FENCE@@"

// apiExtractorStub is the stand-in api-extractor: it writes the surface.txt of
// whichever tree it was pointed at as that tree's API report.
//
// It stands in for the tool, not for its output — what is under test here is
// the verdict a pair of reports reaches, and internal/tsapisurface's own tests
// tie the reading of a report to ones recorded from the real tool.
const apiExtractorStub = `#!/bin/sh
config=
while [ $# -gt 0 ]; do
  if [ "$1" = "--config" ]; then config=$2; fi
  shift
done
field() { sed -n "s|.*\"$1\":\"\([^\"]*\)\".*|\1|p" "$config"; }
project=$(field projectFolder)
report="$(field reportFolder)/$(field reportFileName)"
{ printf '%s\n' '@@FENCE@@ts'; cat "$project/surface.txt"; printf '%s\n' '@@FENCE@@'; } > "$report"
`

// npmStubScript is the stand-in npm: it installs the pinned api-extractor by
// putting the stub above where the real install would put the binary, and does
// whatever the test asked of a build. Its first argument is the directory
// holding the stubs, and its second the body of the `run` case.
const npmStubScript = `#!/bin/sh
case "$1" in
  ci|install)
    if grep -q api-extractor package.json 2>/dev/null; then
      mkdir -p node_modules/.bin
      cp "%[1]s/api-extractor-stub" node_modules/.bin/api-extractor
    fi
    ;;
  run)
    %[2]s
    ;;
esac
exit 0
`

// npmBuildRefuses is a build that does not complete, which is a tree whose
// declarations are not the ones it declares.
const npmBuildRefuses = "echo 'error: tsc refused: TS2307 cannot find module' >&2; exit 1"

// npmStubs puts the two stubs first on PATH and points the tool cache at a
// directory of this test's own, so the comparison is a real invocation with
// nothing installed, nothing fetched and no node on the machine involved.
func npmStubs(t *testing.T, build string) {
	t.Helper()
	home := t.TempDir()
	// Both, because os.UserCacheDir reads XDG_CACHE_HOME on Linux and
	// $HOME/Library/Caches on macOS, and the pinned api-extractor is installed
	// under whichever it answers.
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	dir := t.TempDir()
	write := func(name, script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil { // #nosec G306 -- a stub the test is about to execute
			t.Fatalf("writing the %s stub: %v", name, err)
		}
	}
	write("api-extractor-stub", strings.ReplaceAll(apiExtractorStub, fencePlaceholder, "```"))
	write("npm", fmt.Sprintf(npmStubScript, dir, build))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// detailOf renders exactly one line for a note, and no line at all — not an
// empty one — for none: a row whose detail is a blank line says something
// happened and then does not say what.
func TestDetailOfIsNoLineForAnEmptyNote(t *testing.T) {
	if got := detailOf(""); got != nil {
		t.Errorf("detailOf(\"\") = %v, want nil", got)
	}
	if got := detailOf("x"); len(got) != 1 || got[0] != "x" {
		t.Errorf("detailOf(\"x\") = %v, want [\"x\"]", got)
	}
}

// An undeclared break is a gate for a TypeScript component exactly as it is for
// a Go or Rust one: the author clears it by restoring the declaration or by
// declaring the break, and both are work they can do.
func TestReviewFailsAnUndeclaredTypeScriptAPIBreak(t *testing.T) {
	npmStubs(t, ":")
	dir, base := reviewRepo(t, webBase(webOptIn),
		map[string]string{"web/surface.txt": "export declare function other(): void;\n"})

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != 1 {
		t.Fatalf("an undeclared break must fail (exit 1), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "undeclared") || !strings.Contains(out, "web/package.json") {
		t.Errorf("the failure must name the break and where it was, got:\n%s", out)
	}
}

// The same break, declared, reaches a person instead. The declaration decides
// which verdict a break gets and never whether it is reported at all: the break
// is still the row a reader reviews, so a title can add a referral and can
// never make the break disappear.
func TestReviewRefersADeclaredTypeScriptAPIBreak(t *testing.T) {
	npmStubs(t, ":")
	dir, base := reviewRepoSaying(t, webBase(webOptIn),
		map[string]string{"web/surface.txt": "export declare function other(): void;\n"},
		"feat(web)!: drop doThing")

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("a declared break must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, referral.DisqualificationAPIBreakDeclared) {
		t.Errorf("the referral must name the declaration it read, got:\n%s", out)
	}
	if strings.Contains(out, "undeclared") {
		t.Errorf("a declared break must not also fire the gate:\n%s", out)
	}
	if !strings.Contains(out, gateAPISurface+"(web)") || !strings.Contains(out, ", declared") {
		t.Errorf("the per-component row naming the declared break is missing, got:\n%s", out)
	}
}

// Ordinary growth, undeclared, is the one combination that merges unattended:
// the comparison ran, and an added declaration is not a break.
func TestReviewPassesAnAdditiveTypeScriptAPIChange(t *testing.T) {
	npmStubs(t, ":")
	dir, base := reviewRepo(t, webBase(webOptIn),
		map[string]string{"web/surface.txt": webSurface + "\nexport declare function also(): void;\n"})

	out, err := runReview(t, dir, base)
	if err != nil {
		t.Fatalf("an additive change must merge unattended, got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "no incompatible change") {
		t.Errorf("a compared component must say it was compared, got:\n%s", out)
	}
}

// A tree whose build did not complete is neither pass nor fail. The
// declarations api-extractor would read there are not the ones the tree
// declares, so passing would be a comparison that never happened rendering as
// one that happened and found nothing.
func TestReviewRefersATypeScriptSurfaceItCouldNotCompare(t *testing.T) {
	npmStubs(t, npmBuildRefuses)
	dir, base := reviewRepo(t, webBase(webOptIn),
		map[string]string{"web/surface.txt": "export declare function other(): void;\n"})

	out, err := runReview(t, dir, base)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("an uncomputable surface must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, referral.DisqualificationAPISurfaceUncomputable) || !strings.Contains(out, "web") {
		t.Errorf("the referral must name the component and why, got:\n%s", out)
	}
	if !strings.Contains(out, "TS2307") {
		t.Errorf("the referral must carry the tool's own account, got:\n%s", out)
	}
}

// A package naming no entry point declares no surface a consumer can reach, so
// it is left out — and said out loud. A component reported as compared and
// clean, whose packages were half of them never read, reads exactly like one
// where every package was.
func TestReviewNamesTheTypeScriptPackagesItSkipped(t *testing.T) {
	npmStubs(t, ":")
	base := webBase(webOptIn)
	delete(base, "web/package.json")
	delete(base, "web/surface.txt")
	base["web/package.json"] = "{\n  \"name\": \"@probe/web\",\n  \"workspaces\": [\"packages/*\"]\n}\n"
	base["web/packages/api/package.json"] = webPackageJSON
	base["web/packages/api/surface.txt"] = webSurface
	base["web/packages/tools/package.json"] = "{\n  \"name\": \"@probe/tools\",\n  \"private\": true\n}\n"
	dir, baseSHA := reviewRepo(t, base,
		map[string]string{"web/packages/api/surface.txt": webSurface + "\nexport declare function also(): void;\n"})

	out, err := runReview(t, dir, baseSHA)
	if err != nil {
		t.Fatalf("an additive change must merge unattended, got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "no incompatible change") {
		t.Errorf("a compared component must say it was compared, got:\n%s", out)
	}
	if !strings.Contains(out, "names no entry point") || !strings.Contains(out, "@probe/tools") {
		t.Errorf("a package that was never compared must be named, got:\n%s", out)
	}
}

// A component this change introduces has no merge-base tree at all to
// install or build, and surfaces already tolerates a base with no readable
// package.json: every declaration in the tree this change adds is an
// addition. The comparison must not try to npm install a directory that does
// not exist, which turns that tolerance into an uncomputable referral for
// every component a change adds.
func TestReviewPassesATypeScriptComponentThisChangeIntroduces(t *testing.T) {
	npmStubs(t, ":")
	base := webBase(webOptIn)
	delete(base, "web/package.json")
	delete(base, "web/surface.txt")

	dir, baseSHA := reviewRepo(t, base,
		map[string]string{"web/package.json": webPackageJSON, "web/surface.txt": webSurface})

	out, err := runReview(t, dir, baseSHA)
	if err != nil {
		t.Fatalf("a component this change introduces must merge unattended, got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "no incompatible change") {
		t.Errorf("a compared component must say it was compared, got:\n%s", out)
	}
}

// --publish with no --surfaces computes and publishes in the same process, so a
// TypeScript component's comparison must not run there either: it installs and
// builds both trees, which runs their own lifecycle scripts, and a credential
// this process holds is reachable from a same-user descendant. The stubs here
// would answer the comparison, so a run that reached them would pass instead.
func TestReviewPublishWithoutSurfacesRefusesToRunATypeScriptComparison(t *testing.T) {
	npmStubs(t, ":")
	dir, base := reviewRepo(t, webBase(webOptIn),
		map[string]string{"web/surface.txt": "export declare function other(): void;\n"})

	forge := &fakeForge{}
	forge.start(t)
	t.Setenv("GITHUB_REPOSITORY", "lydite/lydite")
	head := strings.TrimSpace(executil.RunQuiet(context.Background(), dir, "git", "rev-parse", "HEAD").Output)
	payload := map[string]any{
		"number":       41,
		"pull_request": map[string]any{"title": "docs: nothing breaking", "head": map[string]any{"sha": head}},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	event := filepath.Join(t.TempDir(), "event.json")
	if err := os.WriteFile(event, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := runReview(t, dir, base, "--publish", "--event", event)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("a TypeScript comparison refused under --publish must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "must not happen in the same process") {
		t.Errorf("the referral must say why the comparison did not run, got:\n%s", out)
	}
}

// review compare and review --surfaces reach the exact verdict a single
// review invocation would, without --surfaces ever running the comparison
// again: the stub is removed before that step runs, so a second invocation
// would fail outright rather than silently repeat the answer.
func TestReviewCompareAndSurfacesReachTheSameVerdictAsOneInvocation(t *testing.T) {
	semverChecksStub(t, semverChecksBroken)
	dir, base := reviewRepo(t, crateBase(crateOptIn),
		map[string]string{"probe/src/lib.rs": "pub fn other() {}\n"})

	surfacesPath := filepath.Join(t.TempDir(), "surfaces.json")
	if run := executeCmd(context.Background(), newReviewCompareCmd(), "compare", "--dir", dir, "--base", base, "--write-surfaces", surfacesPath); run.Code != 0 {
		t.Fatalf("review compare: exit %d, %v: %s%s", run.Code, run.Err, run.Stdout, run.Stderr)
	}

	// Proves --surfaces never re-runs the comparison: the stub that would
	// answer it is gone, so a second invocation has nothing to execute.
	removeSemverChecksStub(t)

	out, err := runReview(t, dir, base, "--surfaces", surfacesPath)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != 1 {
		t.Fatalf("an undeclared break must still fail (exit 1), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "undeclared") || !strings.Contains(out, "probe/src/lib.rs") {
		t.Errorf("the failure must name the break and where it was, got:\n%s", out)
	}
}

// The document review compare writes names the base it actually compared
// against, so review --surfaces answers against that commit rather than
// re-resolving "auto" and risking a different answer if origin's default
// branch moved between the two invocations.
func TestReviewCompareRecordsTheBaseItResolved(t *testing.T) {
	semverChecksStub(t, semverChecksUnbroken)
	dir, base := reviewRepo(t, crateBase(crateOptIn),
		map[string]string{"probe/src/lib.rs": "pub fn other() {}\npub fn also() {}\n"})

	surfacesPath := filepath.Join(t.TempDir(), "surfaces.json")
	if run := executeCmd(context.Background(), newReviewCompareCmd(), "compare", "--dir", dir, "--base", base, "--write-surfaces", surfacesPath); run.Code != 0 {
		t.Fatalf("review compare: exit %d, %v: %s%s", run.Code, run.Err, run.Stdout, run.Stderr)
	}

	doc, err := reviewdecision.ReadSurfaces(surfacesPath)
	if err != nil {
		t.Fatalf("readSurfaces: %v", err)
	}
	if doc.Base != base {
		t.Errorf("recorded base = %q, want %q", doc.Base, base)
	}
	if len(doc.Results) != 1 || doc.Results[0].Component != "probe" {
		t.Errorf("results = %+v, want one result for probe", doc.Results)
	}
}

// review compare is reached through `review`'s own command tree, not only by
// constructing it directly the way the tests above do: without it wired in,
// `lydite review compare` has no --write-surfaces flag of its own to parse,
// and this fails before RunE ever runs.
func TestReviewCompareRunsAsASubcommandOfReview(t *testing.T) {
	semverChecksStub(t, semverChecksUnbroken)
	dir, base := reviewRepo(t, crateBase(crateOptIn),
		map[string]string{"probe/src/lib.rs": "pub fn other() {}\n"})

	surfacesPath := filepath.Join(t.TempDir(), "surfaces.json")
	if run := executeCmd(context.Background(), newReviewCmd(), "review", "compare", "--dir", dir, "--base", base, "--write-surfaces", surfacesPath); run.Code != 0 {
		t.Fatalf("review compare: exit %d, %v: %s%s", run.Code, run.Err, run.Stdout, run.Stderr)
	}
	if _, err := reviewdecision.ReadSurfaces(surfacesPath); err != nil {
		t.Fatalf("readSurfaces: %v", err)
	}
}

// --base-branch is the only way to name the branch "review compare --base
// auto" resolves the merge-base against: the origin below has neither a
// main nor a master branch, so auto-discovery has nothing to fall back to
// and this only succeeds because --base-branch names "trunk" directly.
func TestReviewCompareAutoBaseUsesBaseBranch(t *testing.T) {
	semverChecksStub(t, semverChecksUnbroken)
	dir, base := reviewRepo(t, crateBase(crateOptIn),
		map[string]string{"probe/src/lib.rs": "pub fn other() {}\n"})

	ctx := context.Background()
	run := func(d string, args ...string) {
		t.Helper()
		r := executil.RunQuiet(ctx, d, "git", args...)
		if !r.Ok() {
			t.Fatalf("git %v (in %s): %v\n%s", args, d, r.Err, r.Output)
		}
	}
	origin := t.TempDir()
	run(origin, "init", "--quiet", "--bare")
	run(dir, "remote", "add", "origin", "file://"+origin)
	run(dir, "push", "--quiet", "origin", base+":refs/heads/trunk")

	surfacesPath := filepath.Join(t.TempDir(), "surfaces.json")
	if run := executeCmd(context.Background(), newReviewCompareCmd(), "compare", "--dir", dir, "--base", "auto", "--base-branch", "trunk", "--write-surfaces", surfacesPath); run.Code != 0 {
		t.Fatalf("review compare: exit %d, %v: %s%s", run.Code, run.Err, run.Stdout, run.Stderr)
	}

	doc, err := reviewdecision.ReadSurfaces(surfacesPath)
	if err != nil {
		t.Fatalf("readSurfaces: %v", err)
	}
	if doc.Base != base {
		t.Errorf("recorded base = %q, want %q", doc.Base, base)
	}
}

// A --surfaces document that cannot be read at all — missing, or the job
// that would have written it never ran — must still be referred, not answer
// with a bare error: main.go maps any error that is not a ui.ExitError to
// exit 1, indistinguishable from a gate the author can clear, and a workflow
// step that only re-fails a job past exit 4 would then let this pass with
// referral-publish's own credential having posted nothing at all.
func TestReviewWithAnUnreadableSurfacesDocumentRefers(t *testing.T) {
	dir, base := reviewRepo(t, crateBase(crateOptIn),
		map[string]string{"probe/src/lib.rs": "pub fn other() {}\n"})

	out, err := runReview(t, dir, base, "--surfaces", filepath.Join(t.TempDir(), "does-not-exist.json"))
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("an unreadable surfaces document must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, referral.DisqualificationAPISurfaceUncomputable) || !strings.Contains(out, "probe") {
		t.Errorf("the referral must name the component and why, got:\n%s", out)
	}
	if !strings.Contains(out, "the comparison document could not be read") {
		t.Errorf("the referral must say why, got:\n%s", out)
	}
}

// A comparison document is exactly what the change under review's own code
// could have written — a Rust component's build.rs runs inside the job that
// produces it — so a base claiming HEAD, which would make the diff this run
// reads look empty, must be refused rather than trusted, even though the
// document is otherwise well-formed and readable.
func TestReviewRefersAForgedBaseInTheSurfacesDocument(t *testing.T) {
	dir, base := reviewRepo(t, crateBase(crateOptIn),
		map[string]string{"probe/src/lib.rs": "pub fn other() {}\n"})
	head := strings.TrimSpace(executil.RunQuiet(context.Background(), dir, "git", "rev-parse", "HEAD").Output)

	forged := filepath.Join(t.TempDir(), "surfaces.json")
	if err := reviewdecision.WriteSurfaces(forged, head, nil); err != nil {
		t.Fatalf("writeSurfaces: %v", err)
	}

	out, err := runReview(t, dir, base, "--surfaces", forged)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("a base that does not match what this run resolved must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, referral.DisqualificationAPISurfaceUncomputable) || !strings.Contains(out, "probe") {
		t.Errorf("the referral must name the component and why, got:\n%s", out)
	}
	if !strings.Contains(out, "a different commit") {
		t.Errorf("the referral must say the base did not match, got:\n%s", out)
	}
}

// A comparison document naming the right base but carrying no result for a
// component this tree says opted in is exactly what an empty-results forgery
// looks like — and exactly what a comparison that silently failed to run for
// one component looks like too. Both must be referred, never rendered as
// "nothing to report".
func TestReviewRefersAMissingResultInTheSurfacesDocument(t *testing.T) {
	dir, base := reviewRepo(t, crateBase(crateOptIn),
		map[string]string{"probe/src/lib.rs": "pub fn other() {}\n"})

	missing := filepath.Join(t.TempDir(), "surfaces.json")
	if err := reviewdecision.WriteSurfaces(missing, base, nil); err != nil {
		t.Fatalf("writeSurfaces: %v", err)
	}

	out, err := runReview(t, dir, base, "--surfaces", missing)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("a missing result for an opted-in component must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, referral.DisqualificationAPISurfaceUncomputable) || !strings.Contains(out, "probe") {
		t.Errorf("the referral must name the component and why, got:\n%s", out)
	}
	if !strings.Contains(out, "carries no result") {
		t.Errorf("the referral must say the result was missing, got:\n%s", out)
	}
}

// review compare with no destination has nowhere to put what it computed,
// so it refuses before running any comparison rather than doing the work
// and discarding the result.
func TestReviewCompareNeedsAWriteSurfacesFlag(t *testing.T) {
	run := executeCmd(context.Background(), newReviewCompareCmd(), "compare", "--dir", t.TempDir())
	if run.Code == 0 || run.Err == nil {
		t.Errorf("review compare with no --write-surfaces was accepted: exit %d, %v", run.Code, run.Err)
	}
}

// --publish with no --surfaces computes and publishes in the same process, so
// a Rust component's comparison must not run there at all: RunQuietIsolatedEnv
// keeps a credential out of the comparison's own child environment, not out
// of this process's, and a same-user descendant can still reach the latter.
// The stub that would answer the comparison is removed before this runs, so
// an invocation that tried would fail outright rather than silently succeed.
func TestReviewPublishWithoutSurfacesRefusesToRunARustComparison(t *testing.T) {
	semverChecksStub(t, semverChecksBroken)
	dir, base := reviewRepo(t, crateBase(crateOptIn),
		map[string]string{"probe/src/lib.rs": "pub fn other() {}\n"})
	removeSemverChecksStub(t)

	forge := &fakeForge{}
	forge.start(t)
	t.Setenv("GITHUB_REPOSITORY", "lydite/lydite")
	head := strings.TrimSpace(executil.RunQuiet(context.Background(), dir, "git", "rev-parse", "HEAD").Output)
	payload := map[string]any{
		"number":       40,
		"pull_request": map[string]any{"title": "docs: nothing breaking", "head": map[string]any{"sha": head}},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	event := filepath.Join(t.TempDir(), "event.json")
	if err := os.WriteFile(event, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := runReview(t, dir, base, "--publish", "--event", event)
	var exit ui.ExitError
	if !errors.As(err, &exit) || exit.Code != ui.ExitRefer {
		t.Fatalf("a Rust comparison refused under --publish must be referred (exit 4), got %v:\n%s", err, out)
	}
	if !strings.Contains(out, referral.DisqualificationAPISurfaceUncomputable) || !strings.Contains(out, "probe") {
		t.Errorf("the referral must name the component and why, got:\n%s", out)
	}
	if !strings.Contains(out, "must not happen in the same process") {
		t.Errorf("the referral must say why the comparison did not run, got:\n%s", out)
	}
	if len(forge.published) != 1 {
		t.Fatalf("published %d statuses, want 1", len(forge.published))
	}
}

// A finding the loader could not place carries no path, and locate must
// report its message on its own rather than joining an empty path onto the
// component's directory, which would point at the directory as though it
// were the file.
func TestLocateReportsAnUnplacedFindingsMessageAlone(t *testing.T) {
	got := locate([]contract.Finding{{Message: "Removed: removed"}}, "sdk")
	if len(got) != 1 || got[0] != "Removed: removed" {
		t.Errorf("locate = %v, want the bare message", got)
	}
}

// goSum renders a go.sum pinning each module at the version given, both the
// module line and the go.mod line git would carry for it.
func goSum(modules map[string]string) string {
	var b strings.Builder
	for name, version := range modules {
		fmt.Fprintf(&b, "%s %s h1:aaaa=\n%s %s/go.mod h1:bbbb=\n", name, version, name, version)
	}
	return b.String()
}

// dependencyExemption covers the manifest paths outright, so what the run
// reports about them is this check's verdict and not the absence of a
// declaration.
func dependencyExemption(paths ...string) string {
	return "exemptions:\n  - name: dependency-maintenance\n    reason: lockfile maintenance\n    paths: [\"" +
		strings.Join(paths, "\", \"") + "\"]\n"
}

// A package at HEAD the merge-base did not pin refers, and the evidence names
// it: the gap an advisory database leaves is code nobody has looked at
// entering the tree, which no clean SCA run says anything about.
func TestReviewRefersAnAddedDependency(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{
			referral.FileName: dependencyExemption("go.sum"),
			"go.sum":          goSum(map[string]string{"github.com/spf13/cobra": "v1.10.1"}),
		},
		map[string]string{"go.sum": goSum(map[string]string{
			"github.com/spf13/cobra":         "v1.10.1",
			"github.com/google/licensecheck": "v0.3.1",
		})},
	)

	out, err := runReview(t, dir, base)
	if err == nil {
		t.Fatalf("an added dependency must be referred:\n%s", out)
	}
	if !strings.Contains(out, referral.DisqualificationDependencyAdded) {
		t.Errorf("expected the added-dependency veto, got:\n%s", out)
	}
	if !strings.Contains(out, "github.com/google/licensecheck") {
		t.Errorf("the veto must name the package that arrived, got:\n%s", out)
	}
}

// A version move on a name both sides pin is not an addition. It may still be
// referred by other means; what it is never referred for is this.
func TestReviewDoesNotReferAVersionBumpAsAnAddition(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{
			referral.FileName: dependencyExemption("go.sum"),
			"go.sum":          goSum(map[string]string{"github.com/spf13/cobra": "v1.10.1"}),
		},
		map[string]string{"go.sum": goSum(map[string]string{"github.com/spf13/cobra": "v1.10.2"})},
	)

	out, err := runReview(t, dir, base)
	if err != nil {
		t.Fatalf("a bump of a package already pinned adds nothing: %v\n%s", err, out)
	}
	if strings.Contains(out, referral.DisqualificationDependencyAdded) {
		t.Errorf("a version move is not an addition, got:\n%s", out)
	}
	if !strings.Contains(out, gateDependencies+"(go.sum)") {
		t.Errorf("a manifest that was compared must say so under its own name, got:\n%s", out)
	}
}

// A removal is the opposite of new untrusted code arriving, and carries none
// of the supply-chain risk the veto exists for.
func TestReviewDoesNotReferARemovedDependency(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{
			referral.FileName: dependencyExemption("go.sum"),
			"go.sum": goSum(map[string]string{
				"github.com/spf13/cobra":         "v1.10.1",
				"github.com/google/licensecheck": "v0.3.1",
			}),
		},
		map[string]string{"go.sum": goSum(map[string]string{"github.com/spf13/cobra": "v1.10.1"})},
	)

	out, err := runReview(t, dir, base)
	if err != nil {
		t.Fatalf("dropping a dependency must not be referred: %v\n%s", err, out)
	}
	if strings.Contains(out, referral.DisqualificationDependencyAdded) {
		t.Errorf("a removal is not an addition, got:\n%s", out)
	}
}

// A manifest that cannot be read — here a poetry.lock with no lock-version the
// reader knows — is a gap the report says out loud. "lydite does not know
// whether this change added a dependency" must not reach the verdict "it did
// not".
func TestReviewRefersAManifestItCannotRead(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{
			referral.FileName: dependencyExemption("poetry.lock"),
			"poetry.lock":     "[[package]]\nname = \"requests\"\nversion = \"2.32.3\"\n",
		},
		map[string]string{"poetry.lock": "[[package]]\nname = \"requests\"\nversion = \"2.32.4\"\n"},
	)

	out, err := runReview(t, dir, base)
	if err == nil {
		t.Fatalf("a manifest nothing here parses must be referred:\n%s", out)
	}
	if !strings.Contains(out, referral.DisqualificationDependencyDeltaUnmeasured) {
		t.Errorf("expected the unmeasured-delta veto, got:\n%s", out)
	}
	if !strings.Contains(out, "lock-version") {
		t.Errorf("the veto must say why the manifest went unread, got:\n%s", out)
	}
}

// A manifest the merge-base does not have pins nothing there, so every
// package in it is arriving with this change.
func TestReviewRefersEveryPackageInANewManifest(t *testing.T) {
	cargoLock := "version = 4\n\n[[package]]\nname = \"anstyle\"\nversion = \"1.0.13\"\n"
	dir, base := reviewRepo(t,
		map[string]string{referral.FileName: dependencyExemption("Cargo.lock")},
		map[string]string{"Cargo.lock": cargoLock},
	)

	out, err := runReview(t, dir, base)
	if err == nil {
		t.Fatalf("a manifest with no base-side content adds everything in it:\n%s", out)
	}
	if !strings.Contains(out, referral.DisqualificationDependencyAdded) || !strings.Contains(out, "anstyle") {
		t.Errorf("expected every package in the new manifest to be named, got:\n%s", out)
	}
}

// package-lock.json is the one manifest whose reader cannot tolerate empty
// content the way go.mod, go.sum and Cargo.lock can: json.Unmarshal on nil or
// empty bytes is an error, not an empty document. A manifest the merge-base
// does not have must therefore never reach that reader at all — the absent
// path has to short-circuit to the empty set before Extract is ever called,
// and this is the one case that tells "short-circuited" apart from "called
// with nil content".
func TestReviewRefersEveryPackageInANewNPMManifest(t *testing.T) {
	lock := `{"packages":{"node_modules/left-pad":{"version":"1.3.0","resolved":"https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz"}}}`
	dir, base := reviewRepo(t,
		map[string]string{referral.FileName: dependencyExemption("package-lock.json")},
		map[string]string{"package-lock.json": lock},
	)

	out, err := runReview(t, dir, base)
	if err == nil {
		t.Fatalf("a manifest with no base-side content adds everything in it:\n%s", out)
	}
	if !strings.Contains(out, referral.DisqualificationDependencyAdded) || !strings.Contains(out, "left-pad") {
		t.Errorf("expected every package in the new manifest to be named, not reported as unmeasured, got:\n%s", out)
	}
}

// A path that is no manifest is compared over by nothing, and the report says
// nothing about it.
func TestReviewComparesNoDependenciesForAPathThatIsNoManifest(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{referral.FileName: dependencyExemption("README.md"), "README.md": "hello"},
		map[string]string{"README.md": "hello again"},
	)

	out, err := runReview(t, dir, base)
	if err != nil {
		t.Fatalf("expected an unattended pass, got %v:\n%s", err, out)
	}
	if strings.Contains(out, gateDependencies+"(") {
		t.Errorf("no manifest was touched, so no manifest row belongs in the report:\n%s", out)
	}
}

// bumpExemption covers the manifest paths on the condition ADR 0047 defines:
// every version moves by a patch or a minor, with the licence and SCA rows
// passing.
func bumpExemption(paths ...string) string {
	return "exemptions:\n  - name: dependency-bump\n    reason: routine version maintenance, no new dependency\n" +
		"    versions: " + referral.VersionsPatchAndMinor + "\n    paths: [\"" +
		strings.Join(paths, "\", \"") + "\"]\n"
}

// scanReports writes a report directory holding a scan document whose rows
// carry the statuses given, keyed by label.
func scanReports(t *testing.T, rows map[string]contract.Status) string {
	t.Helper()
	dir := t.TempDir()
	type jsonRow struct {
		Status contract.Status `json:"status"`
		Label  string          `json:"label"`
	}
	doc := struct {
		Command string    `json:"command"`
		Verdict string    `json:"verdict"`
		Rows    []jsonRow `json:"rows"`
	}{Command: "scan", Verdict: "pass"}
	for label, status := range rows {
		doc.Rows = append(doc.Rows, jsonRow{Status: status, Label: label})
	}
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, documentName("scan")), body, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// cleanScan is a Go component whose licence gate and advisory check both ran
// and passed — the evidence a version-bump exemption's condition asks for.
func cleanScan(t *testing.T) string {
	t.Helper()
	return scanReports(t, map[string]contract.Status{
		"gosec(cli)":       contract.StatusPass,
		"govulncheck(cli)": contract.StatusPass,
		"licence(cli)":     contract.StatusPass,
	})
}

// bumpRepo is a patch bump of one module already pinned, under an exemption
// conditioned on patch-and-minor.
func bumpRepo(t *testing.T) (string, string) {
	t.Helper()
	return reviewRepo(t,
		map[string]string{
			referral.FileName: bumpExemption("go.sum"),
			"go.sum":          goSum(map[string]string{"github.com/spf13/cobra": "v1.10.1"}),
		},
		map[string]string{"go.sum": goSum(map[string]string{"github.com/spf13/cobra": "v1.10.2"})},
	)
}

// The whole condition met: every version moved by a patch, and the licence and
// SCA rows for every component ran and passed in the scan document.
func TestReviewExemptsAPatchBumpWithPassingLicenceAndSCARows(t *testing.T) {
	dir, base := bumpRepo(t)

	out, err := runReview(t, dir, base, "--reports", cleanScan(t))
	if err != nil {
		t.Fatalf("expected an unattended pass, got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "exempt: dependency-bump") {
		t.Errorf("a pass must name the declaration that allowed it, got:\n%s", out)
	}
}

// Without the evidence the condition cannot be met, so every local run — and
// any CI job that does not pass the flag — refers the same change.
func TestReviewRefersAVersionBumpWithNoReports(t *testing.T) {
	dir, base := bumpRepo(t)

	out, err := runReview(t, dir, base)
	if err == nil {
		t.Fatalf("a condition with no evidence behind it must refer:\n%s", out)
	}
	if !strings.Contains(out, "dependency-bump covers these paths") {
		t.Errorf("the referral must name the exemption whose condition went unmet, got:\n%s", out)
	}
	if strings.Contains(out, "exempt:") {
		t.Errorf("an unmet condition grants nothing, got:\n%s", out)
	}
}

// A clean SCA run says something about advisories and nothing about licences,
// and the bump that introduces a copyleft dependency is precisely a
// lockfile-only change with a clean SCA run.
func TestReviewRefersAVersionBumpWhoseLicenceGateFailed(t *testing.T) {
	dir, base := bumpRepo(t)
	reports := scanReports(t, map[string]contract.Status{
		"gosec(cli)":       contract.StatusPass,
		"govulncheck(cli)": contract.StatusPass,
		"licence(cli)":     contract.StatusFail,
	})

	out, err := runReview(t, dir, base, "--reports", reports)
	if err == nil {
		t.Fatalf("a failing licence gate must not satisfy the condition:\n%s", out)
	}
	if strings.Contains(out, "exempt:") {
		t.Errorf("an unmet condition grants nothing, got:\n%s", out)
	}
}

// A component the scan document names with no licence row at all is a
// component nothing measured, which must not read as one that passed.
func TestReviewRefersAVersionBumpWithNoLicenceRowForAComponent(t *testing.T) {
	dir, base := bumpRepo(t)
	reports := scanReports(t, map[string]contract.Status{
		"gosec(cli)":       contract.StatusPass,
		"govulncheck(cli)": contract.StatusPass,
		"licence(cli)":     contract.StatusPass,
		"biome(web)":       contract.StatusPass,
	})

	out, err := runReview(t, dir, base, "--reports", reports)
	if err == nil {
		t.Fatalf("a component with no licence row must not satisfy the condition:\n%s", out)
	}
}

// A component whose advisory check is missing from the document is evidence
// nobody took, and the condition asks for evidence.
func TestReviewRefersAVersionBumpWithNoAdvisoryRowForAComponent(t *testing.T) {
	dir, base := bumpRepo(t)
	reports := scanReports(t, map[string]contract.Status{
		"gosec(cli)":   contract.StatusPass,
		"licence(cli)": contract.StatusPass,
	})

	out, err := runReview(t, dir, base, "--reports", reports)
	if err == nil {
		t.Fatalf("a Go component with no govulncheck row must not satisfy the condition:\n%s", out)
	}
}

// cliComponent declares one Go component named cli, rooted at the repository
// root, so a run can be held to needing its licence and advisory rows even
// where the scan document names it for nothing at all.
const cliComponent = "components:\n  - name: cli\n    dir: .\n    runner: go-test\n"

// A component switched off in .lydite/config.yml, or a scan that never ran,
// carries no row of any kind — and that must not read the same as one whose
// rows all passed.
func TestReviewRefersAVersionBumpWithADeclaredComponentMissingFromTheScan(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{
			referral.FileName:  bumpExemption("go.sum"),
			component.FileName: cliComponent,
			"go.sum":           goSum(map[string]string{"github.com/spf13/cobra": "v1.10.1"}),
		},
		map[string]string{"go.sum": goSum(map[string]string{"github.com/spf13/cobra": "v1.10.2"})},
	)
	reports := scanReports(t, map[string]contract.Status{})

	out, err := runReview(t, dir, base, "--reports", reports)
	if err == nil {
		t.Fatalf("a declared component absent from the scan must not satisfy the condition:\n%s", out)
	}
}

// A declared Go component's advisory row can be missing even where nothing
// in the document hints at its language at all — no gosec row to infer from
// — and the declaration is what has to catch it.
func TestReviewRefersAVersionBumpWithADeclaredGoComponentMissingItsAdvisoryRow(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{
			referral.FileName:  bumpExemption("go.sum"),
			component.FileName: cliComponent,
			"go.sum":           goSum(map[string]string{"github.com/spf13/cobra": "v1.10.1"}),
		},
		map[string]string{"go.sum": goSum(map[string]string{"github.com/spf13/cobra": "v1.10.2"})},
	)
	reports := scanReports(t, map[string]contract.Status{"licence(cli)": contract.StatusPass})

	out, err := runReview(t, dir, base, "--reports", reports)
	if err == nil {
		t.Fatalf("a declared Go component with a passing licence row and no advisory row must not satisfy the condition:\n%s", out)
	}
}

// A change patching one dependency and majoring another is not boring as a
// whole, whatever the scan says about either.
func TestReviewRefersAMajorBumpWithPassingRows(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{
			referral.FileName: bumpExemption("go.sum"),
			"go.sum": goSum(map[string]string{
				"github.com/spf13/cobra":      "v1.10.1",
				"github.com/go-git/go-git/v5": "v5.11.0",
			}),
		},
		map[string]string{"go.sum": goSum(map[string]string{
			"github.com/spf13/cobra":      "v1.10.2",
			"github.com/go-git/go-git/v5": "v6.0.0",
		})},
	)

	out, err := runReview(t, dir, base, "--reports", cleanScan(t))
	if err == nil {
		t.Fatalf("a major bump must not be covered by a patch-and-minor condition:\n%s", out)
	}
	if strings.Contains(out, "exempt:") {
		t.Errorf("an unmet condition grants nothing, got:\n%s", out)
	}
}

// A disqualifier vetoes any match, condition met or not: an added package is
// new code entering the tree, and no version arithmetic and no clean scan says
// anything about that.
func TestReviewRefersAnAddedDependencyDespiteTheCondition(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{
			referral.FileName: bumpExemption("go.sum"),
			"go.sum":          goSum(map[string]string{"github.com/spf13/cobra": "v1.10.1"}),
		},
		map[string]string{"go.sum": goSum(map[string]string{
			"github.com/spf13/cobra":         "v1.10.2",
			"github.com/google/licensecheck": "v0.3.1",
		})},
	)

	out, err := runReview(t, dir, base, "--reports", cleanScan(t))
	if err == nil {
		t.Fatalf("an added dependency must be referred whatever the exemption says:\n%s", out)
	}
	if !strings.Contains(out, referral.DisqualificationDependencyAdded) {
		t.Errorf("expected the added-dependency veto, got:\n%s", out)
	}
}

// reviewFlowVerdicts is the report's verdict for each verdict reviewdecision
// decides. The two spell the same words, and the map says so rather than a
// conversion assuming it.
var reviewFlowVerdicts = map[reviewdecision.Verdict]contract.Verdict{
	reviewdecision.VerdictPass:  contract.VerdictPass,
	reviewdecision.VerdictRefer: contract.VerdictRefer,
	reviewdecision.VerdictFail:  contract.VerdictFail,
}

// reviewFlowExitVerdicts is the report's verdict for each exit code a review
// run returns, which is the verdict of the report the command itself built.
var reviewFlowExitVerdicts = map[int]contract.Verdict{0: contract.VerdictPass, 1: contract.VerdictFail, ui.ExitRefer: contract.VerdictRefer}

// reviewFlowDecide decides a fixture's review the way the command does, and
// renders its rows into a report of their own.
func reviewFlowDecide(t *testing.T, dir, base string) (*ui.Report, reviewdecision.Result) {
	t.Helper()
	ctx := context.Background()
	baseSHA, err := reviewdecision.ResolveBase(ctx, dir, base, "")
	if err != nil {
		t.Fatalf("ResolveBase: %v", err)
	}
	var progress bytes.Buffer
	surfaces, err := reviewdecision.Surfaces(ctx, dir, baseSHA, "", false, commandToolchains{&progress}, &progress)
	if err != nil {
		t.Fatalf("Surfaces: %v\n%s", err, progress.String())
	}
	result, err := reviewdecision.Decide(ctx, reviewdecision.Input{Dir: dir, Base: baseSHA, Surfaces: surfaces})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	report := ui.NewReport("review")
	if err := addOutcomeRows(report, result.Outcomes); err != nil {
		t.Fatalf("addOutcomeRows: %v", err)
	}
	return report, result
}

// The report's verdict and the decision's are one value: the rows are rendered
// from the outcomes the decision's verdict is folded from, so no fixture's
// report can say anything the decision did not — and the command's own exit
// code agrees with both.
func TestReviewReportVerdictIsTheDecisionsVerdict(t *testing.T) {
	suppressed := "exemptions:\n  - name: go-source\n    reason: ordinary source edits\n    paths: [\"src/**\"]\n"
	for _, tc := range []struct {
		name    string
		base    map[string]string
		head    map[string]string
		message string
		want    contract.Verdict
	}{
		{
			name: "exempt",
			base: map[string]string{referral.FileName: "exemptions:\n  - name: readme-only\n    reason: r\n    paths: [\"README.md\"]\n", "README.md": "hello"},
			head: map[string]string{"README.md": "hello again"},
			want: contract.VerdictPass,
		},
		{
			name: "nothing declared",
			base: map[string]string{"README.md": "hello"},
			head: map[string]string{"README.md": "hello again"},
			want: contract.VerdictRefer,
		},
		{
			name: "a disqualifier vetoes a match",
			base: map[string]string{referral.FileName: suppressed, "src/a.go": "package src\n"},
			head: map[string]string{"src/a.go": "package src\n\nvar x = eval() // #nosec G204\n"},
			want: contract.VerdictRefer,
		},
		{
			name: "a bundled exemption change",
			base: map[string]string{"README.md": "hello"},
			head: map[string]string{referral.FileName: "exemptions:\n  - name: wide\n    reason: r\n    paths: [\"**\"]\n", "src/app.go": "package src"},
			want: contract.VerdictFail,
		},
		{
			name: "an isolated exemption change",
			base: map[string]string{"README.md": "hello"},
			head: map[string]string{referral.FileName: "exemptions:\n  - name: wide\n    reason: r\n    paths: [\"**\"]\n"},
			want: contract.VerdictRefer,
		},
		{
			name: "an additive API change",
			base: sdkBase(sdkOptIn),
			head: map[string]string{"sdk/api.go": sdkAPI + "\n// Also runs the thing.\nfunc Also() {}\n"},
			want: contract.VerdictPass,
		},
		{
			name: "an undeclared API break",
			base: sdkBase(sdkOptIn),
			head: map[string]string{"sdk/api.go": "package sdk\n"},
			want: contract.VerdictFail,
		},
		{
			name:    "a declared API break",
			base:    sdkBase(sdkOptIn),
			head:    map[string]string{"sdk/api.go": "package sdk\n"},
			message: "feat(sdk)!: drop Do",
			want:    contract.VerdictRefer,
		},
		{
			name: "an API surface nothing could compare",
			base: func() map[string]string {
				b := sdkBase(sdkOptIn)
				b["sdk/api.go"] = "package sdk\n\nfunc Do(n int) error { return \n"
				return b
			}(),
			head: map[string]string{"sdk/api.go": sdkAPI},
			want: contract.VerdictRefer,
		},
		{
			name: "a manifest that added nothing",
			base: map[string]string{
				referral.FileName: dependencyExemption("go.sum"),
				"go.sum":          goSum(map[string]string{"github.com/spf13/cobra": "v1.10.1"}),
			},
			head: map[string]string{"go.sum": goSum(map[string]string{"github.com/spf13/cobra": "v1.10.2"})},
			want: contract.VerdictPass,
		},
		{
			name: "an added dependency",
			base: map[string]string{
				referral.FileName: dependencyExemption("go.sum"),
				"go.sum":          goSum(map[string]string{"github.com/spf13/cobra": "v1.10.1"}),
			},
			head: map[string]string{"go.sum": goSum(map[string]string{
				"github.com/spf13/cobra":         "v1.10.1",
				"github.com/google/licensecheck": "v0.3.1",
			})},
			want: contract.VerdictRefer,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message := tc.message
			if message == "" {
				message = "head"
			}
			dir, base := reviewRepoSaying(t, tc.base, tc.head, message)

			report, result := reviewFlowDecide(t, dir, base)
			if got := reviewFlowVerdicts[result.Verdict]; report.Verdict() != got {
				t.Errorf("the report's verdict is %q and the decision's is %q (%q)", report.Verdict(), got, result.Verdict)
			}
			if report.Verdict() != tc.want {
				t.Errorf("verdict = %q, want %q", report.Verdict(), tc.want)
			}

			out, err := runReview(t, dir, base)
			code := 0
			var exit ui.ExitError
			if errors.As(err, &exit) {
				code = exit.Code
			} else if err != nil {
				t.Fatalf("review: %v\n%s", err, out)
			}
			if got, ok := reviewFlowExitVerdicts[code]; !ok || got != reviewFlowVerdicts[result.Verdict] {
				t.Errorf("the command exited %d and the decision is %q:\n%s", code, result.Verdict, out)
			}
		})
	}
}

// Each status a decision reaches renders as exactly one row status, and one
// that votes the same way: a pass as a pass, a referral as a referral, a
// failure as a failure, and a concern that never votes as one that does not.
func TestReviewRendersEachDecidedStatusAsOneRowStatus(t *testing.T) {
	want := map[reviewdecision.Status]contract.Status{
		reviewdecision.StatusPass:      contract.StatusPass,
		reviewdecision.StatusRefer:     contract.StatusRefer,
		reviewdecision.StatusFail:      contract.StatusFail,
		reviewdecision.StatusNonVoting: contract.StatusUnmeasured,
	}
	if len(rowStatus) != len(want) {
		t.Errorf("rowStatus = %v, want %v", rowStatus, want)
	}
	for status, row := range want {
		if got := rowStatus[status]; got != row {
			t.Errorf("rowStatus[%q] = %q, want %q", status, got, row)
		}
	}
}

// Showing only the first listCap disqualifications is presentation: the rest
// become one count carrying their status, and the referral row after it still
// refers, so the report's verdict is the decision's however much it shows.
func TestReviewCapsDisqualificationsWithoutMovingTheVerdict(t *testing.T) {
	var outcomes []reviewdecision.Outcome
	var dqs []referral.Disqualification
	for i := range listCap + 2 {
		dq := referral.Disqualification{Kind: "suppression added", Path: fmt.Sprintf("src/a%d.go", i), Evidence: fmt.Sprintf("src/a%d.go introduces #nosec", i)}
		dqs = append(dqs, dq)
		outcomes = append(outcomes, reviewdecision.Outcome{Kind: reviewdecision.KindDisqualification, Status: reviewdecision.StatusRefer, Disqualification: dq})
	}
	d := referral.Decision{Referred: true, Exemption: "go-source", Disqualifications: dqs}
	outcomes = append(outcomes, reviewdecision.Outcome{Kind: reviewdecision.KindReferral, Status: reviewdecision.StatusRefer, Decision: d, Exemptions: 1})

	report := ui.NewReport("review")
	if err := addOutcomeRows(report, outcomes); err != nil {
		t.Fatalf("addOutcomeRows: %v", err)
	}
	rows := report.Rows()
	if len(rows) != listCap+2 {
		t.Fatalf("rows = %+v, want %d disqualifications, a count and the referral", rows, listCap)
	}
	for i, row := range rows[:listCap] {
		if row.Status != contract.StatusRefer || row.Label != "suppression added" || row.Value != dqs[i].Evidence {
			t.Errorf("row %d = %+v, want disqualification %+v", i, row, dqs[i])
		}
	}
	if more := rows[listCap]; more.Status != contract.StatusRefer || more.Label != "more disqualifiers" || more.Value != "2 not shown" {
		t.Errorf("count row = %+v, want a referring count of the 2 not shown", more)
	}
	if last := rows[len(rows)-1]; last.Status != contract.StatusRefer || last.Label != "referral" || last.Value != "go-source matched, then disqualified" {
		t.Errorf("referral row = %+v, want the vetoed match, referring", last)
	}
	if report.Verdict() != contract.VerdictRefer {
		t.Errorf("verdict = %q, want %q", report.Verdict(), contract.VerdictRefer)
	}
}

// A run of disqualifications no longer than listCap renders each one and no
// count.
func TestReviewShowsEveryDisqualificationUpToTheCap(t *testing.T) {
	var outcomes []reviewdecision.Outcome
	for i := range listCap {
		outcomes = append(outcomes, reviewdecision.Outcome{Kind: reviewdecision.KindDisqualification, Status: reviewdecision.StatusRefer,
			Disqualification: referral.Disqualification{Kind: "tests removed", Evidence: fmt.Sprintf("t%d deleted", i)}})
	}
	report := ui.NewReport("review")
	if err := addOutcomeRows(report, outcomes); err != nil {
		t.Fatalf("addOutcomeRows: %v", err)
	}
	if rows := report.Rows(); len(rows) != listCap || rows[len(rows)-1].Label != "tests removed" {
		t.Errorf("rows = %+v, want exactly the %d disqualifications", rows, listCap)
	}
}

// An outcome the report has no rendering for is an error, never a row: a
// status rendered as nothing in particular would stop voting, and a concern
// left out would read as one that passed. Nothing is rendered for either.
func TestReviewRefusesAnOutcomeItCannotRender(t *testing.T) {
	for _, tc := range []struct {
		name     string
		outcomes []reviewdecision.Outcome
		want     string
	}{
		{
			name: "an unknown status",
			outcomes: []reviewdecision.Outcome{
				{Kind: reviewdecision.KindReferral, Status: reviewdecision.StatusPass},
				{Kind: reviewdecision.KindReferral, Status: "maybe"},
			},
			want: `status "maybe"`,
		},
		{
			name:     "an unknown kind",
			outcomes: []reviewdecision.Outcome{{Kind: "mystery", Status: reviewdecision.StatusRefer}},
			want:     `kind "mystery"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := ui.NewReport("review")
			err := addOutcomeRows(report, tc.outcomes)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("addOutcomeRows = %v, want an error naming %s", err, tc.want)
			}
			if len(report.Rows()) != 0 {
				t.Errorf("rows = %+v, want nothing rendered before the refusal", report.Rows())
			}
		})
	}
}

// A review that publishes nothing needs nothing from the platform: no token,
// no repository. Only a run that posts asks for either.
func TestReviewPlainRunNeedsNoPlatformEnvironment(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{
			referral.FileName: "exemptions:\n  - name: readme-only\n    reason: docs\n    paths: [\"README.md\"]\n",
			"README.md":       "hello",
		},
		map[string]string{"README.md": "hello again"})
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_REPOSITORY", "")

	out, err := runReview(t, dir, base)
	if err != nil {
		t.Fatalf("a plain review with no platform environment failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "exempt: readme-only") {
		t.Errorf("the report does not state the exemption:\n%s", out)
	}
}

// The decision's warnings reach the run's stderr: an event that cannot be read
// is named there, so a break declared only in the title nobody read is not
// dropped without a word.
func TestReviewWritesTheDecisionsWarnings(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{"README.md": "hello"},
		map[string]string{"README.md": "hello again"})
	missing := filepath.Join(t.TempDir(), "does-not-exist.json")

	out, err := runReview(t, dir, base, "--event", missing)
	var exit ui.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("review: %v\n%s", err, out)
	}
	if want := "warning: could not read the event at " + missing; !strings.Contains(out, want) {
		t.Errorf("the run does not write the decision's warning %q:\n%s", want, out)
	}
}

// A review that completes leaves its report behind as review.json, the
// document publish folds into the comment: its referral row is the one the
// terminal report states.
func TestReviewWritesItsReportDocument(t *testing.T) {
	dir, base := reviewRepo(t,
		map[string]string{
			referral.FileName: "exemptions:\n  - name: readme-only\n    reason: docs\n    paths: [\"README.md\"]\n",
			"README.md":       "hello",
		},
		map[string]string{"README.md": "hello again"})

	if out, err := runReview(t, dir, base); err != nil {
		t.Fatalf("review: %v\n%s", err, out)
	}
	doc, err := readDocument(documentPath(reportsDir(dir), "review"))
	if err != nil {
		t.Fatalf("a completed review wrote no review.json: %v", err)
	}
	var referralRow *ui.Row
	for i := range doc.Rows {
		if doc.Rows[i].Label == "referral" {
			referralRow = &doc.Rows[i]
		}
	}
	if referralRow == nil || referralRow.Value != "exempt: readme-only" {
		t.Errorf("review.json rows = %+v, want the referral row stating the exemption", doc.Rows)
	}
}

// A version condition fails on its versions or on its evidence, and the two
// send a reader to different places: one is a package to read about, the other
// a scan report nobody passed.
func TestReviewSaysWhichHalfOfTheVersionConditionFailed(t *testing.T) {
	const module, evidence = "golang.org/x/crypto", "the licence and SCA rows for every component must have run"
	zero, zeroBase := reviewRepo(t,
		map[string]string{
			referral.FileName: bumpExemption("go.sum", "go.mod"),
			"go.sum":          goSum(map[string]string{module: "v0.61.0"}),
			"go.mod":          "module m\n\nrequire " + module + " v0.61.0\n",
		},
		map[string]string{
			"go.sum": goSum(map[string]string{module: "v0.62.0"}),
			"go.mod": "module m\n\nrequire " + module + " v0.62.0\n",
		},
	)
	out, err := runReview(t, zero, zeroBase, "--reports", cleanScan(t))
	if err == nil {
		t.Fatalf("a minor inside 0.x must refer:\n%s", out)
	}
	if got := strings.Count(out, module+" v0.61.0 to v0.62.0 is a minor bump inside 0.x"); got != 1 {
		t.Errorf("the bump both manifests carry must be named once, got %d:\n%s", got, out)
	}
	if strings.Contains(out, evidence) {
		t.Errorf("the scan evidence was given and is not what failed:\n%s", out)
	}

	patch, patchBase := bumpRepo(t)
	out, err = runReview(t, patch, patchBase)
	if err == nil {
		t.Fatalf("a condition with no evidence behind it must refer:\n%s", out)
	}
	if !strings.Contains(out, evidence) || strings.Contains(out, " to v1.10.2") {
		t.Errorf("only the scan evidence is missing, got:\n%s", out)
	}
}

func TestReviewShowsNoFileNameAsALineOfItsOwn(t *testing.T) {
	const name, forged = "src/a\nforged", `"src/a\nforged"`
	exemptions := "exemptions:\n  - name: readme-only\n    reason: r\n    paths: [\"README.md\"]\n"
	for label, head := range map[string]map[string]string{
		"uncovered": {name: "x"},
		"bundled":   {name: "x", referral.FileName: exemptions},
	} {
		t.Run(label, func(t *testing.T) {
			base := map[string]string{"README.md": "hello"}
			if label == "uncovered" {
				base[referral.FileName] = exemptions
			}
			dir, sha := reviewRepo(t, base, head)
			out, err := runReview(t, dir, sha)
			if err == nil || !strings.Contains(out, forged) || strings.Contains(out, name) {
				t.Errorf("want the file name quoted on one line, got %v:\n%s", err, out)
			}
		})
	}
}
