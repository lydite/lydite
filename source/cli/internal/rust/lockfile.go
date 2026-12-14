package rust

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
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
	// unreadable is the first stanza that names a package and whose name,
	// version or source value could not be read, and nil when every one could.
	// The advisory lookups ignore it; LockDependencies refuses on it.
	unreadable error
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

// parseCargoLock reads a lockfile's content, whichever tree it came from. The
// base side of a comparison is `git show`n rather than checked out, so the
// parser takes bytes and never a path.
//
// A stanza is committed on the marker that starts the next one, or at end of
// input, rather than as soon as its version line is seen: `source` follows
// `version` in cargo's own field order, and reading it needs the name and
// version this stanza already named to still be in hand.
func parseCargoLock(data []byte) *cargoLock {
	l := &cargoLock{lines: map[[2]string]int{}, sources: map[[2]string]string{}}
	var name, version, source string
	var nameLine int
	unreadable := func(n int, field string) {
		if l.unreadable == nil {
			l.unreadable = fmt.Errorf("line %d: a package's %s is not a value lydite reads", n, field)
		}
	}
	commit := func() {
		if nameLine != 0 && version == "" {
			unreadable(nameLine, "version")
		}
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
			var ok bool
			name, ok = tomlValue(line)
			nameLine = n + 1
			if !ok || name == "" {
				unreadable(n+1, "name")
			}
		case strings.HasPrefix(line, "version = ") && nameLine != 0:
			var ok bool
			if version, ok = tomlValue(line); !ok || version == "" {
				unreadable(n+1, "version")
			}
		case strings.HasPrefix(line, "source = ") && nameLine != 0:
			var ok bool
			if source, ok = tomlValue(line); !ok {
				unreadable(n+1, "source")
			}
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
	if end < 0 {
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
// versions pinned for it, the `source` field recorded for each (name,
// version) pin, and that source's provenance (sourceProvenance).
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
// A stanza naming a package whose name, version or source cannot be read is
// an error rather than a stanza skipped: skipping it measures a partial set,
// and a crate cargo resolves would be missing from the comparison.
func LockDependencies(content []byte) (map[string][]string, map[[2]string]string, map[[2]string]string, error) {
	l := parseCargoLock(content)
	if l.unreadable != nil {
		return nil, nil, nil, l.unreadable
	}
	out := map[string][]string{}
	provenance := map[[2]string]string{}
	for key := range l.lines {
		name, version := key[0], key[1]
		if !slices.Contains(out[name], version) {
			out[name] = append(out[name], version)
		}
		if p := sourceProvenance(l.sources[key]); p != "" {
			provenance[key] = p
		}
	}
	return out, l.sources, provenance, nil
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
