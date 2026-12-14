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
