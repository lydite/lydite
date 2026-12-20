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
// Files is poetry's artifacts, each a `file` name and its `hash`; Sdist and
// Wheels are uv's, each a `url` (or a local `path`) and the `hash` of the file
// found there.
type lockPackage struct {
	Name    string           `toml:"name"`
	Version string           `toml:"version"`
	Source  map[string]any   `toml:"source"`
	Files   []map[string]any `toml:"files"`
	Sdist   map[string]any   `toml:"sdist"`
	Wheels  []map[string]any `toml:"wheels"`
}

// PoetryLockDependencies is every package a `poetry.lock`'s content pins,
// mapped to the versions pinned for it, and the origin of each (name,
// version) pin: its `[package.source]` table, which poetry writes none of for
// a package resolved from PyPI, followed by every `files` entry's name and
// hash, sorted, since those name the bytes installed at that version. The
// provenance is the source table without the commit a git source resolved to
// (poetryProvenance).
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
		files := make([]string, 0, len(pkg.Files))
		for _, f := range pkg.Files {
			files = append(files, fmt.Sprintf("%v %v", f["file"], f["hash"]))
		}
		slices.Sort(files)
		p.addFrom(pkg.Name, pkg.Version, withArtifacts(originOf(pkg.Source), files), poetryProvenance(pkg.Source))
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
		p.addFrom(pkg.Name, pkg.Version, withArtifacts(originOf(pkg.Source), artifacts), uvProvenance(pkg.Source, hosts))
	}
	versions, origins, provenance := p.resultFrom()
	return versions, origins, provenance, nil
}

// withArtifacts is origin followed by one line per artifact.
func withArtifacts(origin string, artifacts []string) string {
	return strings.TrimPrefix(strings.Join(append([]string{origin}, artifacts...), "\n"), "\n")
}

// uvArtifacts is every sdist and wheel a uv package names, each rendered as
// its URL (or local path) and hash, sorted, and where each is fetched from,
// sorted and deduplicated: `sdist=<host>` and `wheel=<host>`. Each host is
// keyed by its artifact's kind, so a bump that adds a wheel for a new
// interpreter or drops an ABI leaves the hosts alone, while a new host for
// either kind, or the sdist and the wheels trading hosts, is a move. A package
// whose wheels span several hosts is keyed per wheel tag instead,
// `wheel:<python>-<abi>-<platform>=<host>`, so two hosts trading a platform's
// wheel is a move, and a tag added or dropped there is one too. An artifact
// whose file name does not state the package's own name and version is
// recorded at its whole URL or path instead of its host, so a bump onto
// another project's file on the same host is a move. A host serving several
// publishers under different paths is not told apart by this: one publisher's
// file named for the package reads as fetched from the same place as
// another's.
func uvArtifacts(pkg lockPackage) (artifacts, hosts []string) {
	all := slices.Clone(pkg.Wheels)
	if len(pkg.Sdist) > 0 {
		all = append(all, pkg.Sdist)
	}
	type wheelHost struct{ tags, where string }
	var wheels []wheelHost
	for i, a := range all {
		u, _ := a["url"].(string)
		path, _ := a["path"].(string)
		hash, _ := a["hash"].(string)
		wheel := i < len(pkg.Wheels)
		where := "path"
		switch {
		case u != "":
			artifacts = append(artifacts, u+" "+hash)
			where = hostOf(u)
		case path != "":
			artifacts = append(artifacts, "path="+path+" "+hash)
		default:
			artifacts = append(artifacts, "hash="+hash)
			continue
		}
		if !ownArtifact(pkg, u+path, wheel) {
			where = "unowned " + u + path
		}
		if wheel {
			wheels = append(wheels, wheelHost{wheelTags(u + path), where})
			continue
		}
		hosts = append(hosts, "sdist="+where)
	}
	spread := slices.ContainsFunc(wheels, func(w wheelHost) bool { return w.where != wheels[0].where })
	for _, w := range wheels {
		key := "wheel"
		if spread {
			key = w.tags
		}
		hosts = append(hosts, key+"="+w.where)
	}
	slices.Sort(artifacts)
	slices.Sort(hosts)
	return artifacts, slices.Compact(hosts)
}

// wheelTags is the key a wheel's host is recorded under when the package's
// wheels span several hosts: `wheel:<python>-<abi>-<platform>`, the last three
// `-` fields of its file name, or `wheel` for a file name with fewer than the
// five fields a wheel's name has.
func wheelTags(location string) string {
	fields := strings.Split(strings.TrimSuffix(fileName(location), ".whl"), "-")
	if len(fields) < 5 {
		return "wheel"
	}
	return "wheel:" + strings.Join(fields[len(fields)-3:], "-")
}

// sdistExtensions are the archive suffixes an sdist's file name ends in.
var sdistExtensions = []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tgz", ".tar", ".zip"}

// ownArtifact reports whether an artifact's file name states pkg's own name,
// as PEP 503 normalises it, and pkg's own version. A wheel's name and version
// are its first two `-` fields; an sdist's are its name without the archive
// suffix, cut at the last `-`. A file name neither reads as is not pkg's.
func ownArtifact(pkg lockPackage, location string, wheel bool) bool {
	file := fileName(location)
	var name, version string
	if wheel {
		fields := strings.Split(strings.TrimSuffix(file, ".whl"), "-")
		if len(fields) < 5 {
			return false
		}
		name, version = fields[0], fields[1]
	} else {
		i := slices.IndexFunc(sdistExtensions, func(ext string) bool { return strings.HasSuffix(file, ext) })
		if i < 0 {
			return false
		}
		var ok bool
		if name, version, ok = cutLast(strings.TrimSuffix(file, sdistExtensions[i]), "-"); !ok {
			return false
		}
	}
	return normalise(name) == normalise(pkg.Name) && strings.EqualFold(version, pkg.Version)
}

// cutLast is strings.Cut at the last occurrence of sep.
func cutLast(s, sep string) (before, after string, found bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// fileName is the last path segment of a URL or path, without its query or
// fragment.
func fileName(location string) string {
	location, _, _ = strings.Cut(location, "#")
	location, _, _ = strings.Cut(location, "?")
	return location[strings.LastIndex(location, "/")+1:]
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
// `editable`, followed by its hashes, sorted, since those name the bytes
// installed at that version. An `index` names one of `_meta.sources` and is
// recorded as that source's URL and its `verify_ssl` setting, so a source
// whose URL or certificate checking moves under an unchanged name reads as an
// origin move; an entry naming no index is resolved from the first source,
// which is pipenv's default. A git, path or file entry pipenv writes with no
// version is recorded at the empty version.
//
// The provenance is the origin without its hashes, without a git entry's
// `ref` and with a `file` URL cut to its host: the index URL and its
// `verify_ssl`, the git remote or the path the package is fetched from, which
// a bump leaves alone.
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
	Name      string `json:"name"`
	URL       string `json:"url"`
	VerifySSL any    `json:"verify_ssl"`
}

// index is the source as an entry's origin records it: its URL, and its
// `verify_ssl` setting when it states one, since turning certificate checking
// off at an unchanged URL lets anyone on the path serve the package.
func (s pipfileSource) index() string {
	if s.VerifySSL == nil {
		return s.URL
	}
	return fmt.Sprintf("%s verify_ssl=%v", s.URL, s.VerifySSL)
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
			source["index"] = sources[i].index()
		default:
			source[k] = v
		}
	}
	local := slices.ContainsFunc([]string{"git", "path", "file"}, func(k string) bool { _, ok := entry[k]; return ok })
	if _, ok := source["index"]; !ok && !local && len(sources) > 0 {
		source["index"] = sources[0].index()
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
	hashes, _ := entry["hashes"].([]any)
	files := make([]string, 0, len(hashes))
	for _, h := range hashes {
		files = append(files, fmt.Sprint(h))
	}
	slices.Sort(files)
	origin := withArtifacts(originOf(source), files)
	raw, ok := entry["version"]
	if !ok && local {
		return "", origin, originOf(provenance), nil
	}
	version, _ := raw.(string)
	if !strings.HasPrefix(version, "==") || strings.HasPrefix(version, "===") {
		return "", "", "", fmt.Errorf("version %q is not an exact == pin", version)
	}
	version = strings.TrimPrefix(version, "==")
	if err := checkVersion(version); err != nil {
		return "", "", "", err
	}
	return version, origin, originOf(provenance), nil
}
