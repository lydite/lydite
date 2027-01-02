package scanstages

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/config"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/scanlang"
	"lydite/lydite/internal/toolchain"
)

// Disposition is what a scan does with one declared component.
type Disposition string

const (
	// Unscanned is a component whose language lydite has no scanner for,
	// including a raw command that states no language at all. Nothing runs
	// over it, and the caller says so rather than dropping it: a component
	// nothing scans, dropped in silence, reads exactly like one that was
	// scanned and found clean.
	Unscanned Disposition = "unscanned"
	// Disabled is a component whose language has a scanner that
	// .lydite/config.yml leaves switched off. Nothing runs over it. Whether
	// that is worth a row is the caller's to decide from the language: Go,
	// Rust and TypeScript are on unless a repository turns them off, so one
	// of them being off is an opt-out the repository stated, while shell is
	// off until a repository turns it on, so nobody opted out.
	Disabled Disposition = "disabled"
	// Duplicate is a component whose checks would look at exactly what an
	// earlier component's already do — the same language and directory, and no
	// difference in the environment, setup or build tags that reaches a check.
	// Its checks are not run a second time.
	Duplicate Disposition = "duplicate"
	// Scan is a component whose language checks run.
	Scan Disposition = "scan"
)

// Planned is one declared component and what the scan does with it.
type Planned struct {
	Component component.Component
	// Lang is the language the component is scanned as: stated by its
	// runner or its own lang:, and empty for a raw command stating neither.
	Lang        runner.Lang
	Disposition Disposition

	// DuplicateOf names the earlier component whose checks already cover
	// this one. Set only for Duplicate.
	DuplicateOf string

	// Dir is the component's directory joined onto the scan root, where its
	// checks run. Set only for Scan.
	Dir string
	// Env is the environment the component's checks run and install under.
	// Set only for Scan.
	Env executil.Env
	// ToolchainKey identifies the component's resolved toolchain, keying the
	// scanners a check installs under it. Set only for Scan.
	ToolchainKey string
	// Root is the scan root, above which a check reads no configuration of the
	// component's. Set only for Scan.
	Root string
	// Tags is the build tags a Go component's tests are run with, which its
	// lint builds with too. Set only for Scan.
	Tags []string
	// Ignore is the advisories .lydite/config.yml accepts for a Kotlin
	// component. Set only for a Kotlin Scan.
	Ignore []config.IgnoredAdvisory
	// DeclaredLicences is the licences .lydite/config.yml states for packages
	// of a Kotlin component whose own cannot be read. Set only for a Kotlin Scan.
	DeclaredLicences []config.DeclaredLicence
	// OSVBaseURL is the OSV API a Kotlin component is checked against, and
	// empty for the public one. PlanComponents leaves it empty: a server the
	// repository named could answer that nothing is vulnerable, so only a test
	// sets it.
	OSVBaseURL string
	// CoveredBy names the earlier component whose checks already cover every
	// one of this entry's but the lint, the only one build tags reach: this
	// entry runs the lint alone, and no licence gate. Set only for Scan, and
	// empty where every check of the language runs.
	CoveredBy string
}

// PlanComponentsIn is the declaration, the configuration switching each
// language on or off, and the toolchains provisioning resolved for it.
type PlanComponentsIn struct {
	// Dir is the scan root each component's directory is joined onto.
	Dir         string
	File        component.File
	Config      config.Config
	Envs        toolchain.Envs
	Environment Environment
	// DependenciesOnly is the scan that runs no component's setup.
	DependenciesOnly bool
}

// PlanComponentsOut is one entry per declared component, in declaration order.
type PlanComponentsOut struct {
	Plan []Planned
}

// PlanComponents decides, for each declared component in declaration order,
// whether its checks run and under what environment. It runs nothing and
// writes nothing.
//
// Whether lydite has a scanner for the language is asked before whether the
// language is switched on. scanlang.Enabled answers false for every language
// it has no key for, so asking it first would send a language with no scanner
// down the opt-out branch, and report "nothing scans this" as "the repository
// switched this off".
//
// A component's checks are keyed by what they actually look at: the language
// they run for, the directory they run in, the environment they run under and,
// for the lint alone, the build tags it compiles with.
// component.validate enforces unique names and not unique directories, so two
// components over one root are legitimate — `lydite test` runs both suites and
// its scheduler serialises them. Their scanners would read the identical tree
// twice and report every finding twice, under two labels. Two declaring the
// same environment are one scan, carried by the first in declaration order:
// either name is honest, and declaration order does not vary between runs. Two
// declaring different environments are two builds: dropping one would scan the
// other's tree with an environment it never asked for, and a component
// declaring the CGO_ENABLED or SQLX_OFFLINE its language needs would fail on a
// build its declaration exists to make work — under the other component's
// name. A setup run before the scan is part of that key for the same reason: it
// decides what the checks find when they compile. Kotlin's advisory check reads
// lockfiles and no environment, so its key carries the environment only when a
// setup runs before the scan, which runs under it and can write those lockfiles;
// two Kotlin components differing only in environment are one scan. Two differing only in build
// tags are two lints and one of every other check, so the second carries
// CoveredBy: running the others again would report each of their claims under
// both names. Under DependenciesOnly no setup runs and no check reads build
// tags, so neither is part of the key, and keying on one would report each
// advisory twice.
func PlanComponents(_ context.Context, in PlanComponentsIn) (PlanComponentsOut, error) {
	plan := make([]Planned, 0, len(in.File.Components))
	// linted is every scan by what its lint reads, and scanned is the first of
	// them by what every other check reads, which is the same without tags.
	linted, scanned := map[string]string{}, map[string]string{}
	for _, c := range in.File.Components {
		lang := c.ScanLang()
		entry := Planned{Component: c, Lang: lang}
		if !scanlang.Scanned(lang) {
			entry.Disposition = Unscanned
			plan = append(plan, entry)
			continue
		}
		if !scanlang.Enabled(lang, in.Config) {
			entry.Disposition = Disabled
			plan = append(plan, entry)
			continue
		}
		dir := filepath.Join(in.Dir, filepath.FromSlash(c.Dir))
		// The component's declared environment as well as its toolchain,
		// composed exactly as `lydite test` composes it: a Rust component
		// declaring SQLX_OFFLINE or a Go one declaring CGO_ENABLED needs it to
		// build at all. Install carries none of it — see executil.Env.
		tc := in.Envs.For(c.Name)
		env := executil.Env{
			Check:   in.Environment.Compose(tc, c),
			Install: tc.Environ(),
		}
		key := string(lang) + "\x00" + filepath.Clean(dir)
		setup := c.SetupBeforeScan && !in.DependenciesOnly
		if lang != runner.Kotlin || setup {
			key += "\x00" + strings.Join(env.Check, "\x00")
		}
		tags := buildTags(c)
		if setup {
			key += "\x00setup\x00" + strings.Join(c.Setup, "\x00")
		}
		lintKey := key
		// An empty -tags keys apart from none: GOFLAGS' tags reach only the latter.
		if !in.DependenciesOnly && tags != nil {
			lintKey += "\x00tags\x00" + strings.Join(slices.Sorted(slices.Values(tags)), ",")
		}
		if by, done := linted[lintKey]; done {
			entry.Disposition = Duplicate
			entry.DuplicateOf = by
			plan = append(plan, entry)
			continue
		}
		linted[lintKey] = c.Name
		if by, done := scanned[key]; done {
			entry.CoveredBy = by
		} else {
			scanned[key] = c.Name
		}
		entry.Disposition = Scan
		entry.Dir = dir
		entry.Env = env
		entry.ToolchainKey = tc.Key()
		entry.Root = in.Dir
		entry.Tags = tags
		if lang == runner.Kotlin {
			entry.Ignore = in.Config.Kotlin.Advisories.Ignore
			entry.DeclaredLicences = in.Config.Kotlin.Licences.Declared
		}
		plan = append(plan, entry)
	}
	return PlanComponentsOut{Plan: plan}, nil
}

// buildTags is the build tags c's go-test args state, and none for a component
// whose suite is not go-test's.
func buildTags(c component.Component) []string {
	if c.Runner != runner.GoTest {
		return nil
	}
	// go-test supplies a Plain variant for any args.
	r, _ := runner.Lookup(c.Runner)
	inv, _ := r.Build(runner.Plain, c.Args)
	return runner.GoBuildTags(inv)
}
