package depdelta

import (
	"fmt"
	"slices"
)

// Change is one package present at both sides of a comparison, pinned at a
// different version, a different origin or provenance, or any of them.
type Change struct {
	// Name is the package, as its own ecosystem spells it.
	Name string
	// Base is every version the merge-base pinned it at, sorted.
	Base []string
	// Head is every version HEAD pins it at, sorted.
	Head []string
	// BaseOrigin and HeadOrigin are the origin recorded for Base[0] and
	// Head[0] — Cargo's `source`, npm's `resolved`, a go.sum content hash —
	// populated only when there is exactly one pin on each side, since an
	// origin belongs to one (name, version) pair and not to a package pinned
	// at several. Empty when the ecosystem names no origin at all.
	BaseOrigin string
	HeadOrigin string
	// BaseProvenance and HeadProvenance are where Base[0] and Head[0] are
	// fetched from, stated so that an ordinary bump leaves it alone — a
	// registry or index, a git remote without its commit, a tarball's scheme
	// and host — populated under the same one-pin-each-side rule as the
	// origins. Empty when the ecosystem's own identity for a package already
	// fixes where it comes from.
	BaseProvenance string
	HeadProvenance string
	// Maven marks versions that are Maven's, comparable only when both are
	// plain semver: a qualifier or a fourth position orders by Maven's own
	// rules.
	Maven bool
	// Unchecked marks a move to Head[0] that no advisory check reads,
	// populated only when there is exactly one pin at HEAD.
	Unchecked bool
	// Requirements is every requirement HEAD declares for the package where
	// it moved, populated only by CompareDeclared. A lockfile resolves the
	// move only when every version it pins the package at is one each of them
	// admits.
	Requirements []Requirement
}

// Delta is what a change did to one manifest's dependencies.
type Delta struct {
	// Added is every package at HEAD that the merge-base did not pin,
	// sorted. No distinction is drawn between a direct and a transitive
	// dependency: new code entering the tree arrives mostly transitively, and
	// a count of direct additions only misses it.
	Added []string
	// Removed is every package the merge-base pinned that HEAD does not,
	// sorted. It is reported and never gated on: a removal is the opposite of
	// new untrusted code arriving.
	Removed []string
	// Changed is every package both sides pin, at versions that differ, or at
	// a version both sides share whose origin or provenance differs.
	Changed []Change
}

// Compare is what moved between two sides of one manifest.
//
// A package is added when its *name* is absent at the base, so a version move
// on a name already there is never an addition — that is the version
// classification's business and not this distinction's.
func Compare(base, head Set) Delta {
	d := Delta{}
	for _, name := range head.Names() {
		if !base.Has(name) {
			d.Added = append(d.Added, name)
			continue
		}
		b, h := base.Versions(name), head.Versions(name)
		var bo, ho, bp, hp string
		var unchecked bool
		if len(b) == 1 {
			bo, bp = base.Origin(name, b[0]), base.Provenance(name, b[0])
		}
		if len(h) == 1 {
			ho, hp = head.Origin(name, h[0]), head.Provenance(name, h[0])
			unchecked = head.unchecked[[2]string{name, h[0]}]
		}
		// A pin keeping its name AND its version while its origin or its
		// provenance moves is a change this comparison has to see, even though
		// the version lists alone read as identical: a package wearing the same
		// label can still be a different install of it. Every version both
		// sides pin is compared, so a name pinned at several versions cannot
		// carry such a move past the comparison on one of them.
		if !slices.Equal(b, h) || sameVersionMoved(base, head, name, b, h) {
			d.Changed = append(d.Changed, Change{
				Name: name, Base: b, Head: h,
				BaseOrigin: bo, HeadOrigin: ho,
				BaseProvenance: bp, HeadProvenance: hp,
				Maven: head.maven, Unchecked: unchecked,
			})
		}
	}
	for _, name := range base.Names() {
		if !head.Has(name) {
			d.Removed = append(d.Removed, name)
		}
	}
	return d
}

// sameVersionMoved reports whether any version both sides pin a name at has a
// different origin or provenance at HEAD than at the merge-base.
func sameVersionMoved(base, head Set, name string, b, h []string) bool {
	for _, v := range b {
		if !slices.Contains(h, v) {
			continue
		}
		if base.Origin(name, v) != head.Origin(name, v) || base.Provenance(name, v) != head.Provenance(name, v) {
			return true
		}
	}
	return false
}

// PatchOrMinorEligible reports whether this package's move is the routine
// maintenance a `versions: patch-and-minor` exemption may cover.
//
// A package pinned at more than one version on either side is not eligible.
// Which of two pins moved to which is not something the manifest's text says,
// so there is no pair to classify, and picking one would be measuring a
// distance nobody stated.
//
// A pin whose provenance changed is not eligible, whether or not its version
// moved. Provenance is where the package is fetched from — a registry, an
// index, a git remote — and an ordinary bump leaves it alone, so a patch bump
// that also moves the package to another index or remote is new untrusted
// code entering the tree, wearing version arithmetic that makes the diff read
// as boring.
//
// A pin keeping its version while its origin changed is not eligible either:
// a package whose name and version are identical at both sides but whose
// `source` or `resolved` names different bytes is not the routine maintenance
// the condition exists to wave through. Across a version move the origin is
// not compared — it names the bytes for one version (npm's `resolved`, a
// go.sum hash), so an ordinary bump changes it as a matter of course, and the
// provenance is what carries where those bytes come from.
func (c Change) PatchOrMinorEligible() bool {
	return c.Ineligible() == ""
}

// Ineligible is why this package's move is not eligible, naming the package,
// and empty when it is.
func (c Change) Ineligible() string {
	if len(c.Base) != 1 || len(c.Head) != 1 {
		return c.Name + " is pinned at more than one version"
	}
	pair := fmt.Sprintf("%s %s to %s", c.Name, c.Base[0], c.Head[0])
	if c.BaseProvenance != c.HeadProvenance {
		return pair + " is fetched from a different place"
	}
	if c.Base[0] == c.Head[0] && c.BaseOrigin != c.HeadOrigin {
		return fmt.Sprintf("%s %s names different content under the same version", c.Name, c.Base[0])
	}
	if c.Unchecked {
		return pair + " is in no configuration an advisory check reads"
	}
	if c.Maven && (!plainSemver.MatchString(c.Base[0]) || !plainSemver.MatchString(c.Head[0])) {
		return pair + " is not a pair of plain semver versions"
	}
	if reason := ineligible(c.Base[0], c.Head[0]); reason != "" {
		return pair + " " + reason
	}
	return ""
}

// PatchOrMinorEligible reports whether every version pair in the delta is
// eligible. A delta that changed no version is eligible, being a delta with
// nothing to disqualify it.
//
// Additions take no part in this. A change that adds a package is disqualified
// before any exemption is consulted, so folding the addition in here would
// state the same veto twice and in the weaker place.
//
// It is every pair and not most of them: a change patching one dependency and
// majoring another is not boring as a whole, and the major bump is not made
// boring by the patch sitting beside it in the same lockfile.
func (d Delta) PatchOrMinorEligible() bool {
	for _, c := range d.Changed {
		if !c.PatchOrMinorEligible() {
			return false
		}
	}
	return true
}
