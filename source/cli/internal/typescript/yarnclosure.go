package typescript

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// yarnPackage is one entry of a berry lockfile.
type yarnPackage struct {
	// Locator is the entry's `resolution`, and its identity: two entries can
	// share a name and a version when one of them is a patch of the other.
	Locator string
	// Name is the package whose bytes are installed: the one an alias or a
	// `patch:` stands for.
	Name    string
	Version string
	// Workspace is a workspace member's directory, slash-separated and relative
	// to the lockfile ("." for the root), and empty for everything else.
	Workspace string
}

// yarnEdge is one dependency of one package. Node resolves it by looking for
// `node_modules/<As>` from From's own directory upwards, so the same To can be a
// different installed copy for each From.
type yarnEdge struct {
	From yarnPackage
	// As is the name From requires the dependency by, and the directory it is
	// installed in. It differs from To.Name for an alias.
	As string
	To yarnPackage
	// MayBeAbsent is whether an install can leave To out by design: To's
	// `conditions:` are not certain to hold on the platform, or From marks it
	// optional. The edges out of a package that is absent have nowhere to be
	// looked up from. A Peer edge always may be.
	MayBeAbsent bool
	// Peer is whether To is one candidate for a peer dependency of From: it has
	// the name From asks for, and only the installed tree says whether it is the
	// copy From loads. To is empty when no entry has that name.
	Peer bool
}

// yarnPlatform is the platform an install is for, in the names Node gives it.
type yarnPlatform struct{ os, cpu string }

func hostYarnPlatform() yarnPlatform {
	return yarnPlatformOf(runtime.GOOS, runtime.GOARCH)
}

// yarnPlatformOf is the platform Go calls goos and goarch.
func yarnPlatformOf(goos, goarch string) yarnPlatform {
	p := yarnPlatform{os: goos, cpu: goarch}
	if p.os == "windows" {
		p.os = "win32"
	}
	switch p.cpu {
	case "amd64":
		p.cpu = "x64"
	case "386":
		p.cpu = "ia32"
	}
	return p
}

// satisfies is whether an entry's `conditions:` are certain to hold on p, as
// they are when there are none. They are terms joined by `&`, each a
// `name=value` or a parenthesised group of them joined by `|`. A name other
// than `os` and `cpu`, `libc` among them, is never certain.
func (p yarnPlatform) satisfies(conditions string) bool {
	if conditions == "" {
		return true
	}
	for term := range strings.SplitSeq(conditions, "&") {
		alternatives := strings.Split(strings.Trim(term, " ()"), "|")
		if !slices.ContainsFunc(alternatives, func(alternative string) bool {
			alternative = strings.TrimSpace(alternative)
			return alternative == "os="+p.os || alternative == "cpu="+p.cpu
		}) {
			return false
		}
	}
	return true
}

// yarnMemberClosure is every dependency edge reachable from the workspace
// member called name at path, which is slash-separated and relative to the
// lockfile, sorted by the depending package's locator, the name it uses and the
// locator that name leads to.
//
// A sibling member is walked through: an edge leads to it, with a To.Workspace,
// and its own dependencies appear with it as their From. A member's
// `devDependencies` are included, because the lockfile merges them into
// `dependencies`.
//
// The lockfile does not record which package provides a peer dependency, so a
// peer the depending package does not also list in `dependencies` has one Peer
// edge to every entry of that name, whatever its version. A peer no entry has
// the name of has one Peer edge to an empty To, so that a copy installed anyway
// is noticed.
//
// The lockfile records what a package asked for, not what the root manifest's
// `resolutions` replaced it with, so each dependency is looked up as resolutions
// rewrites it. A descriptor with no entry is an error, as is a member the
// lockfile does not list. The platform decides only which edges may be absent.
func yarnMemberClosure(ctx context.Context, content []byte, resolutions yarnResolutions, platform yarnPlatform, name, path string) ([]yarnEdge, error) {
	lock, err := yarnBerryEntries(content)
	if err != nil {
		return nil, err
	}
	entries := map[string]yarnBerryEntry{}
	named := map[string]map[string]yarnBerryEntry{} // by name, then resolution
	var root string
	for key, e := range lock {
		if strings.HasSuffix(e.Resolution, "@workspace:.") {
			root = e.Resolution
		}
		for descriptor := range strings.SplitSeq(key, ",") {
			descriptor = unescapeBinding(strings.TrimSpace(descriptor))
			entries[descriptor] = e
			name, _, _ := splitDescriptor(descriptor)
			if named[name] == nil {
				named[name] = map[string]yarnBerryEntry{}
			}
			named[name][e.Resolution] = e
		}
	}

	member := name + "@workspace:" + path
	start, ok := entries[member]
	if !ok {
		return nil, fmt.Errorf("%s: no entry for workspace member %q", yarnLockFile, member)
	}
	rules := resolutions.rules()
	var edges []yarnEdge
	seen := map[string]bool{start.Resolution: true}
	for queue := []yarnBerryEntry{start}; len(queue) > 0; queue = queue[1:] {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e := queue[0]
		from, err := e.pkg()
		if err != nil {
			return nil, err
		}
		add := func(as string, target yarnBerryEntry, mayBeAbsent, peer bool) error {
			to, err := target.pkg()
			if err != nil {
				return err
			}
			edges = append(edges, yarnEdge{From: from, As: as, To: to, MayBeAbsent: mayBeAbsent, Peer: peer})
			if !seen[target.Resolution] {
				seen[target.Resolution] = true
				queue = append(queue, target)
			}
			return nil
		}
		for _, as := range slices.Sorted(maps.Keys(e.Dependencies)) {
			rng, binding := e.Dependencies[as], e.Resolution
			if reference, ok := rules.override(e.Resolution, as, rng); ok {
				// A relative path in an override is relative to the root manifest.
				rng, binding = reference, root
			}
			target, ok := yarnDependencyEntry(entries, binding, as, rng)
			if !ok {
				return nil, fmt.Errorf("%s: %q depends on %q, which no entry resolves", yarnLockFile, e.Resolution, as+"@"+rng)
			}
			if err := add(as, target, !platform.satisfies(target.Conditions) || e.DependenciesMeta[as].Optional, false); err != nil {
				return nil, err
			}
		}
		for as := range e.PeerDependencies {
			if _, ok := e.Dependencies[as]; ok {
				continue
			}
			if len(named[as]) == 0 {
				edges = append(edges, yarnEdge{From: from, As: as, MayBeAbsent: true, Peer: true})
			}
			for _, target := range named[as] {
				if err := add(as, target, true, true); err != nil {
					return nil, err
				}
			}
		}
	}
	slices.SortFunc(edges, func(a, b yarnEdge) int {
		return cmp.Or(cmp.Compare(a.From.Locator, b.From.Locator), cmp.Compare(a.As, b.As), cmp.Compare(a.To.Locator, b.To.Locator))
	})
	return edges, nil
}

// yarnResolutions is a root package.json's `resolutions`, in the order it
// declares them: Yarn applies the first that matches, however specific a later
// one is, so a map cannot say which override wins.
type yarnResolutions []yarnResolution

type yarnResolution struct {
	Pattern, Reference string
}

// UnmarshalJSON leaves out a value that is not a string, as Yarn does.
func (r *yarnResolutions) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if open, err := dec.Token(); err != nil || open != json.Delim('{') {
		return err
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		var value any
		if err := dec.Decode(&value); err != nil {
			return err
		}
		if reference, ok := value.(string); ok {
			*r = append(*r, yarnResolution{Pattern: key.(string), Reference: reference})
		}
	}
	return nil
}

// yarnResolutionPattern is Yarn's grammar for a `resolutions` key: `name`,
// `name@range`, or either behind a `parent/` or `parent@reference/`. Yarn
// ignores a key outside it, such as a glob or a path of two parents.
var yarnResolutionPattern = regexp.MustCompile(`^(?:((?:@[^/@]+/)?[^/@]+)(?:@([^/]+))?/)?((?:@[^/@]+/)?[^/@]+)(?:@([^/]+))?$`)

// yarnRule is one `resolutions` entry, with its key split into its parts. An
// empty part matches anything.
type yarnRule struct {
	parent, reference, rng, replacement string
}

// yarnRules is the rules for each dependency name, in declaration order.
type yarnRules map[string][]yarnRule

// rules drops every key outside Yarn's grammar.
func (r yarnResolutions) rules() yarnRules {
	rules := yarnRules{}
	for _, o := range r {
		if m := yarnResolutionPattern.FindStringSubmatch(o.Pattern); m != nil {
			rules[m[3]] = append(rules[m[3]], yarnRule{parent: m[1], reference: m[2], rng: m[4], replacement: o.Reference})
		}
	}
	return rules
}

// override is the range that replaces rng where the package located at from
// depends on as. A pattern's range is compared as text, never as semver, and
// its parent reference is the resolved one, not the range asked for.
func (r yarnRules) override(from, as, rng string) (string, bool) {
	parent, reference, _ := splitDescriptor(from)
	// `npm:` is implied where a range or a reference names no protocol.
	same := func(pattern, actual string) bool {
		return pattern == "" || strings.TrimPrefix(pattern, "npm:") == strings.TrimPrefix(actual, "npm:")
	}
	for _, o := range r[as] {
		if (o.parent == "" || o.parent == parent) && same(o.reference, reference) && same(o.rng, rng) {
			return o.replacement, true
		}
	}
	return "", false
}

// yarnBinding separates a descriptor whose range is relative to the package
// declaring it — a `patch:` file, a `file:` or `link:` path — from that
// package's percent-encoded locator. Only the entry key carries it.
const yarnBinding = "::locator="

// unescapeBinding is descriptor with the locator it is bound to decoded, which
// is the form a depender's own `resolution` states.
func unescapeBinding(descriptor string) string {
	head, locator, ok := strings.Cut(descriptor, yarnBinding)
	if !ok {
		return descriptor
	}
	decoded, err := url.PathUnescape(locator)
	if err != nil {
		return descriptor
	}
	return head + yarnBinding + decoded
}

// yarnDependencyEntry is the entry a dependency resolves to. Its descriptor is
// an entry's key as written, bound to the package declaring it, or, in the
// formats that write a registry range bare, behind the `npm:` left out.
func yarnDependencyEntry(entries map[string]yarnBerryEntry, from, as, rng string) (yarnBerryEntry, bool) {
	descriptor := as + "@" + rng
	for _, key := range []string{descriptor, descriptor + yarnBinding + from, as + "@npm:" + rng} {
		if e, ok := entries[key]; ok {
			return e, true
		}
	}
	return yarnBerryEntry{}, false
}

// pkg is the package the entry resolves to, unwrapping a `patch:` of a
// `patch:` as deep as berryProvenance does.
func (e yarnBerryEntry) pkg() (yarnPackage, error) {
	p := yarnPackage{Locator: e.Resolution, Version: e.Version}
	locator := e.Resolution
	for range berryPatchDepth {
		name, reference, ok := splitDescriptor(locator)
		if !ok {
			break
		}
		patched, isPatch := strings.CutPrefix(reference, "patch:")
		if !isPatch {
			p.Name = name
			if path, ok := strings.CutPrefix(reference, "workspace:"); ok {
				p.Workspace = path
			}
			return p, nil
		}
		patched, _, _ = strings.Cut(patched, "#")
		var err error
		if locator, err = url.PathUnescape(patched); err != nil {
			break
		}
	}
	return yarnPackage{}, fmt.Errorf("%s: resolution %q names no package this can unwrap", yarnLockFile, e.Resolution)
}
