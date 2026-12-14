package typescript

import (
	"fmt"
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

// A registry-layout tarball's provenance is its directory, any other
// tarball's its whole URL, a git URL's its remote, and a resolution holding
// only an integrity is the configured registry.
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
		if got := pnpmProvenance("x", "1.0.0", tc.resolution); got != tc.want {
			t.Errorf("pnpmProvenance(%v) = %q, want %q", tc.resolution, got, tc.want)
		}
	}
	for _, tc := range []struct{ resolved, name, version, want string }{
		{"", "x", "1.0.0", ""},
		{"https://registry.npmjs.org/x/-/x-1.0.0.tgz", "x", "1.0.0", "https://registry.npmjs.org/x/-"},
		{"https://registry.npmjs.org/@scope/x/-/x-1.0.0.tgz", "@scope/x", "1.0.0", "https://registry.npmjs.org/@scope/x/-"},
		{"https://registry.yarnpkg.com/x/-/x-1.0.0.tgz#sha1", "x", "1.0.0", "https://registry.yarnpkg.com/x/-"},
		{"https://registry.npmjs.org/y/-/y-1.0.0.tgz", "x", "1.0.0", "https://registry.npmjs.org/y/-/y-1.0.0.tgz"},
		{"https://files.example.com/x/download?v=1.0.0#sha1", "x", "1.0.0", "https://files.example.com/x/download?v=1.0.0"},
		{"git+ssh://git@github.com/example/x.git#abc", "x", "1.0.0", "git+ssh://git@github.com/example/x.git"},
		{"https://github.com/example/x.git#commit=abc", "x", "1.0.0", "https://github.com/example/x.git"},
		{"file:../x-1.0.0.tgz", "x", "1.0.0", "unparsed file:../x-1.0.0.tgz"},
	} {
		if got := fetchProvenance(tc.resolved, tc.name, tc.version); got != tc.want {
			t.Errorf("fetchProvenance(%q, %q, %q) = %q, want %q", tc.resolved, tc.name, tc.version, got, tc.want)
		}
	}
}

// A patch bump on the registry layout keeps its provenance, while an archive
// of another package or from another directory on the same host moves it,
// whichever lockfile states the URL.
func TestATarballProvenanceMovesWithTheArchivesLocation(t *testing.T) {
	const (
		npmLock  = `{"lockfileVersion": 3, "packages": {"": {}, "node_modules/left-pad": {"version": "%s", "resolved": "%s"}}}`
		pnpmLock = "lockfileVersion: '9.0'\npackages:\n  left-pad@%s:\n    resolution: {tarball: '%s'}\n"
		yarnLock = "# yarn lockfile v1\n\nleft-pad@^1.3.0:\n  version \"%s\"\n  resolved \"%s\"\n"
	)
	readers := map[string]struct {
		format string
		read   func([]byte) (map[string][]string, map[[2]string]string, map[[2]string]string, error)
	}{
		"npm":  {npmLock, LockDependencies},
		"pnpm": {pnpmLock, PnpmLockDependencies},
		"yarn": {yarnLock, YarnLockDependencies},
	}
	for _, tc := range []struct {
		name       string
		base, head string
		holds      bool
	}{
		{"registry bump", "https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz", "https://registry.npmjs.org/left-pad/-/left-pad-1.3.1.tgz", true},
		{"another package's archive", "https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz", "https://registry.npmjs.org/evil-pad/-/evil-pad-1.3.1.tgz", false},
		{"another package's directory", "https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz", "https://registry.npmjs.org/evil-pad/-/left-pad-1.3.1.tgz", false},
		{"another path on a shared host", "https://files.example.com/alice/left-pad-1.3.0.tgz", "https://files.example.com/mallory/left-pad-1.3.1.tgz", false},
	} {
		for reader, r := range readers {
			t.Run(tc.name+"/"+reader, func(t *testing.T) {
				_, _, base, err := r.read([]byte(fmt.Sprintf(r.format, "1.3.0", tc.base)))
				if err != nil {
					t.Fatalf("base: %v", err)
				}
				_, _, head, err := r.read([]byte(fmt.Sprintf(r.format, "1.3.1", tc.head)))
				if err != nil {
					t.Fatalf("head: %v", err)
				}
				b, h := base[[2]string{"left-pad", "1.3.0"}], head[[2]string{"left-pad", "1.3.1"}]
				if b == "" || (b == h) != tc.holds {
					t.Errorf("provenance %q -> %q, want held = %v", b, h, tc.holds)
				}
			})
		}
	}
}
