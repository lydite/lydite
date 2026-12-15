package rust

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// cargoLockFile is the name cargo's lockfile carries, and the file a
// dependency advisory against a crate is located in.
//
// The lockfile rather than Cargo.toml, because that is the file naming the
// resolved version an advisory is actually against: a manifest saying
// `time = "0.1"` names no version an advisory record can be matched to, and a
// transitive crate no manifest mentions at all is in the lockfile by
// construction. It is also the file the one clearing edit lands in — a
// `cargo update -p` writes the lockfile and leaves the manifest alone.
const cargoLockFile = "Cargo.lock"

// cargoLock is a lockfile read for the lines its packages are named on.
//
// A `[[package]]` stanza is unique per (name, version), so locating a crate is
// an exact lookup rather than a search: two versions of one crate are two
// stanzas, and an advisory against one must not land on the other's line.
type cargoLock struct {
	// lines maps a crate's name and version to the one-based line its stanza
	// names it on.
	lines map[[2]string]int
	// sources maps a crate's name and version to the stanza's `source` field
	// — a registry, a git remote, or empty for a workspace member, which the
	// format leaves the key out of entirely.
	sources map[[2]string]string
}

// readCargoLock reads dir's lockfile, answering an empty one when it cannot.
//
// An unreadable lockfile costs every advisory its line and no advisory its
// existence, which is the trade finding.Source already makes: the gate has
// found what it found, and a claim with no line belongs in the standing
// comment rather than nowhere.
func readCargoLock(dir string) *cargoLock {
	data, err := os.ReadFile(filepath.Join(dir, cargoLockFile)) // #nosec G304 -- dir is a declared component's directory
	if err != nil {
		return &cargoLock{lines: map[[2]string]int{}, sources: map[[2]string]string{}}
	}
	return parseCargoLock(data)
}

// parseCargoLock reads a lockfile's content for the lines its packages are
// named on, whichever tree it came from. The base side of a comparison is `git
// show`n rather than checked out, so the parser takes bytes and never a path.
// It reads cargo's own layout line by line and skips a stanza it does not
// recognise, which costs an advisory its line and nothing else; the dependency
// set is LockDependencies', which decodes the content as TOML instead.
//
// A stanza is committed on the marker that starts the next one, or at end of
// input, rather than as soon as its version line is seen: `source` follows
// `version` in cargo's own field order, and reading it needs the name and
// version this stanza already named to still be in hand.
func parseCargoLock(data []byte) *cargoLock {
	l := &cargoLock{lines: map[[2]string]int{}, sources: map[[2]string]string{}}
	var name, version, source string
	var nameLine int
	commit := func() {
		if name == "" || version == "" {
			return
		}
		key := [2]string{name, version}
		if _, seen := l.lines[key]; !seen {
			l.lines[key] = nameLine
			l.sources[key] = source
		}
	}
	for n, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "[[package]]":
			commit()
			name, version, source, nameLine = "", "", "", 0
		case strings.HasPrefix(line, "name = "):
			// The name's line and not the version's: it is the line a reader
			// recognises the crate on, and the one a diff against a bump
			// shows the stanza changing at.
			name = tomlString(line)
			nameLine = n + 1
		case strings.HasPrefix(line, "version = ") && nameLine != 0:
			version = tomlString(line)
		case strings.HasPrefix(line, "source = ") && nameLine != 0:
			source = tomlString(line)
		}
	}
	commit()
	return l
}

// tomlString is the quoted value of a `key = "value"` line, and empty for
// anything else, which keeps a lockfile entry lydite does not understand from
// being recorded under a name it does not have.
func tomlString(line string) string {
	value, _ := tomlValue(line)
	return value
}

// tomlValue is the basic string a `key = "value"` line holds, and whether the
// line holds one. The string may be followed by whitespace and a `# comment`
// and nothing else; its escapes are honoured both in finding where it closes
// and in the value answered.
func tomlValue(line string) (string, bool) {
	_, value, ok := strings.Cut(line, "=")
	if !ok {
		return "", false
	}
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, `"`) {
		return "", false
	}
	end := -1
	for i := 1; i < len(value); i++ {
		if value[i] == '\\' {
			i++
			continue
		}
		if value[i] == '"' {
			end = i
			break
		}
	}
	if end < 0 { // [lydite:exclude_from_mutation][the scan starts at index 1, so end is never 0]
		return "", false
	}
	if rest := strings.TrimSpace(value[end+1:]); rest != "" && !strings.HasPrefix(rest, "#") {
		return "", false
	}
	unquoted, err := strconv.Unquote(value[:end+1])
	if err != nil {
		return "", false
	}
	return unquoted, true
}

// Line is the lockfile line naming the crate at that version, or zero when the
// lockfile does not name it.
//
// Zero is reported as zero rather than guessed at: after a finding became a
// review thread, a guessed line is a thread on code that has nothing to do
// with the advisory, on a pull request whose author cannot act on it.
func (l *cargoLock) Line(name, version string) int { return l.lines[[2]string{name, version}] }

// LockDependencies is every crate a `Cargo.lock`'s content pins, mapped to the
// versions pinned for it, the `source` fields recorded for each (name,
// version) pin, and those sources' provenance (sourceProvenance). A pin cargo
// resolves from more than one source — two stanzas of one name and version
// from two git remotes — states every distinct source, and every distinct
// non-empty provenance, sorted and joined by newlines: recording only the
// first would let the second stanza's source move unmeasured.
//
// The versions are a list because a lockfile legitimately pins two of one
// crate — a graph resolving `rand` at both 0.8 and 0.9 writes two stanzas —
// and collapsing them to one would report a version pair that moved where
// nothing did. The source is returned alongside rather than folded into the
// version, because a stanza keeping its name and version while its `source`
// moves to a different registry or git remote is a different crate wearing
// the same label — a comparison keyed on name and version alone would call
// that no change at all.
//
// The content is decoded as TOML rather than scanned for cargo's own layout,
// so every spelling TOML allows for a stanza — spacing, a comment after the
// header, a quoted key, a literal string — is read. A `package` entry whose
// name or version is not a non-empty string, or whose source is present and
// not a string, is an error rather than an entry skipped: skipping it measures
// a partial set, and a crate cargo resolves would be missing from the
// comparison. Keys are matched exactly, so a `Name` is not a `name`.
func LockDependencies(content []byte) (map[string][]string, map[[2]string]string, map[[2]string]string, error) {
	var doc map[string]any
	if _, err := toml.Decode(string(content), &doc); err != nil {
		return nil, nil, nil, err
	}
	packages, err := lockPackages(doc["package"])
	if err != nil {
		return nil, nil, nil, err
	}
	out := map[string][]string{}
	sources := map[[2]string][]string{}
	for i, pkg := range packages {
		name, nameOK := pkg["name"].(string)
		version, versionOK := pkg["version"].(string)
		if !nameOK || name == "" || !versionOK || version == "" {
			return nil, nil, nil, fmt.Errorf("package %d: its name and version are not both non-empty strings", i)
		}
		source := ""
		if raw, present := pkg["source"]; present {
			s, ok := raw.(string)
			if !ok {
				return nil, nil, nil, fmt.Errorf("package %d (%s %s): its source is not a string", i, name, version)
			}
			source = s
		}
		key := [2]string{name, version}
		if _, seen := sources[key]; !seen {
			out[name] = append(out[name], version)
		}
		sources[key] = append(sources[key], source)
	}
	origins := map[[2]string]string{}
	provenance := map[[2]string]string{}
	for key, all := range sources {
		slices.Sort(all)
		origins[key] = strings.Join(slices.Compact(all), "\n")
		var provs []string
		for _, source := range all {
			if p := sourceProvenance(source); p != "" {
				provs = append(provs, p)
			}
		}
		if len(provs) > 0 {
			slices.Sort(provs)
			provenance[key] = strings.Join(slices.Compact(provs), "\n")
		}
	}
	return out, origins, provenance, nil
}

// lockPackages is a decoded lockfile's `package` value as its tables: none
// when the key is absent, and an error when it is anything but an array of
// tables.
func lockPackages(raw any) ([]map[string]any, error) {
	switch v := raw.(type) {
	case nil:
		return nil, nil
	case []map[string]any:
		return v, nil
	case []any:
		packages := make([]map[string]any, len(v))
		for i, element := range v {
			table, ok := element.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("package %d is not a table", i)
			}
			packages[i] = table
		}
		return packages, nil
	default:
		return nil, fmt.Errorf("package is not an array of tables")
	}
}

// sourceProvenance is a `source` field without what pins it to one commit:
// the `#<commit>` fragment and a `?rev=`, `?tag=` or `?branch=` query. What
// is left — `registry+<index>`, `sparse+<index>`, `git+<remote>` — is where
// the crate is fetched from, which a version bump leaves alone.
func sourceProvenance(source string) string {
	source, _, _ = strings.Cut(source, "#")
	base, query, ok := strings.Cut(source, "?")
	if !ok {
		return source
	}
	var kept []string
	for _, pair := range strings.Split(query, "&") {
		key, _, _ := strings.Cut(pair, "=")
		if key != "rev" && key != "tag" && key != "branch" {
			kept = append(kept, pair)
		}
	}
	if len(kept) == 0 {
		return base
	}
	return base + "?" + strings.Join(kept, "&")
}
