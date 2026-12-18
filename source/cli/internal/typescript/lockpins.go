package typescript

import (
	"maps"
	"net/url"
	"slices"
	"strings"
)

// lockPins collects the (name, version) pins a pnpm or yarn lockfile states,
// with the origin each was fetched from and its provenance.
//
// One (name, version) can be resolved by more than one entry — yarn berry's
// `patch:` of a package sits beside the package it patches, and a classic
// alias resolves the same package a plain descriptor does. Every origin and
// every provenance is kept, sorted and newline-joined, so a change to any one
// of them reads as a move rather than whichever entry a map happened to visit
// last winning.
type lockPins struct {
	versions   map[string]map[string]struct{}
	origins    map[[2]string]map[string]struct{}
	provenance map[[2]string]map[string]struct{}
}

func newLockPins() *lockPins {
	return &lockPins{
		versions:   map[string]map[string]struct{}{},
		origins:    map[[2]string]map[string]struct{}{},
		provenance: map[[2]string]map[string]struct{}{},
	}
}

func (p *lockPins) add(name, version, origin, provenance string) {
	addTo(p.versions, name, version)
	key := [2]string{name, version}
	if origin != "" {
		addTo(p.origins, key, origin)
	}
	if provenance != "" {
		addTo(p.provenance, key, provenance)
	}
}

// addTo puts value in key's set, making the set on first use.
func addTo[K comparable](sets map[K]map[string]struct{}, key K, value string) {
	set, ok := sets[key]
	if !ok {
		set = map[string]struct{}{}
		sets[key] = set
	}
	set[value] = struct{}{}
}

func (p *lockPins) result() (map[string][]string, map[[2]string]string, map[[2]string]string) {
	versions := make(map[string][]string, len(p.versions))
	for name, set := range p.versions {
		versions[name] = slices.Sorted(maps.Keys(set))
	}
	return versions, joinedPins(p.origins), joinedPins(p.provenance)
}

// joinedPins is each key's set sorted and newline-joined.
func joinedPins(sets map[[2]string]map[string]struct{}) map[[2]string]string {
	out := make(map[[2]string]string, len(sets))
	for key, set := range sets {
		out[key] = strings.Join(slices.Sorted(maps.Keys(set)), "\n")
	}
	return out
}

// fetchProvenance is where a resolved URL fetches a package from, stated so
// that a version bump leaves it alone. A tarball URL on the registry layout —
// a final segment `<unscoped name>-<version>.tgz` — keeps everything but that
// segment and its fragment, so the directory still names the package and the
// publisher it is fetched from; any other tarball URL keeps everything but its
// fragment, because nothing in it can be told apart from the version it
// pins. A git URL — a `git` scheme, or a path ending `.git` — keeps its remote
// and drops the commit, tag or branch its fragment and query pin it to. Empty
// is empty, and a URL this cannot read keeps its whole text, so any change to
// it still reads as a move.
func fetchProvenance(resolved, name, version string) string {
	if resolved == "" {
		return ""
	}
	u, err := url.Parse(resolved)
	if err != nil || u.Scheme == "" {
		return "unparsed " + resolved
	}
	if strings.Contains(u.Scheme, "git") || strings.HasSuffix(u.Path, ".git") {
		u.RawQuery, u.Fragment, u.RawFragment = "", "", ""
		return u.String()
	}
	if u.Host == "" {
		return "unparsed " + resolved
	}
	u.Fragment, u.RawFragment = "", ""
	escaped := u.EscapedPath()
	i := strings.LastIndex(escaped, "/")
	file, err := url.PathUnescape(escaped[i+1:])
	if err != nil || i < 0 || version == "" || file != registryTarball(name, version) {
		return u.String()
	}
	location := u.Scheme + "://" + u.Host + escaped[:i]
	if u.RawQuery != "" {
		location += "?" + u.RawQuery
	}
	return location
}

// registryTarball is the file name a registry gives a package's archive: its
// unscoped name and its version.
func registryTarball(name, version string) string {
	if _, unscoped, ok := strings.Cut(name, "/"); ok && strings.HasPrefix(name, "@") {
		name = unscoped
	}
	return name + "-" + version + ".tgz"
}

// splitDescriptor is a `name@rest` descriptor or locator split at the `@`
// that ends the package name, and false when no name can be read off it. A
// scoped name's own leading `@` is part of the name, and a scoped name
// without its `/` is not a name.
func splitDescriptor(s string) (name, rest string, ok bool) {
	start := 0
	if strings.HasPrefix(s, "@") {
		start = 1
	}
	i := strings.Index(s[start:], "@")
	if i < 0 { // [lydite:exclude_from_mutation][an index of 0 means the name is "@" or empty, which the check below refuses with the same answer]
		return "", "", false
	}
	name, rest = s[:start+i], s[start+i+1:]
	if name == "" || name == "@" || (start == 1 && !strings.Contains(name, "/")) {
		return "", "", false
	}
	return name, rest, true
}
