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
// Source is poetry's `[package.source]` table and uv's inline `source`;
// Sdist and Wheels are uv's artifacts, each a `url` (or a local `path`) and
// the `hash` of the file found there.
type lockPackage struct {
	Name    string           `toml:"name"`
	Version string           `toml:"version"`
	Source  map[string]any   `toml:"source"`
	Sdist   map[string]any   `toml:"sdist"`
	Wheels  []map[string]any `toml:"wheels"`
}

// PoetryLockDependencies is every package a `poetry.lock`'s content pins,
// mapped to the versions pinned for it, and the origin of each (name,
// version) pin: its `[package.source]` table, and empty for one resolved
// from PyPI, which poetry writes no source for. The provenance is that table
// without the commit a git source resolved to (poetryProvenance).
//
// Only lock-version 2.x is read. Poetry's own project is never a locked
// package, so nothing here is the repository's own code.
func PoetryLockDependencies(content []byte) (map[string][]string, map[[2]string]string, map[[2]string]string, error) {
	var lock struct {
		Package  []lockPackage `toml:"package"`
		Metadata struct {
			LockVersion string `toml:"lock-version"`
		} `toml:"metadata"`
	}
	if _, err := toml.Decode(string(content), &lock); err != nil {
		return nil, nil, nil, fmt.Errorf("parsing %s: %w", poetryLockFile, err)
	}
	if !strings.HasPrefix(lock.Metadata.LockVersion, "2.") {
		return nil, nil, nil, fmt.Errorf("%s: lock-version %q is not one this reads (2.x)", poetryLockFile, lock.Metadata.LockVersion)
	}
	p := newPins()
	for i, pkg := range lock.Package {
		if pkg.Name == "" {
			return nil, nil, nil, fmt.Errorf("%s: package %d states no name", poetryLockFile, i+1)
		}
		if err := checkVersion(pkg.Version); err != nil {
			return nil, nil, nil, fmt.Errorf("%s: package %s %w", poetryLockFile, pkg.Name, err)
		}
		p.addFrom(pkg.Name, pkg.Version, originOf(pkg.Source), poetryProvenance(pkg.Source))
	}
	versions, origins, provenance := p.resultFrom()
	return versions, origins, provenance, nil
}

// poetryProvenance is a poetry source table without what names the commit it
// resolved to: `resolved_reference` always, and a `reference` that is itself
// a commit. What is left — the source's type, URL and name, a branch or tag
// reference — is where the package comes from, which a bump leaves alone.
func poetryProvenance(source map[string]any) string {
	kept := map[string]any{}
	for k, v := range source {
		if k == "resolved_reference" {
			continue
		}
		if ref, ok := v.(string); k == "reference" && ok && commitLike.MatchString(ref) {
			continue
		}
		kept[k] = v
	}
	return originOf(kept)
}

// UvLockDependencies is every package a `uv.lock`'s content pins, mapped to
// the versions pinned for it, and the origin of each (name, version) pin: its
// `source` table — a registry, a git remote and commit, a URL, a path — and
// every sdist and wheel URL and hash, sorted, since `uv sync` fetches those
// artifacts and not the registry named in `source`. The provenance is
// uvProvenance's.
//
// The project's own entries — `source = { editable = "." }`, `{ virtual =
// "." }`, a workspace member's directory — are pins like any other, recorded
// under that source: they sit at both sides of a comparison, so they are never
// an addition, and a member swapped for a registry package at the same version
// reads as the origin move it is. A non-registry entry uv writes with no
// version, because its version is dynamic, is recorded at the empty version.
//
// Only lockfile version 1 is read, and every package must name its source.
func UvLockDependencies(content []byte) (map[string][]string, map[[2]string]string, map[[2]string]string, error) {
	var lock struct {
		Version int64         `toml:"version"`
		Package []lockPackage `toml:"package"`
	}
	if _, err := toml.Decode(string(content), &lock); err != nil {
		return nil, nil, nil, fmt.Errorf("parsing %s: %w", uvLockFile, err)
	}
	if lock.Version != 1 {
		return nil, nil, nil, fmt.Errorf("%s: version %d is not one this reads (1)", uvLockFile, lock.Version)
	}
	p := newPins()
	for i, pkg := range lock.Package {
		if pkg.Name == "" {
			return nil, nil, nil, fmt.Errorf("%s: package %d states no name", uvLockFile, i+1)
		}
		if len(pkg.Source) == 0 {
			return nil, nil, nil, fmt.Errorf("%s: package %s names no source", uvLockFile, pkg.Name)
		}
		_, registry := pkg.Source["registry"]
		if pkg.Version != "" || registry {
			if err := checkVersion(pkg.Version); err != nil {
				return nil, nil, nil, fmt.Errorf("%s: package %s %w", uvLockFile, pkg.Name, err)
			}
		}
		artifacts, hosts := uvArtifacts(pkg)
		origin := originOf(pkg.Source)
		if len(artifacts) > 0 {
			origin += "\n" + strings.Join(artifacts, "\n")
		}
		p.addFrom(pkg.Name, pkg.Version, origin, uvProvenance(pkg.Source, hosts))
	}
	versions, origins, provenance := p.resultFrom()
	return versions, origins, provenance, nil
}

// uvArtifacts is every sdist and wheel a uv package names, each rendered as
// its URL (or local path) and hash, sorted, and the sorted, deduplicated set
// of the hosts those URLs are fetched from.
func uvArtifacts(pkg lockPackage) (artifacts, hosts []string) {
	all := slices.Clone(pkg.Wheels)
	if len(pkg.Sdist) > 0 {
		all = append(all, pkg.Sdist)
	}
	for _, a := range all {
		u, _ := a["url"].(string)
		path, _ := a["path"].(string)
		hash, _ := a["hash"].(string)
		switch {
		case u != "":
			artifacts = append(artifacts, u+" "+hash)
			hosts = append(hosts, hostOf(u))
		case path != "":
			artifacts = append(artifacts, "path="+path+" "+hash)
			hosts = append(hosts, "path")
		default:
			artifacts = append(artifacts, "hash="+hash)
		}
	}
	slices.Sort(artifacts)
	slices.Sort(hosts)
	return artifacts, slices.Compact(hosts)
}

// uvProvenance is where a uv package comes from, stated so that a bump leaves
// it alone: the `source` table with a git remote's commit, tag and branch cut
// and a direct URL cut to its host, followed by the hosts its artifacts are
// fetched from.
func uvProvenance(source map[string]any, hosts []string) string {
	kept := map[string]any{}
	for k, v := range source {
		s, ok := v.(string)
		switch {
		case k == "git" && ok:
			kept[k] = gitRemote(s)
		case k == "url" && ok:
			kept[k] = hostOf(s)
		default:
			kept[k] = v
		}
	}
	out := originOf(kept)
	if len(hosts) > 0 {
		out += " artifacts=" + strings.Join(hosts, " ")
	}
	return out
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
// The provenance is the origin without a git entry's `ref` and with a `file`
// URL cut to its host: the index URL, the git remote or the path the package
// is fetched from, which a bump leaves alone.
//
// Only pipfile-spec 6 is read, and a version is only ever an exact `==` pin.
func PipfileLockDependencies(content []byte) (map[string][]string, map[[2]string]string, map[[2]string]string, error) {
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
		return nil, nil, nil, fmt.Errorf("parsing %s: %w", pipfileLockFile, err)
	}
	if lock.Meta == nil || lock.Meta.Spec != 6 {
		return nil, nil, nil, fmt.Errorf("%s: pipfile-spec is not one this reads (6)", pipfileLockFile)
	}
	p := newPins()
	for _, section := range []map[string]map[string]any{lock.Default, lock.Develop} {
		for name, entry := range section {
			version, origin, provenance, err := pipfileEntry(entry, lock.Meta.Sources)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("%s: package %s %w", pipfileLockFile, name, err)
			}
			p.addFrom(name, version, origin, provenance)
		}
	}
	versions, origins, provenance := p.resultFrom()
	return versions, origins, provenance, nil
}

// pipfileSource is one `_meta.sources` entry.
type pipfileSource struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// pipfileEntry is one Pipfile.lock entry's version, origin and provenance.
func pipfileEntry(entry map[string]any, sources []pipfileSource) (string, string, string, error) {
	source := map[string]any{}
	for k, v := range entry {
		switch k {
		case "version", "hashes", "markers", "extras":
		case "index":
			i := slices.IndexFunc(sources, func(s pipfileSource) bool { return s.Name == v })
			if i < 0 {
				return "", "", "", fmt.Errorf("names index %v, which no source declares", v)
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
	provenance := map[string]any{}
	for k, v := range source {
		s, ok := v.(string)
		switch {
		case k == "ref":
		case k == "file" && ok:
			provenance[k] = hostOf(s)
		default:
			provenance[k] = v
		}
	}
	raw, ok := entry["version"]
	if !ok && local {
		return "", originOf(source), originOf(provenance), nil
	}
	version, _ := raw.(string)
	if !strings.HasPrefix(version, "==") || strings.HasPrefix(version, "===") {
		return "", "", "", fmt.Errorf("version %q is not an exact == pin", version)
	}
	version = strings.TrimPrefix(version, "==")
	if err := checkVersion(version); err != nil {
		return "", "", "", err
	}
	return version, originOf(source), originOf(provenance), nil
}
