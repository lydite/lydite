package typescript

import (
	"slices"
	"strings"
	"testing"
)

const pnpmLock = `lockfileVersion: '9.0'

importers:

  .:
    dependencies:
      react-dom:
        specifier: ^18.2.0
        version: 18.2.0(react@18.2.0)
      shared:
        specifier: workspace:*
        version: link:../shared

packages:

  '@scope/util@2.1.0':
    resolution: {integrity: sha512-a}

  left-pad@https://example.com/left-pad-1.3.0.tgz:
    resolution: {tarball: https://example.com/left-pad-1.3.0.tgz}
    version: 1.3.0

  react-dom@18.2.0:
    resolution: {integrity: sha512-b}

  react@18.2.0:
    resolution: {integrity: sha512-c}

  tiny@git+https://github.com/example/tiny.git#abc123:
    resolution: {commit: abc123, repo: https://github.com/example/tiny.git, type: git}
    version: 0.1.0

snapshots:

  '@scope/util@2.1.0': {}

  left-pad@https://example.com/left-pad-1.3.0.tgz: {}

  react-dom@18.2.0(react@18.2.0):
    dependencies:
      react: 18.2.0

  react@18.2.0: {}

  tiny@git+https://github.com/example/tiny.git#abc123: {}
`

// Every package entry is read once, by its own name: a scoped name keeps its
// scope, a peer-suffixed snapshot is the package it names, a tarball or git
// key takes its version from the entry, and a linked workspace member is no
// package at all.
func TestPnpmLockDependenciesReadsEveryPackage(t *testing.T) {
	versions, origins, _, err := PnpmLockDependencies([]byte(pnpmLock))
	if err != nil {
		t.Fatalf("PnpmLockDependencies: %v", err)
	}
	want := map[string][]string{
		"@scope/util": {"2.1.0"},
		"left-pad":    {"1.3.0"},
		"react":       {"18.2.0"},
		"react-dom":   {"18.2.0"},
		"tiny":        {"0.1.0"},
	}
	if len(versions) != len(want) {
		t.Fatalf("versions = %v, want %v", versions, want)
	}
	for name, vs := range want {
		if !slices.Equal(versions[name], vs) {
			t.Errorf("%s = %v, want %v", name, versions[name], vs)
		}
	}
	for pin, origin := range map[[2]string]string{
		{"@scope/util", "2.1.0"}: "integrity=sha512-a",
		{"left-pad", "1.3.0"}:    "tarball=https://example.com/left-pad-1.3.0.tgz",
		{"tiny", "0.1.0"}:        "commit=abc123,repo=https://github.com/example/tiny.git,type=git",
	} {
		if got := origins[pin]; got != origin {
			t.Errorf("origin of %v = %q, want %q", pin, got, origin)
		}
	}
}

// A lockfile valid as far as it goes but stating no packages is a project
// with no dependencies, and reads as the empty set.
func TestPnpmLockDependenciesReadsALockfileWithNoPackages(t *testing.T) {
	versions, _, _, err := PnpmLockDependencies([]byte("lockfileVersion: '9.0'\n\nimporters:\n\n  .: {}\n"))
	if err != nil || len(versions) != 0 {
		t.Fatalf("versions = %v, err = %v, want an empty set", versions, err)
	}
}

// Anything this cannot read completely is an error, never a partial set: a
// package missed is a delta missed.
func TestPnpmLockDependenciesRefusesWhatItCannotRead(t *testing.T) {
	for name, tc := range map[string]struct{ content, want string }{
		"malformed YAML":        {"lockfileVersion: '9.0'\npackages: [\n", "parsing"},
		"lockfileVersion 6":     {"lockfileVersion: '6.0'\n", "lockfileVersion"},
		"no lockfileVersion":    {"packages: {}\n", "lockfileVersion"},
		"no resolution":         {"lockfileVersion: '9.0'\npackages:\n  left-pad@1.3.0: {}\n", "no resolution"},
		"no version":            {"lockfileVersion: '9.0'\npackages:\n  left-pad@https://x/y.tgz:\n    resolution: {tarball: https://x/y.tgz}\n", "no version"},
		"no name":               {"lockfileVersion: '9.0'\npackages:\n  left-pad:\n    resolution: {integrity: x}\n", "names no package"},
		"orphaned snapshot":     {"lockfileVersion: '9.0'\npackages: {}\nsnapshots:\n  left-pad@1.3.0: {}\n", "names no package entry"},
		"non-scalar resolution": {"lockfileVersion: '9.0'\npackages:\n  left-pad@1.3.0:\n    resolution: {integrity: [a]}\n", "parsing"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, _, err := PnpmLockDependencies([]byte(tc.content))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// A tarball's provenance is its host, a git URL's its remote, and a
// resolution holding only an integrity is the configured registry.
func TestPnpmProvenanceStatesWhereAPackageIsFetchedFrom(t *testing.T) {
	for _, tc := range []struct {
		resolution map[string]string
		want       string
	}{
		{map[string]string{"integrity": "sha512-a"}, "registry"},
		{map[string]string{"tarball": "https://evil.example.com/x-1.0.0.tgz", "integrity": "sha512-a"}, "https://evil.example.com"},
		{map[string]string{"type": "git", "repo": "https://github.com/example/x.git", "commit": "abc"}, "repo=https://github.com/example/x.git,type=git"},
		{map[string]string{"type": "directory", "directory": "../x"}, "directory=../x,type=directory"},
	} {
		if got := pnpmProvenance(tc.resolution); got != tc.want {
			t.Errorf("pnpmProvenance(%v) = %q, want %q", tc.resolution, got, tc.want)
		}
	}
	for resolved, want := range map[string]string{
		"": "",
		"https://registry.npmjs.org/x/-/x-1.0.0.tgz":        "https://registry.npmjs.org",
		"https://registry.yarnpkg.com/x/-/x-1.0.0.tgz#sha1": "https://registry.yarnpkg.com",
		"git+ssh://git@github.com/example/x.git#abc":        "git+ssh://git@github.com/example/x.git",
		"https://github.com/example/x.git#commit=abc":       "https://github.com/example/x.git",
		"file:../x-1.0.0.tgz":                               "unparsed file:../x-1.0.0.tgz",
	} {
		if got := fetchProvenance(resolved); got != want {
			t.Errorf("fetchProvenance(%q) = %q, want %q", resolved, got, want)
		}
	}
}
