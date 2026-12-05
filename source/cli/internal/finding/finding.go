// Package finding is the located claims lydite's gates make about the code,
// as data rather than as the prose a row renders.
//
// A finding is a located claim about the code that one edit clears. That
// definition is what decides who may emit one. The CRAP gate names a function,
// mutation names a survivor, patch coverage names a run of untested new lines
// and a scanner names its rule's site; each is one thing an author fixes. Per
// line is not a finding — a three-hundred-line untested addition is not three
// hundred claims, there is no per-line action, and neighbouring lines have no
// identity to tell them apart. Nor is an orphaned file, whose one edit is to
// the component declaration rather than to the file a reader would be pointed
// at.
//
// The Finding type itself is declared in internal/contract; this package holds
// the logic that works over it and none of any gate's, so the report
// document and every producer can both import it.
package finding

import (
	"strings"

	"lydite/lydite/internal/contract"
)

// Normalise reduces source text to what identifies it, so that reindenting a
// line or wrapping it differently does not re-identify the claim on it.
func Normalise(s string) string { return strings.Join(strings.Fields(s), " ") }

// Number assigns each finding its Ordinal, by counting how many findings with
// the same Path and Site came before it.
//
// It takes the whole set at once because an ordinal is a fact about a
// finding's neighbours rather than about the finding, so a gate emitting them
// one at a time cannot know it. The order given is the order counted, so a
// producer hands them over in source order and two runs over one tree agree.
func Number(findings []contract.Finding) {
	seen := map[[2]string]int{}
	for i := range findings {
		key := [2]string{findings[i].Path, findings[i].Site}
		findings[i].Ordinal = seen[key]
		seen[key]++
	}
}

// Anchored raises each finding's Anchor to what the lines a change touched
// allow. A producer that holds no such map leaves every claim at
// AnchorNowhere, which is the safe default rather than an omission.
//
// The map is the one every gate already holds, and its lines are the change's
// added lines with no context around them. That matters in one direction only:
// a set narrower than what a hosting platform will accept costs a finding its
// precise anchor and never costs the run an anchor the platform refuses.
func Anchored(findings []contract.Finding, changed map[string][]int) {
	for i := range findings {
		reach := contract.AnchorNowhere
		// A claim with no line locates nothing, whatever the change touched.
		// A dependency advisory whose manifest line could not be found carries
		// line zero deliberately — the lookup refuses to guess rather than
		// point at code the author cannot act on — and promoting it to a file
		// anchor because the change edited that manifest puts it on the review
		// surface as a thread reading `go.mod:0`, which is the invented
		// reference the refusal exists to avoid.
		if lines, ok := changed[findings[i].Path]; ok && findings[i].Line > 0 {
			reach = contract.AnchorFile
			for _, line := range lines {
				if line >= findings[i].Line && line <= max(findings[i].Line, findings[i].EndLine) {
					reach = contract.AnchorLine
					break
				}
			}
		}
		findings[i].Anchor = byReach[max(reach.Reach(), findings[i].Anchor.Reach())]
	}
}

// byReach orders the anchors, so a second pass over a map that does not cover
// a claim cannot quietly take back an anchor an earlier one established.
// Raising and never lowering is what makes the call safe to repeat, and a
// producer that anchors against the wrong map is a bug that shows up as a claim
// in the standing comment rather than as one silently mislocated.
//
// The rule is a max over that order rather than a comparison, so there is no
// boundary to shift: two passes agreeing on how far a claim reaches take the
// same path as one that reaches further.
var byReach = [...]contract.Anchor{contract.AnchorNowhere, contract.AnchorFile, contract.AnchorLine}

// Set collects findings under their fingerprints, keeping the first of each.
//
// Two claims with one fingerprint are one claim. A document holding both puts
// the same sentence twice in front of a reader and, once the claims become
// threads, two threads on one line that neither a delta nor a person can tell
// apart. Only a repeat collapses: Number gives two genuinely distinct claims
// alike in gate, component, path and site the ordinals 0 and 1, so they hash
// differently and both survive.
//
// A set rather than a function over one slice, because the duplicate is
// almost never inside a producer's batch: it is a component measured by two
// shards, a re-run job, or a report directory holding several documents, so a
// copy is a duplicate only against everything collected before it.
//
// The zero Set is ready to use.
type Set struct {
	seen map[string]bool
	kept []contract.Finding
}

// Add collects each finding whose fingerprint is new, and names the rest.
func (s *Set) Add(findings ...contract.Finding) (dropped []string) {
	for _, f := range findings {
		fp := f.Fingerprint()
		if s.seen[fp] {
			dropped = append(dropped, fp)
			continue
		}
		if s.seen == nil {
			s.seen = map[string]bool{}
		}
		s.seen[fp] = true
		s.kept = append(s.kept, f)
	}
	return dropped
}

// Findings returns what has been collected, in the order it arrived.
func (s *Set) Findings() []contract.Finding { return s.kept }

// Dedup keeps the first finding under each fingerprint and names the rest.
// It is Set for a caller that holds the whole set already.
func Dedup(findings []contract.Finding) (kept []contract.Finding, dropped []string) {
	var s Set
	dropped = s.Add(findings...)
	return s.Findings(), dropped
}
