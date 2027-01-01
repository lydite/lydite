// Package depdelta is what a change did to a repository's dependencies: which
// packages it added, which it removed, and how far the versions of the ones it
// kept moved.
//
// It answers two different questions with one comparison. A package present at
// HEAD and absent at the merge-base is new code entering the tree, direct or
// transitive, and nothing a version string says makes it less new. A package
// present at both sides moved by a patch, a minor, a major, or by an amount
// this cannot say at all — which is the only input a condition on routine
// version maintenance can be built out of. See
// docs/adr/0047-an-added-dependency-refers-and-a-version-bump-is-conditionally-exempt.md.
//
// Every reader here takes bytes and a label. The base side of a comparison is
// `git show <merge-base>:<path>`, so nothing in this package runs git, reads a
// worktree, or knows where a manifest lives — a caller that read the content
// some other way gets the same answer.
//
// Go, Cargo, npm, yarn, pnpm, pip, Gradle and GitHub Actions have readers. A
// `package.json`, `Cargo.toml` or `pyproject.toml` declares requirements rather
// than pins, and CompareDeclared answers only whether an edit to one moved the
// versions of dependencies it already declares and nothing else. Detect says
// which manifest a path is and Manifest.Readable says whether a reader exists
// for it, so a caller can tell a manifest nothing here can parse from a path
// that is no manifest at all. The two must reach different verdicts: a set
// this could not build says nothing about whether the change added a
// dependency, and reporting that as "it added none" is the one failure
// direction the whole comparison exists to avoid.
//
// Verifying an Actions commit pin needs a tag resolved in the action's own
// repository. That arrives as a ResolveTag the caller supplies, so nothing
// here reaches the network either.
package depdelta

import (
	"fmt"
	"slices"

	"lydite/lydite/internal/golang"
	"lydite/lydite/internal/gradle"
	"lydite/lydite/internal/python"
	"lydite/lydite/internal/rust"
	"lydite/lydite/internal/typescript"
)

// Set is the packages one manifest pins, each with the versions pinned for
// it, and the origin and provenance recorded for each (name, version) pin
// where the ecosystem names them.
//
// A name carries a list rather than a version because a manifest legitimately
// pins two of one package — a cargo graph resolving `rand` at 0.8 and 0.9, an
// npm tree nesting a duplicate, a `replace` disagreeing with a `require`. The
// zero value is the empty set.
type Set struct {
	versions   map[string][]string
	origins    map[[2]string]string
	provenance map[[2]string]string
	// maven marks pins whose versions are Maven's, which order as semver does
	// only when they are plain semver.
	maven bool
	// unchecked is the (name, version) pins no advisory check reads.
	unchecked map[[2]string]bool
}

// NewSet is the set holding the versions each named package is pinned at,
// with no origin recorded for any of them — the shape a manifest with no
// origin signal of its own produces (`go.mod`, which pins no content hash).
// Each name's versions are sorted and deduplicated, so two readings of one
// manifest can never differ by the order a map happened to be ranged in.
func NewSet(versions map[string][]string) Set {
	return NewSetWithOrigins(versions, nil)
}

// NewSetWithOrigins is NewSet, additionally recording the origin — Cargo's
// `source`, npm's and yarn's `resolved`, pnpm's `resolution`, a go.sum
// content hash, a Python lockfile's source — each (name, version) pin names.
// A pair origins has nothing for is the empty string, the same answer NewSet
// gives every pair. No pin carries a provenance.
func NewSetWithOrigins(versions map[string][]string, origins map[[2]string]string) Set {
	return NewSetWithProvenance(versions, origins, nil)
}

// NewSetWithProvenance is NewSetWithOrigins, additionally recording each
// (name, version) pin's provenance: where the ecosystem fetches the package
// from, stated so that it does not move with the version — a registry or
// index, a git remote without its commit, a tarball's scheme and host. A
// pair provenance has nothing for is the empty string.
func NewSetWithProvenance(versions map[string][]string, origins, provenance map[[2]string]string) Set {
	s := Set{versions: make(map[string][]string, len(versions)), origins: map[[2]string]string{}, provenance: map[[2]string]string{}}
	for name, vs := range versions {
		sorted := slices.Clone(vs)
		slices.Sort(sorted)
		sorted = slices.Compact(sorted)
		s.versions[name] = sorted
		for _, v := range sorted {
			key := [2]string{name, v}
			if o := origins[key]; o != "" {
				s.origins[key] = o
			}
			if p := provenance[key]; p != "" {
				s.provenance[key] = p
			}
		}
	}
	return s
}

// Len is how many distinct packages the set holds.
func (s Set) Len() int { return len(s.versions) }

// Names is every package in the set, sorted.
func (s Set) Names() []string {
	names := make([]string, 0, len(s.versions))
	for name := range s.versions {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Has reports whether the set pins the package at all.
func (s Set) Has(name string) bool {
	_, ok := s.versions[name]
	return ok
}

// Versions is every version the set pins the package at, sorted, and empty
// when it does not pin it.
func (s Set) Versions(name string) []string { return slices.Clone(s.versions[name]) }

// Origin is the origin recorded for one (name, version) pin — Cargo's
// `source`, npm's `resolved`, a go.sum content hash — and empty when the
// ecosystem names none, or when the set does not pin that pair at all.
func (s Set) Origin(name, version string) string { return s.origins[[2]string{name, version}] }

// Provenance is where one (name, version) pin is fetched from, stated
// independently of the version, and empty when the ecosystem's identity for a
// package already fixes it (a Go module path) or the set does not pin that
// pair at all.
func (s Set) Provenance(name, version string) string {
	return s.provenance[[2]string{name, version}]
}

// Extract is the dependency set a manifest's content states.
//
// A manifest with no reader is an error rather than an empty set, and so is one
// whose content does not parse. Both are states in which lydite does not know
// what the change did to the dependencies, and an empty set is the claim that
// it knows the change did nothing.
//
// source labels the content for the error message — which manifest, and which
// side of the comparison — because a caller holds two of these at once and an
// error naming neither is one nobody can act on.
func Extract(m Manifest, content []byte, source string) (Set, error) {
	switch m {
	case ManifestGoMod:
		return NewSet(golang.GoModDependencies(content)), nil
	case ManifestGoSum:
		versions, origins, err := golang.GoSumDependencies(content)
		if err != nil {
			return Set{}, fmt.Errorf("%s: %w", source, err)
		}
		return NewSetWithOrigins(versions, origins), nil
	case ManifestCargoLock:
		return withProvenance(source)(rust.LockDependencies(content))
	case ManifestNPMLock:
		return withProvenance(source)(typescript.LockDependencies(content))
	case ManifestYarnLock:
		return withProvenance(source)(typescript.YarnLockDependencies(content))
	case ManifestPnpmLock:
		return withProvenance(source)(typescript.PnpmLockDependencies(content))
	case ManifestRequirements:
		return withOrigins(source)(python.RequirementsDependencies(content))
	case ManifestPoetryLock:
		return withProvenance(source)(python.PoetryLockDependencies(content))
	case ManifestUvLock:
		return withProvenance(source)(python.UvLockDependencies(content))
	case ManifestPipfileLock:
		return withProvenance(source)(python.PipfileLockDependencies(content))
	case ManifestGradleLock, ManifestGradleBuildscriptLock, ManifestGradleSettingsLock:
		return gradleSet(m, content, source)
	case ManifestActions:
		refs, err := parseActions(content)
		if err != nil {
			return Set{}, fmt.Errorf("%s: %w", source, err)
		}
		return actionSet(refs), nil
	}
	if m == ManifestNone {
		return Set{}, fmt.Errorf("%s: names no dependency manifest", source)
	}
	if m.Declares() {
		return Set{}, fmt.Errorf("%s: %s declares requirements, not pins, and is compared by CompareDeclared", source, m)
	}
	return Set{}, fmt.Errorf("%s: no dependency reader for %s", source, m)
}

// gradleSet is every pin of a Gradle lockfile, in every configuration, marking
// the pins in no checked configuration.
func gradleSet(m Manifest, content []byte, source string) (Set, error) {
	lock, err := gradle.Parse(string(m), content)
	if err != nil {
		return Set{}, fmt.Errorf("%s: %w", source, err)
	}
	versions := map[string][]string{}
	unchecked := map[[2]string]bool{}
	for _, p := range lock.Pins {
		versions[p.Module] = append(versions[p.Module], p.Version)
		if !lock.CheckedPin(p) {
			unchecked[[2]string{p.Module, p.Version}] = true
		}
	}
	s := NewSet(versions)
	s.maven, s.unchecked = true, unchecked
	return s, nil
}

// withOrigins builds the set a reader returning origins answered, labelling
// its error with source.
func withOrigins(source string) func(map[string][]string, map[[2]string]string, error) (Set, error) {
	return func(versions map[string][]string, origins map[[2]string]string, err error) (Set, error) {
		if err != nil {
			return Set{}, fmt.Errorf("%s: %w", source, err)
		}
		return NewSetWithOrigins(versions, origins), nil
	}
}

// withProvenance builds the set a reader returning origins and provenance
// answered, labelling its error with source.
func withProvenance(source string) func(map[string][]string, map[[2]string]string, map[[2]string]string, error) (Set, error) {
	return func(versions map[string][]string, origins, provenance map[[2]string]string, err error) (Set, error) {
		if err != nil {
			return Set{}, fmt.Errorf("%s: %w", source, err)
		}
		return NewSetWithProvenance(versions, origins, provenance), nil
	}
}
