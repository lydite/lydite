// Package python reads the dependency pins a Python project's manifests
// state: `requirements.txt`, `poetry.lock`, `uv.lock` and `Pipfile.lock`.
//
// Every reader fails closed. A file whose content does not parse, a format
// version it does not know, or a line whose pin cannot be proven — an include,
// an index option, an editable or URL requirement, a range — is an error and
// never an empty or partial set, because a partial set reads as "this change
// added nothing" about a file nothing fully read.
//
// A package name is PEP 503 normalised in every format, so `Zope.Interface`
// in one file and `zope-interface` in another are one package. A version is
// recorded as the file states it; one spelled with `-`, `+` or `_` is an error,
// because x/mod/semver would read those as a prerelease or a build suffix and
// compare a PEP 440 post or local release as though it were semver. Every
// other PEP 440 form semver does not read — `1.0rc1`, `1.0.post1`, `1!2.0` —
// is kept verbatim, and depdelta's comparison answers not-comparable for any
// pair involving one.
package python

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// separators is the runs of `-`, `_` and `.` PEP 503 folds into one `-`.
var separators = regexp.MustCompile(`[-_.]+`)

// normalise is a package name as PEP 503 compares it.
func normalise(name string) string {
	return separators.ReplaceAllString(strings.ToLower(name), "-")
}

// checkVersion refuses a version this cannot hand on unchanged: empty, or
// carrying a character x/mod/semver would read with a different meaning from
// PEP 440's.
func checkVersion(version string) error {
	if version == "" {
		return fmt.Errorf("states no version")
	}
	if strings.ContainsAny(version, "-+_ \t") {
		return fmt.Errorf("version %q is not one this compares", version)
	}
	return nil
}

// originOf renders a source table as its sorted `key=value` pairs: an index
// URL, a git remote and commit, a local path. Any of those moving at an
// unchanged version is a different install of the same label.
func originOf(source map[string]any) string {
	pairs := make([]string, 0, len(source))
	for k, v := range source {
		pairs = append(pairs, fmt.Sprintf("%s=%v", k, v))
	}
	slices.Sort(pairs)
	return strings.Join(pairs, ",")
}

// pins collects the (name, version) pins a file states, with the origin each
// was fetched from. One (name, version) resolved from two origins keeps both,
// sorted and newline-joined, so a change to either reads as an origin move.
type pins struct {
	versions map[string][]string
	origins  map[[2]string][]string
}

func newPins() *pins {
	return &pins{versions: map[string][]string{}, origins: map[[2]string][]string{}}
}

func (p *pins) add(name, version, origin string) {
	name = normalise(name)
	if !slices.Contains(p.versions[name], version) {
		p.versions[name] = append(p.versions[name], version)
	}
	key := [2]string{name, version}
	if origin != "" && !slices.Contains(p.origins[key], origin) {
		p.origins[key] = append(p.origins[key], origin)
	}
}

func (p *pins) result() (map[string][]string, map[[2]string]string) {
	origins := make(map[[2]string]string, len(p.origins))
	for key, list := range p.origins {
		sorted := slices.Clone(list)
		slices.Sort(sorted)
		origins[key] = strings.Join(sorted, "\n")
	}
	return p.versions, origins
}
