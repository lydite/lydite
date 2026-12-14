package rust

import "testing"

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
	} {
		t.Run(name, func(t *testing.T) {
			if versions, _, _, err := LockDependencies([]byte(content)); err == nil {
				t.Errorf("LockDependencies = %v, want an error", versions)
			}
		})
	}
}
