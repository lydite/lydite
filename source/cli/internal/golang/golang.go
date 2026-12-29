// Package golang runs golangci-lint, gosec and govulncheck over a Go module,
// and classifies the licence of every module that module compiles. The three
// tools are installed via `go install` into a lydite-managed, version-keyed bin
// directory (never trusting whatever copy of one might already be on PATH) — the same "pin the exact toolchain, don't reuse ambient installs"
// principle as the TypeScript toolchain, just using Go's own install
// mechanism instead of npx/npm.
//
// The licence gate is LicenceCheck rather than part of Check, because it
// answers with a verdict a pass/fail Result cannot carry: a policy nobody
// stated and a base that could not be built each gate nothing, and neither may
// render as a check that ran and found nothing. Its caller holds the stated
// policy and the merge-base, which no language package knows how to resolve.
package golang

import (
	"context"

	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/gotool"
)

// Pinned so every invocation of lydite uses the exact same toolchain
// regardless of what's already on the machine.
const (
	gosecVersion       = "v2.30.0"
	govulncheckVersion = "v1.11.0"
	// xToolsVersion is the golang.org/x/tools both scanners are built against,
	// rather than the one each release declares. It reads the compiler's export
	// data, so it has to be at least as new as the newest Go a scanned
	// repository may declare: one that is older rejects that Go's standard
	// library as unreadable, and the scanner reports having checked nothing.
	xToolsVersion       = "v0.54.0"
	golangciLintVersion = "v2.16.0"

	gosecPkg       = "github.com/securego/gosec/v2/cmd/gosec@" + gosecVersion
	govulncheckPkg = "golang.org/x/vuln/cmd/govulncheck@" + govulncheckVersion
)

// pinDir is the go-pin manifest's directory, relative to the repository root.
const pinDir = "source/cli/internal/golang/go-pin"

// lintPinDir is the golangci-lint-pin manifest's directory, relative to the
// repository root.
const lintPinDir = "source/cli/internal/golang/golangci-lint-pin"

// PinnedInputs answers every pin this package holds, keyed by the manifest
// directory Dependabot watches and the tool, for the ruleset identity a report
// is measured under.
func PinnedInputs() map[string]string {
	return map[string]string{
		pinDir + "/gosec":              gosecVersion,
		pinDir + "/govulncheck":        govulncheckVersion,
		pinDir + "/golang.org/x/tools": xToolsVersion,
		lintPinDir + "/golangci-lint":  golangciLintVersion,
	}
}

// The gates this package reports under. A gate's name is the label its row
// carries and the key its finding count is recorded under, so the two are one
// constant rather than two literals that agree until one is edited.
const (
	GateGosec       = "gosec"
	GateGovulncheck = "govulncheck"
)

// FindingGates is every gate here that reports its findings as data.
//
// It exists so a consumer can tell a gate that found nothing from one that
// never applied: a clean run reports no findings at all, so the set of gates
// a language implies is the only thing that makes a zero distinguishable from
// an absence. A fresh slice per call, because a package-level one is a
// variable every caller can edit.
func FindingGates() []string {
	return []string{GateGolangciLint, GateGosec, GateGovulncheck, GateLicence}
}

// Check runs golangci-lint, gosec and govulncheck in dir, with env on top of
// the caller's own environment — the component's resolved Go toolchain. root and
// tags are Lint's.
//
// The tools are module-scoped: govulncheck exits with "no go.mod file" when
// run anywhere but a module root, which is why a Go component's directory has
// to be its module root. It is the same requirement internal/coverage already
// states for the same reason, and a component declared elsewhere fails here
// with govulncheck naming it.
//
// Results are named for the tool alone. Which component they belong to is the
// caller's to say.
func Check(ctx context.Context, dir, root string, env executil.Env, toolchainKey string, tags []string) []executil.Result {
	results := []executil.Result{Lint(ctx, dir, root, env, toolchainKey, tags)}

	if bin, err := ensure(ctx, env.Install, toolchainKey, "gosec", gosecVersion, gosecPkg); err != nil {
		// Detail as well as Err: report() prints Detail under a failing row
		// and nothing else, so a tool that would not install renders as a
		// bare `✗ gosec` with the cause in neither the terminal nor --json.
		results = append(results, executil.Result{Name: GateGosec, Err: err, Detail: err.Error(), Crashed: true})
	} else {
		results = append(results, runGosec(ctx, dir, env.Check, bin))
	}

	return append(results, CheckAdvisories(ctx, dir, env, toolchainKey)...)
}

// Lint runs golangci-lint alone, the one check here that build tags reach. root
// is the scan root, which bounds the search for a golangci config, and tags the
// build tags the component's tests are run with.
func Lint(ctx context.Context, dir, root string, env executil.Env, toolchainKey string, tags []string) executil.Result {
	return checkGolangciLint(ctx, dir, root, env, toolchainKey, tags)
}

// CheckAdvisories runs govulncheck alone, the one check here that answers for
// a component's dependencies.
func CheckAdvisories(ctx context.Context, dir string, env executil.Env, toolchainKey string) []executil.Result {
	bin, err := ensure(ctx, env.Install, toolchainKey, "govulncheck", govulncheckVersion, govulncheckPkg)
	if err != nil {
		return []executil.Result{{Name: GateGovulncheck, Err: err, Detail: err.Error(), Crashed: true}}
	}
	return []executil.Result{runGovulncheck(ctx, dir, env.Check, bin)}
}

// ensure installs one of this package's scanners, keyed by the component's
// resolved Go toolchain as well as by the tool's version.
//
// It exists for that key rather than for the install, which internal/gotool
// does for every Go program lydite runs. The key carries the component's resolved toolchain as well as the tool's
// version, because the toolchain is per component: a repository declaring `go
// 1.24` in one module and `go 1.28` in another builds this tool twice, and a
// single key would let whichever component ran first decide which build every
// other one gets. A tool built by an older Go rejects newer source outright —
// the failure GOTOOLCHAIN is pinned to prevent — and keyed on the tool alone
// the verdict would depend on declaration order.
//
// The key comes from toolchain.Env rather than being read back out of the
// environment: a downloaded toolchain and an ambient one that already
// satisfies the declaration both set GOTOOLCHAIN=local, and what separates
// them is the directory on PATH.
func ensure(ctx context.Context, env []string, toolchainKey, name, version, pkg string) (string, error) {
	return gotool.EnsureWith(ctx, env, name, version, pkg, toolchainKey,
		[]gotool.Require{{Module: "golang.org/x/tools", Version: xToolsVersion}})
}
