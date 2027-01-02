package reviewdecision

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/depdelta"
	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/kotlin"
	"lydite/lydite/internal/referral"
	"lydite/lydite/internal/runner"
)

// ManifestDelta is what the change did to one dependency manifest, or why that
// could not be said.
//
// The two are one type because they are one answer to one question, read by
// both the disqualifier and the version condition. A delta that was never
// built and a delta that moved nothing must never be the same value: the first
// is a manifest lydite could not read, and the second is a manifest it read.
type ManifestDelta struct {
	// Path is the manifest, from the repository root.
	Path string
	// Delta is the comparison, valid only when Unmeasured is empty.
	Delta depdelta.Delta
	// Unmeasured is what stopped the comparison, empty when it stands.
	Unmeasured string
	// UsesOnly is true exactly when the manifest is a GitHub Actions workflow
	// or action metadata file that measured, exists at both sides, and changed
	// nothing but its `uses:` references: every changed line is a `uses:`
	// line (its trailing version comment included), replaced one for one by a
	// line naming the same action under the same indentation, no action is
	// added or removed, and every moved reference resolved to a verified
	// version that moved by a patch or a minor. False for every other
	// manifest.
	UsesOnly bool
	// NotVersionOnly is why an edit to a `package.json`, `Cargo.toml` or
	// `pyproject.toml` is not provably version-only, and empty when it is and
	// for every other manifest. It fails the versions condition and nothing
	// else: it is no disqualification and no fingerprint input, so a change
	// editing one for any other reason — the package's own version, a script —
	// is referred or exempted on everything else it does, as though the
	// manifest had not been read.
	NotVersionOnly string
	// Unadvised is why no advisory check reads the pins of a Gradle lockfile
	// that moved one, and empty when a declared Kotlin component's does and
	// for every other manifest. It fails the versions condition and nothing
	// else.
	Unadvised string
}

// tagResolutionBudget bounds every tag resolution one measureDependencies call
// makes, together, and nothing else it does. Each lookup is bounded on its own,
// but the files resolve one after another, so a server that answers slowly would
// otherwise cost the per-call bound once per distinct (repository, tag) pair. The
// git reads stay outside it: a read cut short by a spent budget would be one more
// manifest unmeasured for a reason the manifest has nothing to do with. A var so
// a test can shrink it.
var tagResolutionBudget = 2 * time.Minute

// measureDependencies compares the packages every dependency manifest the
// change touches pins at the merge-base against the ones it pins at HEAD.
//
// Which paths are manifests is sniffed from the diff, never from a component
// declaration: the question is "does this change touch a manifest, and of what
// kind", which the changed paths answer completely, and reading a component's
// declared lockfile instead would miss a manifest no component declared.
//
// Measuring is separate from referring because the answer decides two things
// in two places — the disqualifier, and whether a conditional exemption's
// versions all moved a little — and one manifest read twice is two answers to
// one question.
//
// tags resolves the tag a SHA-pinned action's comment names, and is nil where
// nothing can: every such pin is then unmeasured. Once tagResolutionBudget is
// spent every later tag lookup fails, so its pin is unmeasured too; every git
// read runs under ctx alone and is never bounded by the budget.
func measureDependencies(ctx context.Context, dir, base string, paths []string, tags TagResolver) []ManifestDelta {
	tctx, cancel := context.WithTimeout(ctx, tagResolutionBudget)
	defer cancel()
	resolve := tagResolver(tctx, tags)
	var out []ManifestDelta
	var declaring []int
	seen := map[string]bool{}
	for _, p := range paths {
		m := depdelta.Detect(p)
		// Both sides of a rename are changed paths, and a manifest renamed
		// onto itself would otherwise be compared and reported twice.
		if m == depdelta.ManifestNone || seen[p] {
			continue
		}
		seen[p] = true

		if m == depdelta.ManifestActions {
			out = append(out, measureActions(ctx, dir, base, p, resolve))
			continue
		}
		// A declaring manifest is measured once every lockfile is, since its
		// moves are checked against what those lockfiles measured.
		if m.Declares() {
			declaring = append(declaring, len(out))
			out = append(out, ManifestDelta{Path: p})
			continue
		}
		baseSet, err := dependenciesAt(ctx, dir, base, p, m, short(base))
		if err != nil {
			out = append(out, ManifestDelta{Path: p, Unmeasured: err.Error()})
			continue
		}
		headSet, err := dependenciesAt(ctx, dir, "HEAD", p, m, "HEAD")
		if err != nil {
			out = append(out, ManifestDelta{Path: p, Unmeasured: err.Error()})
			continue
		}
		out = append(out, ManifestDelta{Path: p, Delta: depdelta.Compare(baseSet, headSet)})
	}
	for _, i := range declaring {
		out[i] = measureDeclared(ctx, dir, base, out[i].Path, out)
	}
	return out
}

// markUnadvised sets Unadvised on every Gradle lockfile with a moved pin that
// no declared Kotlin component's checks read. Kotlin's advisory check reads a
// component's own tree and nothing else, less the directories its walk does not
// enter, and a declaration that cannot be read places no lockfile inside one.
func markUnadvised(ctx context.Context, dir string, deltas []ManifestDelta) {
	var moved []int
	for i, m := range deltas {
		if depdelta.Detect(m.Path).Ecosystem() == depdelta.EcosystemGradle && len(m.Delta.Changed) > 0 {
			moved = append(moved, i)
		}
	}
	if len(moved) == 0 {
		return
	}
	file, err := component.Load(dir)
	var prefix string
	if err == nil {
		prefix, err = gitdiff.Prefix(ctx, dir)
	}
	for _, i := range moved {
		if err != nil {
			deltas[i].Unadvised = "the component declaration could not be read, so no advisory check is known to read that lockfile"
			continue
		}
		rel, inside := gitdiff.Rel(prefix, deltas[i].Path)
		if !inside || !slices.ContainsFunc(file.Components, func(c component.Component) bool {
			if c.ScanLang() != runner.Kotlin {
				return false
			}
			d := path.Clean(c.Dir)
			within, under := rel, d == "."
			if !under {
				within, under = strings.CutPrefix(rel, d+"/")
			}
			return under && kotlin.Reads(filepath.Join(dir, filepath.FromSlash(d)), within)
		}) {
			deltas[i].Unadvised = "no declared Kotlin component's advisory check reads that lockfile"
		}
	}
}

// lockfilesFor is every lockfile that resolves the requirements a declaring
// manifest states.
var lockfilesFor = map[depdelta.Manifest][]depdelta.Manifest{
	depdelta.ManifestPackageJSON: {depdelta.ManifestNPMLock, depdelta.ManifestPnpmLock, depdelta.ManifestYarnLock},
	depdelta.ManifestCargoToml:   {depdelta.ManifestCargoLock},
	depdelta.ManifestPyproject:   {depdelta.ManifestPoetryLock, depdelta.ManifestUvLock},
}

// measureDeclared compares the requirements one `package.json`, `Cargo.toml`
// or `pyproject.toml` declares at the merge-base against the ones it declares
// at HEAD, given every lockfile measured already.
//
// A version-only edit is held to the lockfile that resolves it, when the base
// has one: the nearest directory, from the manifest's own up to the
// repository root, holding a lockfile of its ecosystem at the base, and every
// such lockfile there. Each must be edited by the change, measured, and move
// every package whose requirement moved to versions that requirement admits. A
// requirement moving with no
// resolution moving beside it says nothing about what installs, and the
// versions condition is about what installs.
func measureDeclared(ctx context.Context, dir, base, p string, measured []ManifestDelta) ManifestDelta {
	var sides [2][]byte
	for i, rev := range []string{base, "HEAD"} {
		content, present, err := showAtRevision(ctx, dir, rev, p)
		if err != nil {
			return ManifestDelta{Path: p, NotVersionOnly: err.Error()}
		}
		if !present {
			return ManifestDelta{Path: p, NotVersionOnly: "is not present at both sides"}
		}
		sides[i] = content
	}
	m := depdelta.Detect(p)
	delta, err := depdelta.CompareDeclared(m, sides[0], sides[1])
	if err != nil {
		return ManifestDelta{Path: p, NotVersionOnly: err.Error()}
	}
	if len(delta.Changed) == 0 {
		return ManifestDelta{Path: p, Delta: delta}
	}
	for d := path.Dir(p); ; d = path.Dir(d) {
		var found bool
		for _, lock := range lockfilesFor[m] {
			lp := path.Join(d, string(lock))
			present, err := existsAtRevision(ctx, dir, base, lp)
			if err != nil {
				return ManifestDelta{Path: p, NotVersionOnly: err.Error()}
			}
			if !present {
				continue
			}
			found = true
			if reason := resolvedBy(delta, lp, measured); reason != "" {
				return ManifestDelta{Path: p, NotVersionOnly: reason}
			}
		}
		if found || d == "." {
			break
		}
	}
	return ManifestDelta{Path: p, Delta: delta}
}

// resolvedBy is why the lockfile at lp does not account for every package
// delta moved, and empty when it does: it moves each of them, and every
// version it pins one at is admitted by every requirement HEAD declares for
// it. A lockfile moving a package to a version its new requirement refuses
// resolves something other than what the manifest states.
func resolvedBy(delta depdelta.Delta, lp string, measured []ManifestDelta) string {
	for _, l := range measured {
		if l.Path != lp {
			continue
		}
		if l.Unmeasured != "" {
			return lp + " resolves it and was not measured"
		}
		moved := map[string][]string{}
		for _, c := range l.Delta.Changed {
			moved[c.Name] = c.Head
		}
		for _, c := range delta.Changed {
			pins, ok := moved[c.Name]
			if !ok {
				return lp + " resolves it and does not move " + c.Name
			}
			for _, v := range pins {
				for _, r := range c.Requirements {
					if !r.Admits(v) {
						return fmt.Sprintf("%s resolves it and pins %s at %s, which %s%s does not admit", lp, c.Name, v, r.Operator, r.Version)
					}
				}
			}
		}
		return ""
	}
	return lp + " resolves it and the change does not edit it"
}

// measureActions compares the actions one workflow or action metadata file
// uses at the merge-base against the ones it uses at HEAD, over the lines the
// change touched in it.
func measureActions(ctx context.Context, dir, base, p string, resolve depdelta.ResolveTag) ManifestDelta {
	var sides [2][]byte
	for i, rev := range []string{base, "HEAD"} {
		content, present, err := showAtRevision(ctx, dir, rev, p)
		if err != nil {
			return ManifestDelta{Path: p, Unmeasured: err.Error()}
		}
		// nil is a side without the file, so a present empty file is not one.
		if present && content == nil {
			content = []byte{}
		}
		sides[i] = content
	}
	// The pathspec is anchored at the repository root, since dir may be a
	// subdirectory, and literal, since a file name may carry glob syntax.
	args := append(gitdiff.Config(), "diff", "--no-ext-diff", "--no-color", "--no-renames", "--text", "--unified=0",
		base, "HEAD", "--", ":(top,literal)"+p)
	r := executil.RunQuiet(ctx, dir, "git", args...)
	if !r.Ok() {
		return ManifestDelta{Path: p, Unmeasured: fmt.Sprintf("git diff %s..HEAD: %v: %s", short(base), r.Err, strings.TrimSpace(r.Stderr))}
	}
	delta, usesOnly, err := depdelta.CompareActions(sides[0], sides[1], []byte(r.Output), resolve)
	if err != nil {
		return ManifestDelta{Path: p, Unmeasured: err.Error()}
	}
	return ManifestDelta{Path: p, Delta: delta, UsesOnly: usesOnly}
}

// tagResolver is tags as the resolution depdelta asks for, answering each
// (repository, tag) pair once however many files pin it, and nil when tags is.
func tagResolver(ctx context.Context, tags TagResolver) depdelta.ResolveTag {
	if tags == nil {
		return nil
	}
	type answer struct {
		sha string
		err error
	}
	seen := map[[2]string]answer{}
	return func(repository, tag string) (string, error) {
		k := [2]string{repository, tag}
		if a, ok := seen[k]; ok {
			return a.sha, a.err
		}
		sha, err := tags.ResolveTag(ctx, repository, tag)
		seen[k] = answer{sha, err}
		return sha, err
	}
}

// referDependencies folds each manifest's comparison into the decision.
//
// A package at HEAD that the merge-base did not pin refers, direct or
// transitive alike, and no version move on a name already there does. A
// removal never refers on its own: it is the opposite of new untrusted code
// arriving, and referring it would send every dependency cleanup to a person
// in exchange for nothing. See docs/adr/0047.
//
// A manifest whose set could not be built at either side refers too, under its
// own kind. An ecosystem with no reader and a lockfile that did not parse are
// both states in which lydite cannot say whether a dependency was added, and
// reporting that as "it added none" is the one direction the comparison exists
// to avoid.
func referDependencies(d *referral.Decision, deltas []ManifestDelta) {
	for _, m := range deltas {
		if m.Unmeasured != "" {
			refer(d, referral.Disqualification{
				Kind:     referral.DisqualificationDependencyDeltaUnmeasured,
				Path:     m.Path,
				Evidence: gitdiff.Reportable(m.Path + ": " + m.Unmeasured),
			})
			continue
		}
		if len(m.Delta.Added) > 0 {
			// Each name on its own, so no name is long enough to hide the
			// others or the count Capped ends with.
			added := slices.Clone(Capped(m.Delta.Added))
			for i, name := range added {
				added[i] = gitdiff.Reportable(name)
			}
			refer(d, referral.Disqualification{
				Kind:     referral.DisqualificationDependencyAdded,
				Path:     m.Path,
				Evidence: fmt.Sprintf("%s pins %s", gitdiff.Reportable(m.Path), strings.Join(added, ", ")),
			})
		}
	}
}

// versionsPatchAndMinor reports whether every version pair in every manifest
// the change touches moved by a patch or a minor.
//
// A manifest that could not be measured fails it, for the reason it also
// disqualifies: lydite cannot say how far a version moved in a file it could
// not read, so it does not say it moved a little. A declaring manifest edited
// for anything but its dependencies' versions fails it too. A change touching no
// manifest at all has no pair to disqualify it and passes this half, leaving
// the licence and SCA evidence to decide.
func versionsPatchAndMinor(deltas []ManifestDelta) bool {
	return len(ineligibleVersions(deltas)) == 0
}

// ineligibleVersions is every reason versionsPatchAndMinor is false, each
// naming the package or the manifest it is about, and empty when it is true.
// A move several manifests carry, go.mod and go.sum say, is one reason.
func ineligibleVersions(deltas []ManifestDelta) []string {
	var out []string
	seen := map[string]bool{"": true}
	add := func(reason string) {
		reason = gitdiff.Reportable(reason)
		if !seen[reason] {
			seen[reason] = true
			out = append(out, reason)
		}
	}
	for _, m := range deltas {
		if m.Unmeasured != "" {
			add(m.Path + " could not be measured")
			continue
		}
		if m.NotVersionOnly != "" {
			add(m.Path + ": " + m.NotVersionOnly)
			continue
		}
		if m.Unadvised != "" {
			add(m.Path + ": " + m.Unadvised)
		}
		for _, c := range m.Delta.Changed {
			add(c.Ineligible())
		}
	}
	return out
}

// usesOnly is the set of manifests whose change is a measured `uses:` bump
// alone, nil when there is none.
func usesOnly(deltas []ManifestDelta) map[string]bool {
	var out map[string]bool
	for _, m := range deltas {
		if m.UsesOnly {
			if out == nil {
				out = map[string]bool{}
			}
			out[m.Path] = true
		}
	}
	return out
}

// dependenciesAt is the set of packages a manifest pins at one revision.
//
// A revision that does not have the path pins nothing, which is what a
// manifest this change introduces means: every package in it is at HEAD and at
// no base, so every one of them is added. A revision that has it and cannot
// read it is the error, and refers.
//
// Both sides are read out of a commit rather than off disk, because the
// verdict has to be the one CI reaches: referral scores committed state, and a
// working tree with an uncommitted lockfile edit must not change the answer.
func dependenciesAt(ctx context.Context, dir, rev, repoPath string, m depdelta.Manifest, where string) (depdelta.Set, error) {
	content, present, err := showAtRevision(ctx, dir, rev, repoPath)
	if err != nil {
		return depdelta.Set{}, err
	}
	if !present {
		return depdelta.Set{}, nil
	}
	return depdelta.Extract(m, content, repoPath+" at "+where)
}
