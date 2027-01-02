package kotlin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http/httptrace"
	"slices"
	"strings"

	"lydite/lydite/internal/config"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/finding"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/licence"
	"lydite/lydite/internal/maven"
)

const (
	licenceSentNote = "sent the names and versions of the checked dependencies to repo1.maven.org and dl.google.com"
	commentedNote   = "licence comments, which can add terms, are not evaluated; read them in the POM of: "
	declaredKey     = "kotlin.licences.declared"
)

// LicenceSession is what the licence checks of one scan share: the Maven client,
// with its time budget and every POM it has read, and which coordinates it was
// asked for over a connection. It is for checks run one at a time.
type LicenceSession struct {
	client *maven.Client
	sent   map[coordinate]bool
}

// NewLicenceSession asks client. Its repositories are not a scanned repository's
// to choose: a server it named could answer with any licence.
func NewLicenceSession(client *maven.Client) *LicenceSession {
	return &LicenceSession{client: client, sent: map[coordinate]bool{}}
}

// stated is the licence of one coordinate, or why there is none.
type stated struct {
	// licence is an SPDX expression or licence.Unknown, and empty where failed
	// is set.
	licence string
	// unreadable is why the POM's licence could not be read, and empty when it
	// was.
	unreadable string
	// commented is whether the POM comments on a licence it names, whether or not
	// that licence could be read.
	commented bool
	// declared is the entry the licence comes from, and nil when none was used.
	declared *config.DeclaredLicence
	// failed is a fetch that got no usable answer, which decides nothing.
	failed error
}

func (s stated) dependency(at coordinate) licence.Dependency {
	return licence.Dependency{Package: at.module, Version: at.version, Licence: s.licence}
}

// licence is the licence at's POM states. Where that cannot be read, it is the
// one the first entry of declared naming the package states: an entry never
// stands in for a fetch that failed, nor replaces a licence that was read.
func (s *LicenceSession) licence(ctx context.Context, at coordinate, declared []config.DeclaredLicence) stated {
	traced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { s.sent[at] = true },
	})
	out := stated{licence: licence.Unknown}
	switch a := s.client.Licence(traced, at.module, at.version).(type) {
	case maven.Failed:
		return stated{failed: a.Err}
	case maven.Unreadable:
		out.unreadable, out.commented = a.Reason, a.Commented
	case maven.Declared:
		expression, err := a.Expression()
		if err == nil {
			return stated{licence: expression, commented: a.Commented}
		}
		out.unreadable, out.commented = err.Error(), a.Commented
	default:
		return stated{failed: fmt.Errorf("%T is no answer about a licence", a)}
	}
	for i := range declared {
		if declared[i].Package == at.module {
			out.licence, out.declared = declared[i].Licence, &declared[i]
			break
		}
	}
	return out
}

// LicenceCheck is the licence gate for the component at dir: the licence of
// every dependency its lockfiles pin in a compile or runtime classpath, tests
// included, against the same at the merge-base. See docs/adr/0038.
//
// baseOf reads the merge-base with the reader it is given, which answers the
// non-conforming set of the component at a directory of that tree.
//
// The comparison fails on a pair the change introduces, an unreadable licence
// among them. Its Reason names everything that was not decided: a fetch that
// failed, a licence unreadable at the merge-base too, a pair only a nested
// repository pins, a module with no lock state, a base that could not be read. Any of them keeps the gate from passing.
// Findings accompany a failing verdict alone. The error is a component whose
// lockfiles could not be read.
//
// Nothing is read or sent without a policy.
func (s *LicenceSession) LicenceCheck(
	ctx context.Context, dir string, declared []config.DeclaredLicence, policy licence.Policy,
	baseOf func(read func(dir string) (licence.Set, error)) licence.Base,
) (licence.Comparison, []contract.Finding, error) {
	if !policy.Configured() {
		return licence.Comparison{Verdict: licence.VerdictNotConfigured}, nil, nil
	}
	found, err := modules(ctx, dir)
	if err != nil {
		return licence.Comparison{}, nil, errors.New(gitdiff.Reportable(err.Error()))
	}

	head := map[coordinate]stated{}
	var deps []licence.Dependency
	var unreadable, failed []string
	asked := coordinates(found)
	for _, at := range asked {
		l := s.licence(ctx, at, declared)
		head[at] = l
		if l.failed != nil {
			failed = append(failed, about(at, l.failed.Error()))
			continue
		}
		deps = append(deps, l.dependency(at))
		if l.licence == licence.Unknown {
			unreadable = append(unreadable, "unreadable licence: "+about(at, l.unreadable))
		}
	}
	current := policy.Reject(deps)

	// What the base pins matters only for a package the head has a pair for, so
	// no other POM is asked for there.
	rejected := map[string]bool{}
	for _, d := range current.Dependencies() {
		rejected[d.Package] = true
	}
	baseFailed := map[string]string{}
	base := baseOf(func(dir string) (licence.Set, error) {
		found, err := modules(ctx, dir)
		if err != nil {
			return licence.Set{}, errors.New(gitdiff.Reportable(err.Error()))
		}
		var deps []licence.Dependency
		for _, at := range coordinates(found) {
			if !rejected[at.module] {
				continue
			}
			asked = append(asked, at)
			l := s.licence(ctx, at, declared)
			if l.failed != nil {
				baseFailed[at.module] = about(at, l.failed.Error())
				continue
			}
			deps = append(deps, l.dependency(at))
		}
		return policy.Reject(deps), nil
	})

	var introduced licence.Set
	var grandfathered, undecided, uncompared []string
	if base.State() == licence.Measured {
		outer := outerPairs(found, head)
		for _, d := range current.Dependencies() {
			why, unfetched := baseFailed[d.Package]
			switch {
			case base.Set().Has(d.Key()):
				if d.Licence == licence.Unknown {
					grandfathered = append(grandfathered, gitdiff.Reportable(d.Package+" "+d.Version))
				}
			case unfetched:
				undecided = append(undecided, why)
			case !outer[d.Key()]:
				uncompared = append(uncompared, about(coordinate{d.Package, d.Version}, d.Licence))
			default:
				introduced.Add(d)
			}
		}
	}

	c := licence.Comparison{
		Reason: reason(
			gap(found),
			condition("a licence could not be fetched", failed),
			condition("a licence is unreadable, as at the merge-base", grandfathered),
			condition("a licence could not be fetched at the merge-base", undecided),
			condition("a nested repository's lockfiles are not in the merge-base checkout", uncompared),
			unmeasuredBase(base),
		),
		Notes: s.notes(asked, head, declared),
	}
	c.Notes = append(c.Notes, unreadable...)
	for _, f := range failed {
		c.Notes = append(c.Notes, "not fetched: "+f)
	}
	for _, f := range undecided {
		c.Notes = append(c.Notes, "not fetched at the merge-base: "+f)
	}
	for _, u := range uncompared {
		c.Notes = append(c.Notes, "pinned only in a nested repository, so not compared: "+u)
	}
	if note := commentNote(coordinates(found), head); note != "" {
		c.Notes = append(c.Notes, note)
	}
	switch {
	case introduced.Len() > 0:
		c.Verdict, c.Pairs = licence.VerdictFail, reportable(introduced)
		return c, licenceClaims(found, head, introduced), nil
	case c.Reason != "":
		c.Verdict, c.Pairs = licence.VerdictUnmeasured, reportable(current)
	case base.State() == licence.NoBase:
		c.Verdict, c.Pairs = licence.VerdictContext, reportable(current)
	default:
		c.Verdict = licence.VerdictPass
	}
	return c, nil, nil
}

// outerPairs is every pair pinned by a module of the component's own repository.
// The merge-base checkout leaves a nested repository's directory empty, so a pair
// only a module there pins may be as old as the merge-base.
func outerPairs(found []module, head map[coordinate]stated) map[licence.Pair]bool {
	out := map[licence.Pair]bool{}
	for _, at := range coordinates(slices.DeleteFunc(slices.Clone(found), func(m module) bool { return m.nested })) {
		out[head[at].dependency(at).Key()] = true
	}
	return out
}

// notes is whether any coordinate asked for was sent, and what became of each
// declared entry.
func (s *LicenceSession) notes(asked []coordinate, head map[coordinate]stated, declared []config.DeclaredLicence) []string {
	var out []string
	if slices.ContainsFunc(asked, func(at coordinate) bool { return s.sent[at] }) {
		out = append(out, licenceSentNote)
	}
	used := map[*config.DeclaredLicence]bool{}
	for _, l := range head {
		used[l.declared] = true
	}
	for i := range declared {
		entry := gitdiff.Reportable(fmt.Sprintf("%s entry %s for %s", declaredKey, declared[i].Licence, declared[i].Package))
		if used[&declared[i]] {
			out = append(out, entry+" was used: "+gitdiff.Reportable(declared[i].Reason))
		} else {
			out = append(out, entry+" was not used")
		}
	}
	return out
}

// commentNote names every dependency whose POM comments on its licence, and is
// empty when none does. It quotes nothing of the comment: the text has no bound
// and its publisher chooses it, so a quoted part can read as the whole. Each name
// is cut on its own, so that a long one hides no other.
func commentNote(asked []coordinate, head map[coordinate]stated) string {
	var commented []string
	for _, at := range asked {
		if head[at].commented {
			commented = append(commented, gitdiff.Reportable(at.module+" "+at.version))
		}
	}
	if len(commented) == 0 {
		return ""
	}
	return commentedNote + strings.Join(commented, ", ")
}

// licenceClaims is each introduced pair as a claim in every lockfile pinning it,
// on the first line there that does.
func licenceClaims(found []module, head map[coordinate]stated, introduced licence.Set) []contract.Finding {
	var out []contract.Finding
	for _, m := range found {
		claimed := map[licence.Pair]bool{}
		for _, pin := range m.lock.Pins {
			at := coordinate{pin.Module, pin.Version}
			l := head[at]
			d := l.dependency(at)
			if !m.lock.CheckedPin(pin) || !introduced.Has(d.Key()) || claimed[d.Key()] {
				continue
			}
			claimed[d.Key()] = true
			d = reportableDependency(d)
			f := contract.Finding{
				Gate:     licence.Gate,
				Path:     m.lockfile(),
				Line:     pin.Line,
				Rule:     d.Licence,
				Severity: "licence",
				Message:  d.Package + " " + d.Version + " is " + d.Licence + ", which the licence policy does not allow",
				Site:     d.Key().Site(),
			}
			if d.Licence == licence.Unknown {
				f.Message = "the licence of " + d.Package + " " + d.Version + " could not be read: " + gitdiff.Reportable(l.unreadable)
				f.Fix = "Move " + d.Package + " to a version whose licence can be read, or state its licence under " +
					declaredKey + " in " + config.FileName + "."
			}
			out = append(out, f)
		}
	}
	finding.Number(out)
	return out
}

// about is text about one coordinate, as a report may show it.
func about(at coordinate, text string) string {
	return gitdiff.Reportable(at.module+" "+at.version) + ": " + gitdiff.Reportable(text)
}

// reportable is the set's pairs as a report may show them. The set itself is
// keyed by what the lockfile holds, which a cut name could make collide.
func reportable(set licence.Set) []licence.Dependency {
	out := set.Dependencies()
	for i := range out {
		out[i] = reportableDependency(out[i])
	}
	return out
}

func reportableDependency(d licence.Dependency) licence.Dependency {
	d.Package, d.Version = gitdiff.Reportable(d.Package), gitdiff.Reportable(d.Version)
	return d
}

// condition is what kept the gate from deciding, with the first case of it and
// how many more there are, and empty when there is none.
func condition(what string, cases []string) string {
	switch len(cases) {
	case 0:
		return ""
	case 1:
		return what + " — " + cases[0]
	}
	return fmt.Sprintf("%s — %s, and %d more", what, cases[0], len(cases)-1)
}

func unmeasuredBase(base licence.Base) string {
	if base.State() != licence.Unmeasured {
		return ""
	}
	return cmp.Or(base.Reason(), "the base licence set could not be read")
}

// reason joins the conditions that hold.
func reason(conditions ...string) string {
	return strings.Join(slices.DeleteFunc(conditions, func(c string) bool { return c == "" }), "; ")
}
