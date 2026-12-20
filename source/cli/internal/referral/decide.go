package referral

import (
	"fmt"
	"hash/fnv"
	"sort"
	"strings"
)

// Evidence is what a caller measured, outside this package, for an
// exemption's conditions to be tested against.
//
// It carries verdicts and never the material they were reached from. This
// package runs no git, reads no report document and loads no component
// declaration; the caller does that and hands back the answer, the same
// separation an API break already has, where internal/app builds both surfaces
// and referral is given only the Disqualification. A condition evaluated in
// here would make an exemption's meaning depend on what this package could
// reach at the moment it ran.
//
// Its zero value is what a caller that measured nothing passes, and every
// condition fails against it — the direction that refers.
type Evidence struct {
	// PatchAndMinor reports whether a versions: patch-and-minor exemption's
	// condition holds: every version pair in every dependency manifest the
	// change touches moved by a patch or a minor, and the licence and SCA
	// rows for every component ran and passed.
	PatchAndMinor bool
	// UsesOnly names the files, from the repository root, whose every
	// changed line lydite measured as a `uses:` reference moving to a
	// verified patch or minor version (see reviewdecision.ManifestDelta). A
	// workflow named here does not trip the CI-workflow veto: the change to
	// it is a version bump of the same actions, which the dependency
	// comparison has already read, not an edit to what CI runs. It removes
	// that one disqualification and nothing else — the path still has to be
	// covered by an exemption for the change to clear.
	//
	// nil is what a caller that measured nothing passes, and every workflow
	// edit is then vetoed.
	UsesOnly map[string]bool
}

// Decision is the outcome of evaluating one change against the exemption
// set.
type Decision struct {
	// Referred is the verdict. False means the change may merge unattended.
	Referred bool
	// Exemption names the entry that covered the change, empty when none
	// did. It is reported even on a referral, because "matched, then vetoed"
	// and "matched nothing" are different things to fix.
	Exemption string
	// Uncovered lists the changed paths no single exemption covered. Empty
	// when an exemption matched, or when the change touched nothing.
	Uncovered []string
	// Unsatisfied names the exemptions that covered every changed path and
	// whose condition the change did not meet. "nothing declares this shape"
	// and "the shape is declared, conditionally, and the condition did not
	// hold" are different things to act on, and a referral that named only
	// the first would send the reader looking for a declaration already in
	// the file.
	Unsatisfied []string
	// Disqualifications are the vetoes the change tripped.
	Disqualifications []Disqualification
	// Empty is true when the change touches no paths at all.
	Empty bool
	// Bundled is the paths a change touches alongside the exemptions file,
	// empty when it does not touch it or touches nothing else. It is the
	// only thing this package reports that is the author's to clear.
	Bundled []string
}

// Decide evaluates a change against an exemptions file.
//
// It is fail-closed: no exemption matching means refer, so an empty file —
// the day-one state — refers everything. That is the correct starting point
// rather than a transitional one. Each exemption added afterwards is an
// explicit, versioned statement of what may merge unread, which is the
// artefact worth having.
//
// Matching is against a single exemption. A change every one of whose paths
// is covered, but only by two different exemptions between them, is referred:
// the union of two declared shapes is a third shape nobody declared. See the
// Exemption doc comment.
//
// ev carries the conditions a caller measured outside this package. An
// exemption declaring none ignores it entirely, so the zero Evidence is the
// correct argument from a caller that measured nothing.
func Decide(ch Change, file File, ev Evidence) Decision {
	d := Decision{
		Disqualifications: yieldWorkflowVeto(Disqualifications(ch, file.Disqualifiers), ev.UsesOnly),
		Bundled:           bundledWithExemptions(ch.Paths),
	}

	// A change that touches nothing cannot be dangerous, and there is
	// nothing for a human to read. Every exemption would cover it
	// vacuously, so leaving it to the loop below would make the verdict
	// depend on whether the file happens to be empty — a pass on a repo with
	// one exemption, a referral on a repo with none, for the same absence of
	// a change.
	if len(ch.Paths) == 0 {
		d.Empty = true
		return d
	}

	for _, e := range file.Exemptions {
		if !e.Covers(ch.Paths) {
			continue
		}
		// The condition is asked after the cover, and of that exemption
		// alone: a condition consulted first, across the whole file, would
		// let one exemption's paths be cleared by another's condition.
		if !e.satisfied(ev) {
			d.Unsatisfied = append(d.Unsatisfied, e.Name)
			continue
		}
		d.Exemption = e.Name
		break
	}
	if d.Exemption == "" {
		d.Uncovered = Uncovered(ch.Paths, file.Exemptions)
		d.Referred = true
		return d
	}
	d.Referred = len(d.Disqualifications) > 0
	return d
}

// yieldWorkflowVeto drops the CI-workflow veto of every workflow whose change
// was measured as a `uses:` bump alone, and keeps every other disqualification,
// that file's own included.
func yieldWorkflowVeto(dqs []Disqualification, usesOnly map[string]bool) []Disqualification {
	out := dqs[:0:0]
	for _, dq := range dqs {
		if dq.Kind == disqualificationWorkflowEdited && usesOnly[dq.Path] {
			continue
		}
		out = append(out, dq)
	}
	return out
}

// bundledWithExemptions returns the paths a change touches besides the
// exemption set itself.
//
// A pull request that edits the exemptions file must edit nothing else, and
// unlike everything else here that is a gate rather than a referral: the
// author clears it by splitting the change in two, which is work they can
// do and work worth doing.
//
// Two properties already protect this file — the gate reads the merge-base's
// copy, so a change gets no benefit from its own widening, and touching it
// is a disqualifier, so such a change is always referred. Neither closes the
// realistic attack, which is not a forged exemption but an unremarkable one
// riding along: a small widening bundled into a large change that a reviewer
// approves for its other contents. The widening is permanent and every later
// change of that shape is exempt, and nobody read it. Prominence was the
// alternative and it relies on careful reading, which is the thing this
// whole design assumes will not happen.
//
// What isolation buys is that `git log` on the exemptions file becomes the
// complete, reviewable record of every widening — the audit artefact the
// allowlist model exists to produce.
//
// config.FileName deliberately carries no such requirement: report paths change
// alongside code for honest reasons, and a rule that fires on ordinary work
// is one that gets relaxed later.
func bundledWithExemptions(paths []string) []string {
	touchesExemptions := false
	var others []string
	for _, p := range paths {
		if IsExemptionsPath(p) {
			touchesExemptions = true
			continue
		}
		others = append(others, p)
	}
	if !touchesExemptions {
		return nil
	}
	return others
}

// Uncovered reports the paths that no exemption covered, so a referral can
// name what stood in the way rather than only that something did.
//
// A path is listed when *no* exemption matches it. That is a weaker test than
// the all-or-nothing rule Decide applies, and deliberately so: it answers
// "which paths would I have to declare?" rather than restating the verdict.
// A change whose paths are each covered by some exemption, but by no single
// one, therefore lists nothing here — and the report says so in those words
// rather than showing an empty list.
//
// It takes a path list rather than a Change so that a caller holding only
// names can ask it — `/lydite exempt` derives a proposal's paths from the
// forge's own list of what the pull request touched, and never from a diff.
func Uncovered(paths []string, exemptions []Exemption) []string {
	var out []string
	for _, p := range paths {
		matched := false
		for _, e := range exemptions {
			if e.Covers([]string{p}) {
				matched = true
				break
			}
		}
		if !matched {
			out = append(out, p)
		}
	}
	return out
}

// Fingerprint hashes the reasons Decide referred on: the uncovered paths and
// the disqualifications, together. Neither is sorted on the way out of
// Decide — Uncovered walks ch.Paths and Disqualifications walks the diff's
// own order — so both are sorted here before hashing, making the result
// independent of the order either slice arrived in.
//
// A disqualification's identity for this purpose is Kind and Path, matching
// disqualify.go's own doc comment; Evidence is the text of what was found,
// not part of what a disqualification is.
//
// Uncovered alone would read "fully exempt" and "referred purely by a
// disqualifier" as the same fingerprint, since the latter also leaves
// Uncovered empty — see docs/adr/0053. Hashing both closes that.
//
// The hash is short and not cryptographically sensitive: it exists to detect
// that the same reasons recomputed on a different tree, not to resist a
// deliberate collision.
func Fingerprint(uncovered []string, disqualifications []Disqualification) string {
	paths := append([]string(nil), uncovered...)
	sort.Strings(paths)

	keys := make([]string, len(disqualifications))
	for i, d := range disqualifications {
		keys[i] = d.Kind + "\x00" + d.Path
	}
	sort.Strings(keys)

	h := fnv.New64a()
	_, _ = h.Write([]byte(strings.Join(paths, "\x1f")))
	_, _ = h.Write([]byte{0x1e})
	_, _ = h.Write([]byte(strings.Join(keys, "\x1f")))

	return fmt.Sprintf("%016x", h.Sum64())
}
