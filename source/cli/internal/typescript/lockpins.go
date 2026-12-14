package typescript

import (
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
	versions   map[string][]string
	origins    map[[2]string][]string
	provenance map[[2]string][]string
}

func newLockPins() *lockPins {
	return &lockPins{versions: map[string][]string{}, origins: map[[2]string][]string{}, provenance: map[[2]string][]string{}}
}

func (p *lockPins) add(name, version, origin, provenance string) {
	if !slices.Contains(p.versions[name], version) {
		p.versions[name] = append(p.versions[name], version)
	}
	key := [2]string{name, version}
	if origin != "" && !slices.Contains(p.origins[key], origin) {
		p.origins[key] = append(p.origins[key], origin)
	}
	if provenance != "" && !slices.Contains(p.provenance[key], provenance) {
		p.provenance[key] = append(p.provenance[key], provenance)
	}
}

func (p *lockPins) result() (map[string][]string, map[[2]string]string, map[[2]string]string) {
	return p.versions, joinedPins(p.origins), joinedPins(p.provenance)
}

// joinedPins is each key's list sorted and newline-joined.
func joinedPins(lists map[[2]string][]string) map[[2]string]string {
	out := make(map[[2]string]string, len(lists))
	for key, list := range lists {
		sorted := slices.Clone(list)
		slices.Sort(sorted)
		out[key] = strings.Join(sorted, "\n")
	}
	return out
}

// fetchProvenance is where a resolved URL fetches a package from, stated so
// that a version bump leaves it alone. A tarball URL names one version's file,
// so only its scheme and host are kept; a git URL — a `git` scheme, or a path
// ending `.git` — keeps its remote and drops the commit, tag or branch its
// fragment and query pin it to. Empty is empty, and a URL this cannot read
// keeps its whole text, so any change to it still reads as a move.
func fetchProvenance(resolved string) string {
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
	return u.Scheme + "://" + u.Host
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
	if i < 0 {
		return "", "", false
	}
	name, rest = s[:start+i], s[start+i+1:]
	if name == "" || name == "@" || (start == 1 && !strings.Contains(name, "/")) {
		return "", "", false
	}
	return name, rest, true
}
