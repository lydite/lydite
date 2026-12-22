package typescript

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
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
	p := yarnPlatform{os: runtime.GOOS, cpu: runtime.GOARCH}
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

// yarnClosureEntry is the part of a berry entry the closure walk follows.
// Its `peerDependencies` are ranges some other package's dependency satisfies,
// so no entry is keyed by one, and that other package can be the root or a
// sibling this member never reaches.
type yarnClosureEntry struct {
	Version          string            `yaml:"version"`
	Resolution       string            `yaml:"resolution"`
	Conditions       string            `yaml:"conditions"`
	Dependencies     map[string]string `yaml:"dependencies"`
	DependenciesMeta map[string]struct {
		Optional bool `yaml:"optional"`
	} `yaml:"dependenciesMeta"`
	PeerDependencies map[string]string `yaml:"peerDependencies"`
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
func yarnMemberClosure(content []byte, resolutions yarnResolutions, platform yarnPlatform, name, path string) ([]yarnEdge, error) {
	// Read for its refusals: an unknown format, or an entry with no version or
	// no resolution naming a package.
	if _, _, _, err := yarnBerryDependencies(content); err != nil {
		return nil, err
	}
	var lock map[string]yarnClosureEntry
	if err := yaml.Unmarshal(content, &lock); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", yarnLockFile, err)
	}
	entries := map[string]yarnClosureEntry{}
	named := map[string]map[string]yarnClosureEntry{} // by name, then resolution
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
				named[name] = map[string]yarnClosureEntry{}
			}
			named[name][e.Resolution] = e
		}
	}

	member := name + "@workspace:" + path
	start, ok := entries[member]
	if !ok {
		return nil, fmt.Errorf("%s: no entry for workspace member %s", yarnLockFile, member)
	}
	var edges []yarnEdge
	seen := map[string]bool{start.Resolution: true}
	for queue := []yarnClosureEntry{start}; len(queue) > 0; queue = queue[1:] {
		e := queue[0]
		from, err := e.pkg()
		if err != nil {
			return nil, err
		}
		add := func(as string, target yarnClosureEntry, mayBeAbsent, peer bool) error {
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
			if reference, ok := resolutions.override(e.Resolution, as, rng); ok {
				// A relative path in an override is relative to the root manifest.
				rng, binding = reference, root
			}
			target, ok := yarnDependencyEntry(entries, binding, as, rng)
			if !ok {
				return nil, fmt.Errorf("%s: %s depends on %s@%s, which no entry resolves", yarnLockFile, e.Resolution, as, rng)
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

// override is the range that replaces rng where the package located at from
// depends on as. A pattern's range is compared as text, never as semver, and
// its parent reference is the resolved one, not the range asked for.
func (r yarnResolutions) override(from, as, rng string) (string, bool) {
	parent, reference, _ := splitDescriptor(from)
	// `npm:` is implied where a range or a reference names no protocol.
	same := func(pattern, actual string) bool {
		return pattern == "" || strings.TrimPrefix(pattern, "npm:") == strings.TrimPrefix(actual, "npm:")
	}
	for _, o := range r {
		m := yarnResolutionPattern.FindStringSubmatch(o.Pattern)
		if m != nil && (m[1] == "" || m[1] == parent) && same(m[2], reference) && m[3] == as && same(m[4], rng) {
			return o.Reference, true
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
func yarnDependencyEntry(entries map[string]yarnClosureEntry, from, as, rng string) (yarnClosureEntry, bool) {
	descriptor := as + "@" + rng
	for _, key := range []string{descriptor, descriptor + yarnBinding + from, as + "@npm:" + rng} {
		if e, ok := entries[key]; ok {
			return e, true
		}
	}
	return yarnClosureEntry{}, false
}

// pkg is the package the entry resolves to, unwrapping a `patch:` of a
// `patch:` as deep as berryProvenance does.
func (e yarnClosureEntry) pkg() (yarnPackage, error) {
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
