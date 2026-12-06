package contract

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
)

// Anchor is how precisely a finding can be attached to a change.
//
// It is decided where the finding is produced, from the changed-line map the
// gate already holds, and never by whatever posts it. The renderer of the
// standing comment is pure — no network, no git — so a question it cannot ask
// has to be answered before it reads the document.
type Anchor string

const (
	// AnchorNowhere is a claim that reaches the change at neither a line nor a
	// file: one in a file the change never touched, and equally one made by a
	// run that knew of no change at all — a scan over a whole repository
	// rather than over a diff. The two are one answer because nothing acts on
	// them differently; both belong in the standing comment.
	//
	// It is the zero value on purpose. A claim defaults to unanchorable and a
	// producer that can prove otherwise says so, which fails towards the
	// standing comment: a claim listed there when it could have had a line is
	// a lost precision, while one offered to a platform that then refuses it
	// is a surface that lost the claim entirely.
	AnchorNowhere Anchor = ""
	// AnchorLine is a finding on a line the change touched.
	AnchorLine Anchor = "line"
	// AnchorFile is a finding in a file the change touched, on a line it did
	// not. A hosting platform that anchors to a diff cannot reach the line,
	// and pointing at a nearby one that the change did happen to touch would
	// be the surface lying about where the problem is.
	//
	// The CRAP gate produces claims below this on purpose: a function crosses
	// the threshold because a call site grew or its test was deleted, which is
	// the blind spot the gate exists to cover, and neither edit is in the
	// function.
	AnchorFile Anchor = "file"
)

// Anchors is every anchor, from the least reach to the most. AnchorNowhere is
// among them because it is a value a reader decodes, although a field holding
// it is omitted on the wire.
var Anchors = []Anchor{AnchorNowhere, AnchorFile, AnchorLine}

// JSONSchemaEnum is the closed set the schema allows an anchor to hold.
func (Anchor) JSONSchemaEnum() []Anchor { return Anchors }

// Version prefixes every fingerprint.
//
// Changing how a fingerprint is derived orphans everything anchored to the old
// one, so the version is what makes such a change visible instead of silent: a
// reader keeps understanding every version ever emitted while a writer emits
// only the current one, which is what lets old anchors be recognised as stale
// rather than mistaken for a different finding.
const Version = "v1"

// Finding is one located claim.
//
// Every field a consumer needs is on the finding itself rather than recovered
// from the row that reported it. A row's label is prose — `gosec(cli)` — and
// parsing a component back out of it is the text-scraping this whole channel
// exists to remove.
type Finding struct {
	// Gate is what made the claim: a scanner's name, or `crap`, `mutation`,
	// `patch`.
	Gate string `json:"gate"`
	// Component is the declared component the claim is about, by name. Names
	// are unique by construction and directories are not. It is empty for a
	// check that is root-scoped rather than per component.
	Component string `json:"component,omitempty"`
	// Path is the file, relative to the scan root.
	Path string `json:"path"`
	// Line is where the claim starts, and EndLine where it ends. EndLine is
	// zero for a claim about a single line. They locate the finding for a
	// reader and take no part in its identity.
	Line    int `json:"line"`
	EndLine int `json:"end_line,omitempty"`
	// Rule is the identifier the tool gave, and is the one thing every
	// scanner agrees to report. Empty for a gate that has no rules.
	Rule string `json:"rule,omitempty"`
	// Severity is the tool's own word for it, carried unchanged. Normalising
	// five vocabularies into one is a decision of its own, and inventing a
	// scale here would put lydite's guess where a tool's statement was.
	Severity string `json:"severity,omitempty"`
	// Message is the one-line claim.
	Message string `json:"message"`
	// Fix is a sentence lydite wrote advising how to clear the claim. It holds
	// no source text, so it is safe wherever a Message is published, and it
	// takes no part in the fingerprint: rewording advice is not finding
	// something new.
	Fix string `json:"fix,omitempty"`
	// Detail is the tool's extended text — a call stack, a code excerpt, the
	// lines a rule matched. It is what a reader needs and what no summary
	// line has room for.
	Detail []string `json:"detail,omitempty"`
	// Site is what identifies this claim independently of where it sits in
	// the file, and each gate supplies its own: a rule id with the flagged
	// source text, a function's name with its receiver, an operator with the
	// text it replaced. It is the whole of what makes a fingerprint survive
	// an edit above it.
	//
	// Site and Ordinal travel in the document although Fingerprint is derived
	// from them and could replace both, because a fingerprint nobody can check
	// is a hash somebody has to trust. Carrying the ingredients is what lets a
	// reader see why two claims are the same one, or why they are not.
	Site string `json:"site"`
	// Ordinal separates claims whose Site is identical within one file, by
	// source order. Two identical comparisons on two lines produce two
	// mutants alike in everything a line number is excluded from, and without
	// this they are one finding reported once.
	Ordinal int `json:"ordinal"`
	// Row is the label of the report row that made this claim, written by the
	// producer that already holds both. It is the one link back, and it is a
	// label rather than a nesting: a finding still carries its own gate and
	// component, so nothing has to parse `gosec(cli)` back apart to know what
	// this is about.
	//
	// What reads it is the standing comment, which renders a failing row's
	// detail from that row's unanchored findings and counts the located ones
	// it is leaving to the review. Without it the two surfaces cannot
	// partition one row's claims between them, and the comment would repeat
	// what a thread already says on the line.
	//
	// It takes no part in the fingerprint. A row's label carries a component
	// and a gate that are already ingredients, and relabelling a row is not
	// finding something new.
	Row string `json:"row,omitempty"`
	// Anchor is how precisely this can be attached to the change.
	Anchor Anchor `json:"anchor,omitempty"`
}

// Fingerprint identifies the claim across runs.
//
// It is derived on demand and is not a field of the document. A stored
// fingerprint beside the ingredients it comes from is two statements of one
// fact, and the day they disagree the stored one wins while being wrong.
//
// It is derived here rather than by each gate so there is one implementation
// of it, for the reason there is one path matcher and one port-conflict
// predicate: a second copy agrees until one of them learns something, and the
// disagreement shows up as a duplicate anchor beside the original rather than
// as a failing test.
//
// A line number is deliberately not an ingredient. An edit anywhere above a
// finding moves its line while changing nothing about the claim, so a
// line-keyed identity reports the same finding as a new one on every push.
//
// Neither is Message nor Severity: a tool that rewords its own diagnostic, or
// reclassifies it, has not found something different. Path is an ingredient,
// so moving a file re-identifies everything in it — which is the right way
// round, because the alternative is two functions of one name in one component
// sharing an identity, and a claim attached to the wrong code is worse than
// one attached afresh.
func (f Finding) Fingerprint() string {
	h := sha256.New()
	for _, part := range []string{
		f.Gate,
		f.Component,
		f.Path,
		f.Site,
		strconv.Itoa(f.Ordinal),
	} {
		// A separator that cannot occur in any ingredient, so `ab` beside `c`
		// and `a` beside `bc` cannot hash alike.
		_, _ = h.Write([]byte(part))
		_, _ = h.Write([]byte{0})
	}
	return Version + ":" + hex.EncodeToString(h.Sum(nil))[:16]
}

// Reach is how far this anchor gets, as an index into an ordering of the anchors.
func (a Anchor) Reach() int {
	switch a {
	case AnchorLine:
		return 2
	case AnchorFile:
		return 1
	default:
		return 0
	}
}

// Crash is a gate that did not finish a trustworthy scan of one component, or
// of the whole repository for a root-scoped gate.
//
// It travels beside the findings because it is what makes them readable. A
// gate reports no claim at all for code it never got to — a package that would
// not compile, a report that would not parse — so the claims a crashed gate did
// make are not the whole answer, and the claims it did not make say nothing
// about what is there. A consumer diffing one run's claims against another's
// must leave a crashed bucket alone, or it records every finding it held there
// as cleared and then as new again on the next clean run.
//
// Gate and Component are the same two fields a Finding is bucketed by, and are
// structured for the reason a Finding's are: a row's label is prose, and
// `gosec(cli)` parsed back into a gate and a component is the text-scraping
// this channel exists to remove.
type Crash struct {
	// Gate is the gate that crashed, by the same name its findings carry.
	Gate string `json:"gate"`
	// Component is the declared component it crashed scanning, and empty for
	// a root-scoped gate, exactly as a root-scoped Finding's is.
	Component string `json:"component,omitempty"`
}
