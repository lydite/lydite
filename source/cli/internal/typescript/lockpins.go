package typescript

import (
	"slices"
	"strings"
)

// lockPins collects the (name, version) pins a pnpm or yarn lockfile states,
// with the origin each was fetched from.
//
// One (name, version) can be resolved by more than one entry — yarn berry's
// `patch:` of a package sits beside the package it patches, and a classic
// alias resolves the same package a plain descriptor does. Every origin is
// kept, sorted and newline-joined, so a change to any one of them reads as an
// origin move rather than whichever entry a map happened to visit last
// winning.
type lockPins struct {
	versions map[string][]string
	origins  map[[2]string][]string
}

func newLockPins() *lockPins {
	return &lockPins{versions: map[string][]string{}, origins: map[[2]string][]string{}}
}

func (p *lockPins) add(name, version, origin string) {
	if !slices.Contains(p.versions[name], version) {
		p.versions[name] = append(p.versions[name], version)
	}
	key := [2]string{name, version}
	if origin != "" && !slices.Contains(p.origins[key], origin) {
		p.origins[key] = append(p.origins[key], origin)
	}
}

func (p *lockPins) result() (map[string][]string, map[[2]string]string) {
	origins := make(map[[2]string]string, len(p.origins))
	for key, list := range p.origins {
		sorted := slices.Clone(list)
		slices.Sort(sorted)
		origins[key] = strings.Join(sorted, "\n")
	}
	return p.versions, origins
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
