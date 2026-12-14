package python

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

const (
	poetryLockFile  = "poetry.lock"
	uvLockFile      = "uv.lock"
	pipfileLockFile = "Pipfile.lock"
)

// lockPackage is one `[[package]]` table, the shape poetry and uv share.
// Source is poetry's `[package.source]` table and uv's inline `source`.
type lockPackage struct {
	Name    string         `toml:"name"`
	Version string         `toml:"version"`
	Source  map[string]any `toml:"source"`
}

// PoetryLockDependencies is every package a `poetry.lock`'s content pins,
// mapped to the versions pinned for it, and the origin of each (name,
// version) pin: its `[package.source]` table, and empty for one resolved
// from PyPI, which poetry writes no source for.
//
// Only lock-version 2.x is read. Poetry's own project is never a locked
// package, so nothing here is the repository's own code.
func PoetryLockDependencies(content []byte) (map[string][]string, map[[2]string]string, error) {
	var lock struct {
		Package  []lockPackage `toml:"package"`
		Metadata struct {
			LockVersion string `toml:"lock-version"`
		} `toml:"metadata"`
	}
	if _, err := toml.Decode(string(content), &lock); err != nil {
		return nil, nil, fmt.Errorf("parsing %s: %w", poetryLockFile, err)
	}
	if !strings.HasPrefix(lock.Metadata.LockVersion, "2.") {
		return nil, nil, fmt.Errorf("%s: lock-version %q is not one this reads (2.x)", poetryLockFile, lock.Metadata.LockVersion)
	}
	p := newPins()
	for i, pkg := range lock.Package {
		if pkg.Name == "" {
			return nil, nil, fmt.Errorf("%s: package %d states no name", poetryLockFile, i+1)
		}
		if err := checkVersion(pkg.Version); err != nil {
			return nil, nil, fmt.Errorf("%s: package %s %w", poetryLockFile, pkg.Name, err)
		}
		p.add(pkg.Name, pkg.Version, originOf(pkg.Source))
	}
	versions, origins := p.result()
	return versions, origins, nil
}

// UvLockDependencies is every package a `uv.lock`'s content pins, mapped to
// the versions pinned for it, and the origin of each (name, version) pin: its
// `source` table — a registry, a git remote and commit, a URL, a path.
//
// The project's own entries — `source = { editable = "." }`, `{ virtual =
// "." }`, a workspace member's directory — are pins like any other, recorded
// under that source: they sit at both sides of a comparison, so they are never
// an addition, and a member swapped for a registry package at the same version
// reads as the origin move it is. A non-registry entry uv writes with no
// version, because its version is dynamic, is recorded at the empty version.
//
// Only lockfile version 1 is read, and every package must name its source.
func UvLockDependencies(content []byte) (map[string][]string, map[[2]string]string, error) {
	var lock struct {
		Version int64         `toml:"version"`
		Package []lockPackage `toml:"package"`
	}
	if _, err := toml.Decode(string(content), &lock); err != nil {
		return nil, nil, fmt.Errorf("parsing %s: %w", uvLockFile, err)
	}
	if lock.Version != 1 {
		return nil, nil, fmt.Errorf("%s: version %d is not one this reads (1)", uvLockFile, lock.Version)
	}
	p := newPins()
	for i, pkg := range lock.Package {
		if pkg.Name == "" {
			return nil, nil, fmt.Errorf("%s: package %d states no name", uvLockFile, i+1)
		}
		if len(pkg.Source) == 0 {
			return nil, nil, fmt.Errorf("%s: package %s names no source", uvLockFile, pkg.Name)
		}
		_, registry := pkg.Source["registry"]
		if pkg.Version != "" || registry {
			if err := checkVersion(pkg.Version); err != nil {
				return nil, nil, fmt.Errorf("%s: package %s %w", uvLockFile, pkg.Name, err)
			}
		}
		p.add(pkg.Name, pkg.Version, originOf(pkg.Source))
	}
	versions, origins := p.result()
	return versions, origins, nil
}

// PipfileLockDependencies is every package a `Pipfile.lock`'s content pins
// in its `default` and `develop` sections, mapped to the versions pinned for
// it, and the origin of each (name, version) pin.
//
// The origin is every field of the entry other than its version, hashes,
// markers and extras: a `git` remote and `ref`, a `path`, a `file` URL,
// `editable`. An `index` names one of `_meta.sources` and is recorded as that
// source's URL, so a source whose URL moves under an unchanged name reads as
// an origin move; an entry naming no index is resolved from the first source,
// which is pipenv's default. A git, path or file entry pipenv writes with no
// version is recorded at the empty version.
//
// Only pipfile-spec 6 is read, and a version is only ever an exact `==` pin.
func PipfileLockDependencies(content []byte) (map[string][]string, map[[2]string]string, error) {
	var lock struct {
		Meta *struct {
			Spec    int             `json:"pipfile-spec"`
			Sources []pipfileSource `json:"sources"`
		} `json:"_meta"`
		Default map[string]map[string]any `json:"default"`
		Develop map[string]map[string]any `json:"develop"`
	}
	dec := json.NewDecoder(bytes.NewReader(content))
	dec.UseNumber()
	if err := dec.Decode(&lock); err != nil {
		return nil, nil, fmt.Errorf("parsing %s: %w", pipfileLockFile, err)
	}
	if lock.Meta == nil || lock.Meta.Spec != 6 {
		return nil, nil, fmt.Errorf("%s: pipfile-spec is not one this reads (6)", pipfileLockFile)
	}
	p := newPins()
	for _, section := range []map[string]map[string]any{lock.Default, lock.Develop} {
		for name, entry := range section {
			version, origin, err := pipfileEntry(entry, lock.Meta.Sources)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: package %s %w", pipfileLockFile, name, err)
			}
			p.add(name, version, origin)
		}
	}
	versions, origins := p.result()
	return versions, origins, nil
}

// pipfileSource is one `_meta.sources` entry.
type pipfileSource struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// pipfileEntry is one Pipfile.lock entry's version and origin.
func pipfileEntry(entry map[string]any, sources []pipfileSource) (string, string, error) {
	source := map[string]any{}
	for k, v := range entry {
		switch k {
		case "version", "hashes", "markers", "extras":
		case "index":
			i := slices.IndexFunc(sources, func(s pipfileSource) bool { return s.Name == v })
			if i < 0 {
				return "", "", fmt.Errorf("names index %v, which no source declares", v)
			}
			source["index"] = sources[i].URL
		default:
			source[k] = v
		}
	}
	local := slices.ContainsFunc([]string{"git", "path", "file"}, func(k string) bool { _, ok := entry[k]; return ok })
	if _, ok := source["index"]; !ok && !local && len(sources) > 0 {
		source["index"] = sources[0].URL
	}
	raw, ok := entry["version"]
	if !ok && local {
		return "", originOf(source), nil
	}
	version, _ := raw.(string)
	if !strings.HasPrefix(version, "==") || strings.HasPrefix(version, "===") {
		return "", "", fmt.Errorf("version %q is not an exact == pin", version)
	}
	version = strings.TrimPrefix(version, "==")
	if err := checkVersion(version); err != nil {
		return "", "", err
	}
	return version, originOf(source), nil
}
