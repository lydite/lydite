package typescript

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/fixture"
)

var (
	linuxX64    = yarnPlatform{os: "linux", cpu: "x64"}
	darwinArm64 = yarnPlatform{os: "darwin", cpu: "arm64"}
)

// edgeLines renders each edge as `from > as = name@version`, with a trailing
// `?` when the install may leave it out.
func edgeLines(edges []yarnEdge) []string {
	var out []string
	for _, e := range edges {
		line := e.From.Locator + " > " + e.As + " = " + e.To.Name + "@" + e.To.Version
		if e.MayBeAbsent {
			line += " ?"
		}
		out = append(out, line)
	}
	return out
}

func workspaceLock(t *testing.T) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(fixture.Tree(t, filepath.Join("testdata", "yarnworkspace")), yarnLockFile))
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func TestYarnMemberClosureWalksARealWorkspace(t *testing.T) {
	const app, lib = "@x/app@workspace:packages/app", "@x/lib@workspace:packages/lib"
	edges, err := yarnMemberClosure(t.Context(), workspaceLock(t), nil, linuxX64, "@x/app", "packages/app")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, edge string }{
		{"an entry whose conditions exclude the platform may be absent", app + " > @esbuild/darwin-arm64 = @esbuild/darwin-arm64@0.21.5 ?"},
		{"an alias keeps its installed name and names the real package", app + " > alias = is-number@7.0.0"},
		{"an optional edge may be absent", app + " > is-extglob = is-extglob@2.1.1 ?"},
		{"a patch names the package it patches", app + " > ms = ms@2.1.3"},
		{"a multi-descriptor key resolves from a second depender", lib + " > is-number = is-number@7.0.0"},
		{"a sibling workspace is walked through", lib + " > is-odd = is-odd@3.0.1"},
		{"a sibling's dependency is walked in turn", "is-odd@npm:3.0.1 > is-number = is-number@6.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := edgeLines(edges); !slices.Contains(got, tc.edge) {
				t.Errorf("no edge %q in:\n%s", tc.edge, strings.Join(got, "\n"))
			}
		})
	}
	t.Run("a sibling depender is located by its workspace path", func(t *testing.T) {
		for _, e := range edges {
			want := map[string]string{app: "packages/app", lib: "packages/lib"}[e.From.Locator]
			if e.From.Workspace != want {
				t.Errorf("%s is located at %q, want %q", e.From.Locator, e.From.Workspace, want)
			}
		}
	})
	t.Run("only an edge to a peer is marked as one", func(t *testing.T) {
		for _, e := range edges {
			if want := e.To.Name == "react"; e.Peer != want {
				t.Errorf("%s > %s has Peer %t, want %t", e.From.Locator, e.As, e.Peer, want)
			}
		}
	})
	t.Run("edges are sorted, once each, members included", func(t *testing.T) {
		got := edgeLines(edges)
		want := []string{
			app + " > @esbuild/darwin-arm64 = @esbuild/darwin-arm64@0.21.5 ?",
			app + " > @x/lib = @x/lib@0.0.0-use.local",
			app + " > alias = is-number@7.0.0",
			app + " > is-extglob = is-extglob@2.1.1 ?",
			app + " > ms = ms@2.1.3",
			lib + " > @x/app = @x/app@0.0.0-use.local",
			lib + " > is-number = is-number@7.0.0",
			lib + " > is-odd = is-odd@3.0.1",
			lib + " > react = react@18.3.1 ?",
			lib + " > use-sync-external-store = use-sync-external-store@1.7.0",
			"is-odd@npm:3.0.1 > is-number = is-number@6.0.0",
			"loose-envify@npm:1.4.0 > js-tokens = js-tokens@4.0.0",
			"react@npm:18.3.1 > loose-envify = loose-envify@1.4.0",
			"use-sync-external-store@npm:1.7.0 > react = react@18.3.1 ?",
		}
		if !slices.Equal(got, want) {
			t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	})
}

func TestYarnMemberClosureStopsWhenTheContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := yarnMemberClosure(ctx, workspaceLock(t), nil, linuxX64, "@x/app", "packages/app")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// lydite ships for linux and darwin alone, where Node names the OS as Go does.
func TestHostYarnPlatformNamesTheHostOS(t *testing.T) {
	if got := hostYarnPlatform().os; got != runtime.GOOS {
		t.Errorf("os = %q, want %q", got, runtime.GOOS)
	}
}

func TestYarnPlatformOfUsesNodesNames(t *testing.T) {
	for _, tc := range []struct {
		goos, goarch string
		want         yarnPlatform
	}{
		{"linux", "amd64", linuxX64},
		{"darwin", "arm64", darwinArm64},
		{"windows", "386", yarnPlatform{os: "win32", cpu: "ia32"}},
	} {
		if got := yarnPlatformOf(tc.goos, tc.goarch); got != tc.want {
			t.Errorf("%s/%s = %+v, want %+v", tc.goos, tc.goarch, got, tc.want)
		}
	}
}

func TestYarnResolutionsRefuseMalformedJSON(t *testing.T) {
	for _, data := range []string{``, `{1: "2.0.0"}`, `{"ms": }`} {
		var r yarnResolutions
		if err := r.UnmarshalJSON([]byte(data)); err == nil || r != nil {
			t.Errorf("%q: got %v, %v, want an error and no resolutions", data, r, err)
		}
	}
}

// A binding that does not decode leaves the descriptor as the lockfile has it.
func TestUnescapeBindingKeepsWhatItCannotDecode(t *testing.T) {
	for descriptor, want := range map[string]string{
		"a@file:./a::locator=r%40workspace%3A.": "a@file:./a::locator=r@workspace:.",
		"a@file:./a::locator=r%ZZ":              "a@file:./a::locator=r%ZZ",
	} {
		if got := unescapeBinding(descriptor); got != want {
			t.Errorf("%q = %q, want %q", descriptor, got, want)
		}
	}
}

func TestYarnRulesOverrideNothingWhereNoRuleMatches(t *testing.T) {
	rules := yarnResolutions{{"other/ms", "2.1.3"}}.rules()
	if got, ok := rules.override("is-odd@npm:3.0.1", "ms", "npm:2.0.0"); got != "" || ok {
		t.Errorf("override = %q, %t, want %q, false", got, ok, "")
	}
}

// A package is required only where its conditions certainly hold, so one that
// is missing there is noticed.
func TestYarnPlatformSatisfiesOnlyConditionsItIsCertainOf(t *testing.T) {
	for _, tc := range []struct {
		conditions    string
		linux, darwin bool
	}{
		{"", true, true},
		{"os=darwin", false, true},
		{"os=darwin & cpu=arm64", false, true},
		{"os=darwin & cpu=x64", false, false},
		{"cpu=wasm32", false, false},
		{"(os=android | os=linux) & cpu=x64", true, false},
		{"os=darwin & (cpu=x64 | cpu=arm64)", false, true},
		{"os=linux & cpu=x64 & libc=glibc", false, false},
		{"os=linux & unknown", false, false},
	} {
		t.Run(tc.conditions, func(t *testing.T) {
			if got := linuxX64.satisfies(tc.conditions); got != tc.linux {
				t.Errorf("linux x64: got %t, want %t", got, tc.linux)
			}
			if got := darwinArm64.satisfies(tc.conditions); got != tc.darwin {
				t.Errorf("darwin arm64: got %t, want %t", got, tc.darwin)
			}
		})
	}
}

// A format 6 lockfile writes registry ranges without `npm:`, and an entry can
// be reached through a builtin patch descriptor and through a package cycle.
func TestYarnMemberClosureReadsBareRangesAndPackageCycles(t *testing.T) {
	const lock = `__metadata:
  version: 6

"a@npm:^1.0.0":
  version: 1.0.0
  resolution: "a@npm:1.0.0"
  dependencies:
    b: 1

"b@npm:1":
  version: 1.2.0
  resolution: "b@npm:1.2.0"
  dependencies:
    a: ^1.0.0

"fsevents@patch:fsevents@npm%3A2.3.3#optional!builtin<compat/fsevents>":
  version: 2.3.3
  resolution: "fsevents@patch:fsevents@npm%3A2.3.3#optional!builtin<compat/fsevents>::version=2.3.3&hash=df0bf1"
  conditions: os=darwin

"root@workspace:.":
  version: 0.0.0-use.local
  resolution: "root@workspace:."
  dependencies:
    a: ^1.0.0
    fsevents: "patch:fsevents@npm%3A2.3.3#optional!builtin<compat/fsevents>"
`
	edges, err := yarnMemberClosure(t.Context(), []byte(lock), nil, linuxX64, "root", ".")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"a@npm:1.0.0 > b = b@1.2.0",
		"b@npm:1.2.0 > a = a@1.0.0",
		"root@workspace:. > a = a@1.0.0",
		"root@workspace:. > fsevents = fsevents@2.3.3 ?",
	}
	if got := edgeLines(edges); !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A peer leads to every entry of its name, once each, unless the package also
// depends on that name, and to an empty package where no entry has it.
func TestYarnMemberClosureLeadsAPeerToEveryEntryOfItsName(t *testing.T) {
	const lock = `__metadata:
  version: 8

"@x/a@workspace:packages/a":
  version: 0.0.0-use.local
  resolution: "@x/a@workspace:packages/a"
  dependencies:
    ms: "npm:2.0.0"
  peerDependencies:
    ms: "*"
    nowhere: "*"
    p: ^1.0.0

"ms@npm:2.0.0":
  version: 2.0.0
  resolution: "ms@npm:2.0.0"

"ms@npm:2.1.3":
  version: 2.1.3
  resolution: "ms@npm:2.1.3"

"p@npm:1.0.0, p@npm:^1.0.0":
  version: 1.0.0
  resolution: "p@npm:1.0.0"

"p@npm:q@2.0.0, q@npm:2.0.0":
  version: 2.0.0
  resolution: "q@npm:2.0.0"
`
	edges, err := yarnMemberClosure(t.Context(), []byte(lock), nil, linuxX64, "@x/a", "packages/a")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"@x/a@workspace:packages/a > ms = ms@2.0.0",
		"@x/a@workspace:packages/a > nowhere = @ ?",
		"@x/a@workspace:packages/a > p = p@1.0.0 ?",
		"@x/a@workspace:packages/a > p = q@2.0.0 ?",
	}
	if got := edgeLines(edges); !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestYarnMemberClosureRefusesWhatItCannotResolve(t *testing.T) {
	lock := string(workspaceLock(t))
	for _, tc := range []struct{ name, lock, member, want string }{
		{"missing member", lock, "@x/gone", `no entry for workspace member "@x/gone@workspace:packages/app"`},
		{"dependency with no entry", strings.Replace(lock, `is-odd: "npm:^3.0.0"`, `is-odd: "npm:^4.0.0"`, 1), "@x/app", `depends on "is-odd@npm:^4.0.0", which no entry resolves`},
		{"patch of nothing", strings.Replace(lock, `resolution: "ms@patch:ms@npm`, `resolution: "ms@patch:npm`, 1), "@x/app", "names no package this can unwrap"},
		{"patch with a malformed escape", strings.Replace(lock, `resolution: "ms@patch:ms@npm%3A2.1.3`, `resolution: "ms@patch:ms@npm%ZZ2.1.3`, 1), "@x/app", "names no package this can unwrap"},
		{"scanned member resolving to a patch of nothing", strings.Replace(lock, `resolution: "@x/app@workspace:packages/app"`, `resolution: "@x/app@patch:npm"`, 1), "@x/app", `resolution "@x/app@patch:npm" names no package`},
		{"peer candidate resolving to a patch of nothing", strings.Replace(lock, `resolution: "react@npm:18.3.1"`, `resolution: "react@patch:npm"`, 1), "@x/app", `resolution "react@patch:npm" names no package`},
		{"unknown format", strings.Replace(lock, "version: 8", "version: 99", 1), "@x/app", `__metadata.version "99"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edges, err := yarnMemberClosure(t.Context(), []byte(tc.lock), nil, linuxX64, tc.member, "packages/app")
			if err == nil || !strings.Contains(err.Error(), tc.want) || edges != nil {
				t.Errorf("got %v, %v; want an error containing %q", edges, err, tc.want)
			}
		})
	}
}

// The lockfile holds both the overridden and the replacement entries, so a case
// that picks the wrong one reads a wrong version rather than an error.
func TestYarnMemberClosureAppliesResolutions(t *testing.T) {
	const lock = `__metadata:
  version: 8

"@x/a@workspace:packages/a":
  version: 0.0.0-use.local
  resolution: "@x/a@workspace:packages/a"
  dependencies:
    is-number: "npm:^6.0.0"
    is-odd: "npm:3.0.1"
    ms: "npm:2.0.0"

"is-number@npm:5.0.0":
  version: 5.0.0
  resolution: "is-number@npm:5.0.0"

"is-number@npm:^6.0.0":
  version: 6.0.0
  resolution: "is-number@npm:6.0.0"

"is-number@npm:7.0.0":
  version: 7.0.0
  resolution: "is-number@npm:7.0.0"

"is-odd@npm:3.0.1":
  version: 3.0.1
  resolution: "is-odd@npm:3.0.1"
  dependencies:
    is-number: "npm:^6.0.0"

"ms@npm:2.0.0":
  version: 2.0.0
  resolution: "ms@npm:2.0.0"

"ms@npm:2.1.3":
  version: 2.1.3
  resolution: "ms@npm:2.1.3"

"ms@patch:ms@npm%3A2.0.0#./p.patch::locator=r%40workspace%3A.":
  version: 2.0.0
  resolution: "ms@patch:ms@npm%3A2.0.0#./p.patch::version=2.0.0&hash=084fed&locator=r%40workspace%3A."

"r@workspace:.":
  version: 0.0.0-use.local
  resolution: "r@workspace:."
`
	const member, odd = "@x/a@workspace:packages/a > ", "is-odd@npm:3.0.1 > "
	for _, tc := range []struct {
		name, resolutions       string
		memberNumber, oddNumber string
		ms                      string
	}{
		{"none", `null`, "6.0.0", "6.0.0", "2.0.0"},
		{"a bare name replaces every range", `{"is-number": "7.0.0"}`, "7.0.0", "7.0.0", "2.0.0"},
		{"a range replaces only itself", `{"is-number@^6.0.0": "7.0.0", "ms@^2.0.0": "2.1.3"}`, "7.0.0", "7.0.0", "2.0.0"},
		{"a range may state its protocol", `{"ms@npm:2.0.0": "npm:2.1.3"}`, "6.0.0", "6.0.0", "2.1.3"},
		{"a parent replaces only its own dependency", `{"is-odd/is-number": "5.0.0"}`, "6.0.0", "5.0.0", "2.0.0"},
		{"a parent is matched by its resolved version", `{"is-odd@^3.0.0/is-number": "7.0.0", "is-odd@3.0.1/is-number": "5.0.0"}`, "6.0.0", "5.0.0", "2.0.0"},
		{"a scoped parent", `{"@x/a/is-number@^6.0.0": "5.0.0"}`, "5.0.0", "6.0.0", "2.0.0"},
		{"the first match wins over a more specific one", `{"is-number": "7.0.0", "is-odd/is-number": "5.0.0"}`, "7.0.0", "7.0.0", "2.0.0"},
		{"a more specific one declared first wins", `{"is-odd/is-number": "5.0.0", "is-number": "7.0.0"}`, "7.0.0", "5.0.0", "2.0.0"},
		{"keys and values Yarn ignores", `{"**/ms": "9", "a/b/ms": "9", "ms": 9}`, "6.0.0", "6.0.0", "2.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var resolutions yarnResolutions
			if err := json.Unmarshal([]byte(tc.resolutions), &resolutions); err != nil {
				t.Fatal(err)
			}
			edges, err := yarnMemberClosure(t.Context(), []byte(lock), resolutions, linuxX64, "@x/a", "packages/a")
			if err != nil {
				t.Fatal(err)
			}
			want := []string{
				member + "is-number = is-number@" + tc.memberNumber,
				member + "is-odd = is-odd@3.0.1",
				member + "ms = ms@" + tc.ms,
				odd + "is-number = is-number@" + tc.oddNumber,
			}
			if got := edgeLines(edges); !slices.Equal(got, want) {
				t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
	t.Run("a patch path is bound to the root", func(t *testing.T) {
		edges, err := yarnMemberClosure(t.Context(), []byte(lock), yarnResolutions{{"ms", "patch:ms@npm%3A2.0.0#./p.patch"}}, linuxX64, "@x/a", "packages/a")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(edges, func(e yarnEdge) bool { return e.As == "ms" && strings.HasPrefix(e.To.Locator, "ms@patch:") }) {
			t.Errorf("ms does not resolve to its patch: %v", edges)
		}
	})
	t.Run("an override with no entry is an error", func(t *testing.T) {
		_, err := yarnMemberClosure(t.Context(), []byte(lock), yarnResolutions{{"ms", "9.0.0"}}, linuxX64, "@x/a", "packages/a")
		if err == nil || !strings.Contains(err.Error(), `depends on "ms@9.0.0", which no entry resolves`) {
			t.Errorf("got %v", err)
		}
	})
}
