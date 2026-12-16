package rust

import (
	"fmt"
	"testing"
)

func TestTomlString(t *testing.T) {
	cases := []struct{ in, want string }{
		{`name = "time"`, "time"},
		{`version = "0.1.44"`, "0.1.44"},
		{`name = ""`, ""},
		// Anything that is not a quoted value records nothing, which keeps a
		// lockfile entry lydite does not understand from being filed under a
		// name it does not have.
		{`name = time`, ""},
		{`name = "unterminated`, ""},
		{`no separator here`, ""},
		{`name =`, ""},
	}
	for _, tc := range cases {
		if got := tomlString(tc.in); got != tc.want {
			t.Errorf("tomlString(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTomlStringAtTheShortestQuotedValue(t *testing.T) {
	// `""` is two characters and a legitimate empty value; anything shorter
	// cannot carry both quotes. The boundary is what separates a value lydite
	// reads from one it refuses.
	if got := tomlString(`name = ""`); got != "" {
		t.Errorf("tomlString(`name = \"\"`) = %q, want the empty value", got)
	}
	// One quote is not a quoted value, and must not be read as one.
	if got := tomlString(`name = "`); got != "" {
		t.Errorf("tomlString(`name = \"`) = %q, want nothing", got)
	}
}

// A source's provenance is the registry or git remote with nothing that pins
// it to one commit, and keeps every other query key.
func TestSourceProvenance(t *testing.T) {
	for source, want := range map[string]string{
		"": "",
		"registry+https://github.com/rust-lang/crates.io-index":     "registry+https://github.com/rust-lang/crates.io-index",
		"sparse+https://index.crates.io/":                           "sparse+https://index.crates.io/",
		"git+https://github.com/rust-cli/anstyle#abc123":            "git+https://github.com/rust-cli/anstyle",
		"git+https://github.com/rust-cli/anstyle?rev=abc#abc123":    "git+https://github.com/rust-cli/anstyle",
		"git+https://github.com/rust-cli/anstyle?tag=v1&x=y#abc123": "git+https://github.com/rust-cli/anstyle?x=y",
		"git+https://github.com/rust-cli/anstyle?branch=main#abc":   "git+https://github.com/rust-cli/anstyle",
	} {
		if got := sourceProvenance(source); got != want {
			t.Errorf("sourceProvenance(%q) = %q, want %q", source, got, want)
		}
	}
}

// A basic string may be followed by a TOML comment, and an escaped quote
// does not close it; anything else after the closing quote is no value.
func TestTomlStringReadsAValueFollowedByAComment(t *testing.T) {
	for in, want := range map[string]string{
		`version = "1.2.3" # pinned`:          "1.2.3",
		`version = "1.2.3"#pinned`:            "1.2.3",
		`source = "registry+https://x"   # c`: "registry+https://x",
		`name = "a\"b" # c`:                   `a"b`,
		`version = "1.2.3" trailing`:          "",
	} {
		if got := tomlString(in); got != want {
			t.Errorf("tomlString(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLockDependenciesReadsAStanzaWhoseValuesCarryComments(t *testing.T) {
	content := "[[package]]\nname = \"serde\" # c\nversion = \"1.0.200\" # c\nsource = \"registry+https://github.com/rust-lang/crates.io-index\" # c\n"
	versions, origins, _, err := LockDependencies([]byte(content))
	if err != nil {
		t.Fatalf("LockDependencies: %v", err)
	}
	if len(versions["serde"]) != 1 || versions["serde"][0] != "1.0.200" {
		t.Errorf("versions = %v, want serde at 1.0.200", versions)
	}
	if origins[[2]string{"serde", "1.0.200"}] != "registry+https://github.com/rust-lang/crates.io-index" {
		t.Errorf("origins = %v, want the registry source", origins)
	}
}

// A stanza naming a package lydite cannot read in full is an error, never a
// stanza dropped from the measured set.
func TestLockDependenciesRefusesAStanzaItCannotRead(t *testing.T) {
	for name, content := range map[string]string{
		"unreadable version": "[[package]]\nname = \"serde\"\nversion = 1.0.200\n",
		"missing version":    "[[package]]\nname = \"serde\"\n\n[[package]]\nname = \"time\"\nversion = \"0.3.0\"\n",
		"unreadable name":    "[[package]]\nname = serde\nversion = \"1.0.200\"\n",
		"unreadable source":  "[[package]]\nname = \"serde\"\nversion = \"1.0.200\"\nsource = \"registry+x\" junk\n",
		"no version":         "[[package]]\nname = \"serde\"\n",
		"empty name":         "[[package]]\nname = \"\"\nversion = \"1.0.200\"\n",
		"non-string version": "[[package]]\nname = \"serde\"\nversion = 1\n",
		"non-string source":  "[[package]]\nname = \"serde\"\nversion = \"1.0.200\"\nsource = 1\n",
		"capitalised key":    "[[package]]\nName = \"serde\"\nversion = \"1.0.200\"\n",
		"package not tables": "package = \"serde\"\n",
		"invalid toml":       "[[package]\nname = \"serde\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			if versions, _, _, err := LockDependencies([]byte(content)); err == nil {
				t.Errorf("LockDependencies = %v, want an error", versions)
			}
		})
	}
}

// Every spelling TOML allows for a stanza is read, not only cargo's own
// layout: a stanza a line scanner misses would leave its crate out of the
// measured set.
func TestLockDependenciesReadsEveryTOMLSpellingOfAStanza(t *testing.T) {
	for name, content := range map[string]string{
		"no spaces around =":   "[[package]]\nname=\"serde\"\nversion=\"1.0.200\"\n",
		"comment after header": "[[package]] # c\nname = \"serde\"\nversion = \"1.0.200\"\n",
		"extra spaces":         "[[package]]\nname  =  \"serde\"\nversion   = \"1.0.200\"\n",
		"literal strings":      "[[package]]\nname = 'serde'\nversion = '1.0.200'\n",
		"quoted keys":          "[[package]]\n\"name\" = \"serde\"\n'version' = \"1.0.200\"\n",
		"spaced header":        "[[ package ]]\nname = \"serde\"\nversion = \"1.0.200\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			versions, _, _, err := LockDependencies([]byte(content))
			if err != nil {
				t.Fatalf("LockDependencies: %v", err)
			}
			if len(versions["serde"]) != 1 || versions["serde"][0] != "1.0.200" {
				t.Errorf("versions = %v, want serde at 1.0.200", versions)
			}
		})
	}
}

// Two stanzas of one crate are two versions, a workspace member's absent
// source is recorded as empty, and a pin's provenance drops its commit.
func TestLockDependenciesRecordsEveryPinAndItsSource(t *testing.T) {
	content := `[[package]]
name = "rand"
version = "0.8.5"
source = "registry+https://github.com/rust-lang/crates.io-index"

[[package]]
name = "rand"
version = "0.9.0"
source = "git+https://github.com/rust-random/rand?rev=abc#abc"

[[package]]
name = "app"
version = "0.1.0"
`
	versions, origins, provenance, err := LockDependencies([]byte(content))
	if err != nil {
		t.Fatalf("LockDependencies: %v", err)
	}
	if got := versions["rand"]; len(got) != 2 || got[0] != "0.8.5" || got[1] != "0.9.0" {
		t.Errorf("versions[rand] = %v, want 0.8.5 and 0.9.0", got)
	}
	if source, ok := origins[[2]string{"app", "0.1.0"}]; !ok || source != "" {
		t.Errorf("origins[app] = %q, %v, want an empty recorded source", source, ok)
	}
	if got := provenance[[2]string{"rand", "0.9.0"}]; got != "git+https://github.com/rust-random/rand" {
		t.Errorf("provenance[rand 0.9.0] = %q", got)
	}
	if _, ok := provenance[[2]string{"app", "0.1.0"}]; ok {
		t.Errorf("provenance = %v, want none for a workspace member", provenance)
	}
}

// Two stanzas of one name and version from two sources state both, so the
// second stanza's source moving changes the pin's origin and provenance.
func TestLockDependenciesRecordsEverySourceOfOnePin(t *testing.T) {
	const lock = `[[package]]
name = "foo"
version = "1.0.0"
source = "git+https://github.com/a/foo?rev=1#1"

[[package]]
name = "foo"
version = "1.0.0"
source = "%s"
`
	key := [2]string{"foo", "1.0.0"}
	baseVersions, baseOrigins, baseProvenance, err := LockDependencies(fmt.Appendf(nil, lock, "git+https://github.com/b/foo?rev=2#2"))
	if err != nil {
		t.Fatalf("LockDependencies: %v", err)
	}
	if got := baseVersions["foo"]; len(got) != 1 || got[0] != "1.0.0" {
		t.Errorf("versions[foo] = %v, want 1.0.0 once", got)
	}
	if want := "git+https://github.com/a/foo\ngit+https://github.com/b/foo"; baseProvenance[key] != want {
		t.Errorf("provenance = %q, want %q", baseProvenance[key], want)
	}
	_, headOrigins, headProvenance, err := LockDependencies(fmt.Appendf(nil, lock, "git+https://evil.example/foo?rev=2#2"))
	if err != nil {
		t.Fatalf("LockDependencies: %v", err)
	}
	if baseOrigins[key] == headOrigins[key] {
		t.Errorf("origin %q is unchanged by the second stanza's source moving", baseOrigins[key])
	}
	if baseProvenance[key] == headProvenance[key] {
		t.Errorf("provenance %q is unchanged by the second stanza's source moving", baseProvenance[key])
	}
}

// tomlValue answers whether the line held a string, and the empty string for a
// line holding none.
func TestTomlValueReportsWhetherTheLineHeldAString(t *testing.T) {
	for line, want := range map[string]struct {
		value string
		ok    bool
	}{
		`name = "x"`:        {"x", true},
		`name = ""`:         {"", true},
		`name = "x" # note`: {"x", true},
		`name = "a\"b"`:     {`a"b`, true},
		`name`:              {},
		`name = 3`:          {},
		`name = "x`:         {},
		`name = "x" y`:      {},
		`name = "\q"`:       {},
	} {
		if value, ok := tomlValue(line); value != want.value || ok != want.ok {
			t.Errorf("tomlValue(%q) = %q, %v; want %q, %v", line, value, ok, want.value, want.ok)
		}
	}
}

// Sources of one crate version are listed sorted, and so are their
// provenances, however the lockfile orders its stanzas.
func TestLockDependenciesSortsSourcesAndProvenance(t *testing.T) {
	stanza := func(source string) string {
		return "[[package]]\nname = \"c\"\nversion = \"1.0.0\"\nsource = \"" + source + "\"\n\n"
	}
	_, origins, provenance, err := LockDependencies([]byte("version = 4\n\n" + stanza("git+https://h/a?tag=v1#c2") + stanza("git+https://h/a-b#c1")))
	if err != nil {
		t.Fatal(err)
	}
	key := [2]string{"c", "1.0.0"}
	if want := "git+https://h/a-b#c1\ngit+https://h/a?tag=v1#c2"; origins[key] != want {
		t.Errorf("origins = %q, want %q", origins[key], want)
	}
	if want := "git+https://h/a\ngit+https://h/a-b"; provenance[key] != want {
		t.Errorf("provenance = %q, want %q", provenance[key], want)
	}
}

// A package list may be absent or written as an inline array of tables.
func TestLockDependenciesReadsAbsentAndInlinePackageLists(t *testing.T) {
	versions, _, _, err := LockDependencies([]byte("version = 4\n"))
	if err != nil || len(versions) != 0 {
		t.Errorf("no packages: %v, %v", versions, err)
	}
	versions, _, _, err = LockDependencies([]byte("package = [{name = \"c\", version = \"1.0.0\"}]\n"))
	if err != nil || fmt.Sprint(versions) != "map[c:[1.0.0]]" {
		t.Errorf("inline packages: %v, %v", versions, err)
	}
	if _, _, _, err := LockDependencies([]byte("package = [1]\n")); err == nil {
		t.Error("an inline package that is no table was read")
	}
}
