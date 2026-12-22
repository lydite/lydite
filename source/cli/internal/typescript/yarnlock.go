package typescript

import (
	"bufio"
	"bytes"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const yarnLockFile = "yarn.lock"

// yarnClassicHeader is the comment yarn 1 writes at the top of every
// lockfile, and the one thing that tells its format from berry's.
const yarnClassicHeader = "# yarn lockfile v1"

// YarnLockDependencies is every package a `yarn.lock`'s content resolved,
// mapped to the versions resolved for it, the origin each (name, version)
// pin was fetched from, and its provenance.
//
// yarn writes two incompatible formats under one file name: yarn 1's own
// line format, marked by a `# yarn lockfile v1` comment, and berry's YAML,
// marked by a `__metadata:` entry. Content carrying neither marker is an
// error rather than a guess at one.
func YarnLockDependencies(content []byte) (map[string][]string, map[[2]string]string, map[[2]string]string, error) {
	if yarnClassic(content) {
		return yarnClassicDependencies(content)
	}
	return yarnBerryDependencies(content)
}

// yarnClassic reports whether the comment block opening the content carries
// yarn 1's header.
func yarnClassic(content []byte) bool {
	sc := bufio.NewScanner(bytes.NewReader(content))
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "#") {
			return false
		}
		if line == yarnClassicHeader {
			return true
		}
	}
	return false
}

// yarnClassicEntry is one yarn 1 entry: the descriptors its header lists and
// the fields it states at the top level.
type yarnClassicEntry struct {
	line        int
	descriptors []string
	fields      map[string]string
}

// yarnClassicDependencies reads yarn 1's line format: an unindented header
// listing an entry's descriptors and ending in `:`, two-space fields of
// `key value` or `key:` opening a block, and four-space lines inside that
// block. Any other line shape is an error, because a line misread here is a
// package missed.
//
// The origin is the entry's `resolved` URL, which names the tarball and its
// hash or the git commit the bytes came from; the provenance is that URL's
// fetchProvenance.
func yarnClassicDependencies(content []byte) (map[string][]string, map[[2]string]string, map[[2]string]string, error) {
	var entries []*yarnClassicEntry
	var current *yarnClassicEntry
	inBlock := false
	sc := bufio.NewScanner(bytes.NewReader(content))
	sc.Buffer(nil, 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimRight(sc.Text(), "\r")
		switch {
		case strings.TrimSpace(line) == "":
			continue
		case strings.HasPrefix(line, "#"):
			continue
		case strings.HasPrefix(line, "      "), strings.HasPrefix(line, "\t"):
			return nil, nil, nil, fmt.Errorf("%s:%d: unexpected line shape %q", yarnLockFile, n, line)
		case strings.HasPrefix(line, "    "):
			if !inBlock {
				return nil, nil, nil, fmt.Errorf("%s:%d: nested line outside a block", yarnLockFile, n)
			}
			if _, _, err := yarnClassicPair(line[4:]); err != nil {
				return nil, nil, nil, fmt.Errorf("%s:%d: %w", yarnLockFile, n, err)
			}
		case strings.HasPrefix(line, "  "):
			if current == nil || strings.HasPrefix(line, "   ") {
				return nil, nil, nil, fmt.Errorf("%s:%d: unexpected line shape %q", yarnLockFile, n, line)
			}
			body := line[2:]
			if key, rest, ok := strings.Cut(body, ":"); ok && rest == "" && !strings.ContainsAny(key, " \"") {
				inBlock = true
				continue
			}
			inBlock = false
			key, value, err := yarnClassicPair(body)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("%s:%d: %w", yarnLockFile, n, err)
			}
			if _, dup := current.fields[key]; dup {
				return nil, nil, nil, fmt.Errorf("%s:%d: field %q stated twice", yarnLockFile, n, key)
			}
			current.fields[key] = value
		default:
			header, ok := strings.CutSuffix(line, ":")
			if !ok {
				return nil, nil, nil, fmt.Errorf("%s:%d: unexpected line shape %q", yarnLockFile, n, line)
			}
			descriptors, err := yarnClassicList(header)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("%s:%d: %w", yarnLockFile, n, err)
			}
			current = &yarnClassicEntry{line: n, descriptors: descriptors, fields: map[string]string{}}
			entries = append(entries, current)
			inBlock = false
		}
	}
	if err := sc.Err(); err != nil {
		return nil, nil, nil, fmt.Errorf("reading %s: %w", yarnLockFile, err)
	}
	pins := newLockPins()
	for _, e := range entries {
		name, err := yarnEntryName(e.descriptors)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("%s:%d: %w", yarnLockFile, e.line, err)
		}
		version := e.fields["version"]
		if version == "" {
			return nil, nil, nil, fmt.Errorf("%s:%d: %s states no version", yarnLockFile, e.line, name)
		}
		pins.add(name, version, e.fields["resolved"], fetchProvenance(e.fields["resolved"], name, version))
	}
	versions, origins, provenance := pins.result()
	return versions, origins, provenance, nil
}

// yarnEntryName is the one package every descriptor in a classic entry
// names, and an error when they name different packages or none. An
// `alias@npm:real@range` descriptor names the real package, because that is
// whose bytes are installed.
func yarnEntryName(descriptors []string) (string, error) {
	name := ""
	for _, d := range descriptors {
		n, rest, ok := splitDescriptor(d)
		if !ok {
			return "", fmt.Errorf("descriptor %q names no package", d)
		}
		if aliased, isAlias := strings.CutPrefix(rest, "npm:"); isAlias {
			if target, _, ok := splitDescriptor(aliased); ok {
				n = target
			}
		}
		if name != "" && n != name {
			return "", fmt.Errorf("one entry names both %s and %s", name, n)
		}
		name = n
	}
	if name == "" {
		return "", fmt.Errorf("entry lists no descriptor")
	}
	return name, nil
}

// yarnClassicPair splits a `key value` line, either side quoted or bare.
func yarnClassicPair(s string) (string, string, error) {
	key, rest, err := yarnClassicToken(s)
	if err != nil {
		return "", "", err
	}
	if !strings.HasPrefix(rest, " ") {
		return "", "", fmt.Errorf("%q is not a key and a value", s)
	}
	value, rest, err := yarnClassicToken(rest[1:])
	if err != nil {
		return "", "", err
	}
	if rest != "" {
		return "", "", fmt.Errorf("%q carries text past its value", s)
	}
	return key, value, nil
}

// yarnClassicList splits an entry header's comma-separated descriptors.
func yarnClassicList(s string) ([]string, error) {
	var out []string
	for {
		item, rest, err := yarnClassicListItem(s)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
		if rest == "" {
			return out, nil
		}
		next, ok := strings.CutPrefix(rest, ", ")
		if !ok {
			return nil, fmt.Errorf("header %q is not a descriptor list", s)
		}
		s = next
	}
}

// yarnClassicListItem is one header descriptor: a quoted string, or bare
// text up to the next comma.
func yarnClassicListItem(s string) (string, string, error) {
	if strings.HasPrefix(s, `"`) {
		return yarnClassicToken(s)
	}
	end := strings.Index(s, ",")
	if end < 0 {
		end = len(s)
	}
	item := s[:end]
	if item == "" || strings.ContainsAny(item, ` "`) {
		return "", "", fmt.Errorf("descriptor %q is not one this reads", item)
	}
	return item, s[end:], nil
}

// yarnClassicToken is a quoted string or bare text up to the next space, and
// what follows it.
func yarnClassicToken(s string) (string, string, error) {
	if !strings.HasPrefix(s, `"`) {
		end := strings.Index(s, " ")
		if end < 0 {
			end = len(s)
		}
		if end == 0 || strings.Contains(s[:end], `"`) {
			return "", "", fmt.Errorf("%q is not a token this reads", s)
		}
		return s[:end], s[end:], nil
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			unquoted, err := strconv.Unquote(s[:i+1])
			if err != nil {
				return "", "", fmt.Errorf("%q is not a quoted string: %w", s[:i+1], err)
			}
			return unquoted, s[i+1:], nil
		}
	}
	return "", "", fmt.Errorf("%q opens a quote it never closes", s)
}

// yarnBerryEntry is the part of one berry entry a comparison and the closure
// walk read. The `__metadata` entry decodes into the same shape, its Version
// being the lockfile format's.
//
// PeerDependencies are ranges some other package's dependency satisfies, so no
// entry is keyed by one, and that other package can be the root or a sibling a
// member's closure never reaches.
type yarnBerryEntry struct {
	Version          string            `yaml:"version"`
	Resolution       string            `yaml:"resolution"`
	Checksum         string            `yaml:"checksum"`
	Conditions       string            `yaml:"conditions"`
	Dependencies     map[string]string `yaml:"dependencies"`
	DependenciesMeta map[string]struct {
		Optional bool `yaml:"optional"`
	} `yaml:"dependenciesMeta"`
	PeerDependencies map[string]string `yaml:"peerDependencies"`
}

// yarnBerryFormats are the `__metadata.version` values written by yarn 2
// through 4, whose entries all state `version`, `resolution` and `checksum`
// in the shape read here. Any other value is refused, because a format this
// does not know may state a package in a shape it would misread.
var yarnBerryFormats = map[string]bool{"4": true, "5": true, "6": true, "7": true, "8": true, "10": true}

// yarnBerryEntries decodes berry's YAML into its entries by key, without
// `__metadata`. Content with no `__metadata`, a format outside
// yarnBerryFormats, an entry with no resolution naming a package, and an entry
// outside the repository that states no version are errors.
func yarnBerryEntries(content []byte) (map[string]yarnBerryEntry, error) {
	var lock map[string]yarnBerryEntry
	if err := yaml.Unmarshal(content, &lock); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", yarnLockFile, err)
	}
	metadata, ok := lock["__metadata"]
	if !ok {
		return nil, fmt.Errorf("%s: neither a yarn 1 lockfile nor a berry lockfile with __metadata", yarnLockFile)
	}
	if !yarnBerryFormats[metadata.Version] {
		return nil, fmt.Errorf("%s: __metadata.version %q is not one this reads (4 to 8, or 10)", yarnLockFile, metadata.Version)
	}
	delete(lock, "__metadata")
	for key, e := range lock {
		_, reference, ok := splitDescriptor(e.Resolution)
		if !ok {
			return nil, fmt.Errorf("%s: entry %q has no resolution naming a package", yarnLockFile, key)
		}
		if e.Version == "" && !strings.HasPrefix(reference, "workspace:") {
			return nil, fmt.Errorf("%s: entry %q states no version", yarnLockFile, key)
		}
	}
	return lock, nil
}

// yarnBerryDependencies reads berry's YAML. Each entry's package comes from
// its `resolution` locator rather than its descriptors, so an `npm:` alias
// names the package actually installed and a `patch:` names the package it
// patches. A `workspace:` locator is the repository's own code and is not a
// dependency.
//
// The origin is the locator with the entry's checksum appended: the locator
// says where the bytes come from, and the checksum is the only thing in the
// file that moves when the same locator serves different bytes. A yarn
// upgrade that changes the cache key changes every checksum, which reads as
// every package's origin moving. The provenance is berryProvenance's.
func yarnBerryDependencies(content []byte) (map[string][]string, map[[2]string]string, map[[2]string]string, error) {
	lock, err := yarnBerryEntries(content)
	if err != nil {
		return nil, nil, nil, err
	}
	pins := newLockPins()
	for _, e := range lock {
		name, reference, _ := splitDescriptor(e.Resolution)
		if strings.HasPrefix(reference, "workspace:") {
			continue
		}
		origin := e.Resolution
		if e.Checksum != "" {
			origin += " " + e.Checksum
		}
		pins.add(name, e.Version, origin, berryProvenance(name, e.Version, reference))
	}
	versions, origins, provenance := pins.result()
	return versions, origins, provenance, nil
}

// berryProvenance is where a berry locator's reference fetches the package
// from, stated so that a version bump leaves it alone: `npm:` for the
// configured registry, or `npm:` and the archive's fetchProvenance when an
// `__archiveUrl` parameter names the archive fetched instead; a URL's
// fetchProvenance; a `patch:` as `patch:`, the provenance of the locator it
// patches, `#` and the patch source it applies, without the `::` parameters
// that restate the version; and any other protocol — `github:`, `file:`,
// `link:` — as the reference without its `#` fragment. A reference naming no
// protocol, an `npm:` parameter this does not know, and patches nested deeper
// than berryPatchDepth keep their whole text, so any change to them still
// reads as a move.
func berryProvenance(name, version, reference string) string {
	prefix, suffix := "", ""
	current := reference
	for range berryPatchDepth {
		protocol, rest, ok := strings.Cut(current, ":")
		if !ok {
			return "unparsed " + reference
		}
		switch {
		case protocol == "npm":
			_, params, ok := strings.Cut(rest, "::")
			if !ok {
				return prefix + "npm:" + suffix
			}
			values, err := url.ParseQuery(params)
			archive := values.Get("__archiveUrl")
			if err != nil || len(values) != 1 || len(values["__archiveUrl"]) != 1 || archive == "" {
				return prefix + current + suffix
			}
			return prefix + "npm:" + fetchProvenance(archive, name, version) + suffix
		case protocol == "patch":
			inner, fragment, _ := strings.Cut(rest, "#")
			source, _, _ := strings.Cut(fragment, "::")
			var err error
			if inner, err = url.PathUnescape(inner); err != nil {
				return "unparsed " + reference
			}
			if source, err = url.PathUnescape(source); err != nil {
				return "unparsed " + reference
			}
			var ok bool
			if name, current, ok = splitDescriptor(inner); !ok {
				return "unparsed " + reference
			}
			prefix += "patch:"
			suffix = "#" + source + suffix
			continue
		case strings.HasPrefix(rest, "//"):
			return prefix + fetchProvenance(current, name, version) + suffix
		}
		trimmed, _, _ := strings.Cut(current, "#")
		return prefix + trimmed + suffix
	}
	return "unparsed " + reference
}

// berryPatchDepth bounds how many locators berryProvenance unwraps: a patch
// of a patch is already rare, and a lockfile nesting them past this is read
// as unparsed rather than walked one level at a time.
const berryPatchDepth = 4
