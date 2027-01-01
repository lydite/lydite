// Package kotlin checks a Kotlin component's locked dependencies against the
// OSV advisory database. It reads Gradle's lockfiles and queries the OSV API
// itself: no scanner is installed and Gradle is not run.
package kotlin

import (
	"context"
	"fmt"
	"net/http/httptrace"
	"slices"
	"strings"
	"time"

	"lydite/lydite/internal/config"
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/finding"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/gradle"
)

// GateOSV is the advisory check's name, on its row and on each finding.
const GateOSV = "osv"

// DefaultBaseURL is the public OSV API.
const DefaultBaseURL = "https://api.osv.dev"

const (
	scopeNote  = "checked the compile and runtime classpaths Gradle lockfiles pin"
	linterNote = "no linter or SAST check covers Kotlin"
	sentNote   = "sent the names and versions of the checked dependencies to api.osv.dev"
)

// OSVBudget is the time every OSV request of the checks sharing one Budget gets,
// together. Each request is bounded on its own, but the advisories are read one
// after another, and a scan checks one component after another, so a slow OSV
// would otherwise hold a scan past its job's timeout and lose the whole report.
// A var so a test can shrink it.
var OSVBudget = 5 * time.Minute

// Budget is what remains of one OSVBudget. Only time spent on OSV comes out of
// it. It is for checks run one at a time.
type Budget struct{ left time.Duration }

// NewBudget is a whole OSVBudget, none of it spent.
func NewBudget() *Budget { return &Budget{left: OSVBudget} }

// FindingGates is the gates Kotlin's checks report their findings under.
func FindingGates() []string { return []string{GateOSV} }

// Advisories checks every dependency the lockfiles of the component at dir pin
// in a compile or runtime classpath against the OSV API at baseURL.
//
// The result fails on any advisory that is neither withdrawn nor in ignore. It
// is unmeasured when a module has no lock state, and crashed when OSV's answer
// is missing or incomplete, which includes budget running out. Its notes say when the dependencies were sent,
// whether or not an answer came back. baseURL is not a repository's to choose: a
// server it named could answer that nothing is vulnerable.
func Advisories(ctx context.Context, budget *Budget, baseURL, dir string, ignore []config.IgnoredAdvisory) executil.Result {
	return check(ctx, budget, newClient(baseURL), dir, ignore)
}

func check(ctx context.Context, budget *Budget, osv client, dir string, ignore []config.IgnoredAdvisory) executil.Result {
	r := executil.Result{Name: GateOSV, Notes: []string{scopeNote, linterNote}}
	found, err := modules(ctx, dir)
	if err != nil {
		return crashed(r, err)
	}
	r.Unmeasured = gap(found)
	if !slices.ContainsFunc(found, func(m module) bool { return m.lock.Locks() }) {
		return r
	}

	// A connection is what a request is sent on: with none, as when the name does
	// not resolve, nothing leaves the machine.
	sent := false
	bounded, cancel := context.WithTimeout(ctx, budget.left)
	defer cancel()
	start := time.Now()
	defer func() { budget.left -= time.Since(start) }()
	// failed names the budget in the error of a request it cut short.
	failed := func(err error) executil.Result {
		if bounded.Err() != nil && ctx.Err() == nil {
			err = fmt.Errorf("the OSV time budget of %v was spent: %w", OSVBudget, err)
		}
		return crashed(r, err)
	}
	traced := httptrace.WithClientTrace(bounded, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { sent = true },
	})
	ids, err := osv.query(traced, coordinates(found))
	if sent {
		r.Notes = append(r.Notes, sentNote)
	}
	if err != nil {
		return failed(err)
	}
	records := map[string]advisory{}
	for _, at := range coordinates(found) {
		for _, id := range ids[at] {
			if _, ok := records[id]; ok {
				continue
			}
			if records[id], err = osv.advisory(bounded, id); err != nil {
				return failed(err)
			}
		}
	}

	matched := make([]bool, len(ignore))
	for _, m := range found {
		for _, pin := range m.lock.Pins {
			if !m.lock.CheckedPin(pin) {
				continue
			}
			for _, id := range ids[coordinate{pin.Module, pin.Version}] {
				a := records[id]
				if a.Withdrawn != "" {
					continue
				}
				if reason, ok := accepted(a, pin.Module, ignore, matched); ok {
					note := gitdiff.Reportable(fmt.Sprintf("accepted %s in %s %s", a.ID, pin.Module, pin.Version)) +
						": " + gitdiff.Reportable(reason)
					if !slices.Contains(r.Notes, note) {
						r.Notes = append(r.Notes, note)
					}
					continue
				}
				r.Findings = append(r.Findings, claim(m.lockfile(), pin, a))
			}
		}
	}
	for i, entry := range ignore {
		if !matched[i] {
			r.Notes = append(r.Notes, gitdiff.Reportable(fmt.Sprintf(
				"kotlin.advisories.ignore entry %s for %s matched no advisory", entry.ID, entry.Package)))
		}
	}

	if len(r.Findings) > 0 {
		finding.Number(r.Findings)
		r.Err = fmt.Errorf("%d advisories against locked dependencies", len(r.Findings))
		r.Detail = detail(r.Findings) + r.Unmeasured
	}
	return r
}

// crashed is r failed by err. A gap in the lock state is stated beside it.
func crashed(r executil.Result, err error) executil.Result {
	r.Err, r.Crashed = err, true
	r.Detail = gitdiff.Reportable(err.Error())
	if r.Unmeasured != "" {
		r.Detail += "\n" + r.Unmeasured
	}
	return r
}

// gap is what the lockfiles leave unchecked, and empty when every module is
// locked. It says how to state that a directory has nothing to lock, since Gradle
// writes no lockfile for one with no classpath.
func gap(found []module) string {
	if len(found) == 0 {
		return "no Gradle module was found, so no dependency was checked"
	}
	dirs := unlocked(found)
	if len(dirs) == 0 {
		return ""
	}
	for i, d := range dirs {
		dirs[i] = gitdiff.Reportable(d)
	}
	return "not checked, for want of a " + gradle.LockfileName +
		" that locks a compile or runtime classpath (one holding `empty=compileClasspath,runtimeClasspath`" +
		" states that a directory has no dependencies of its own): " + strings.Join(dirs, ", ")
}

// coordinates is every checked pin of every module, each once.
func coordinates(found []module) []coordinate {
	var out []coordinate
	seen := map[coordinate]bool{}
	for _, m := range found {
		for _, pin := range m.lock.Pins {
			at := coordinate{pin.Module, pin.Version}
			if m.lock.CheckedPin(pin) && !seen[at] {
				seen[at] = true
				out = append(out, at)
			}
		}
	}
	return out
}

// accepted is the reason an entry accepts the advisory for module, marking
// every entry that does in matched.
func accepted(a advisory, module string, ignore []config.IgnoredAdvisory, matched []bool) (string, bool) {
	reason, ok := "", false
	for i, entry := range ignore {
		if entry.Package != module || entry.ID != a.ID && !slices.Contains(a.Aliases, entry.ID) {
			continue
		}
		matched[i] = true
		if !ok {
			reason, ok = entry.Reason, true
		}
	}
	return reason, ok
}

// claim is one advisory against one pin, located at the pin's line.
func claim(lockfile string, pin gradle.Pin, a advisory) contract.Finding {
	at := gitdiff.Reportable(pin.Module + " " + pin.Version)
	id := gitdiff.Reportable(a.ID)
	message := gitdiff.Reportable(a.Summary)
	if message == "" {
		message = id
	}
	message += " in " + at
	fix := ""
	if versions := a.fixed(pin.Module); len(versions) > 0 {
		message += " (fixed in " + gitdiff.Reportable(strings.Join(versions, ", ")) + ")"
		fix = "Upgrade " + gitdiff.Reportable(pin.Module) + " to a fixed version: " +
			gitdiff.Reportable(strings.Join(versions, " or ")) + "."
	}
	severity, _ := a.DatabaseSpecific.Severity.(string)
	return contract.Finding{
		Gate:     GateOSV,
		Path:     lockfile,
		Line:     pin.Line,
		Rule:     id,
		Severity: gitdiff.Reportable(severity),
		Message:  message,
		Detail:   []string{gitdiff.Reportable("https://osv.dev/vulnerability/" + a.ID)},
		Fix:      fix,
		// The advisory with the package it is against: one pin's line cannot
		// tell two advisories against it apart.
		Site: id + "\x1f" + at,
	}
}

// detail is the claims as the text under a failing row, one line each with the
// advisory's address beneath it.
func detail(findings []contract.Finding) string {
	var b strings.Builder
	for _, f := range findings {
		fmt.Fprintf(&b, "%s:%d  %s  %s\n", gitdiff.Reportable(f.Path), f.Line, f.Rule, f.Message)
		for _, line := range f.Detail {
			fmt.Fprintf(&b, "  %s\n", line)
		}
	}
	return b.String()
}
