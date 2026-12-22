package typescript

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/fixture"
	"lydite/lydite/internal/licence"
)

// permissive is the shape of allow-list a repository shipping a binary states:
// it is this repository's own, out of .lydite/config.yml.
var permissive = []string{"Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "ISC", "MIT", "Unicode-3.0"}

// npmprobe materialises the npm probe tree and answers its root.
func npmprobe(t *testing.T) string {
	t.Helper()
	return fixture.Tree(t, filepath.Join("testdata", "npmprobe"))
}

// rejected is every pair the set holds, keyed by package, for an assertion that
// names one dependency at a time.
func rejected(t *testing.T, set licence.Set) map[string]licence.Dependency {
	t.Helper()
	out := map[string]licence.Dependency{}
	for _, d := range set.Dependencies() {
		out[d.Package] = d
	}
	return out
}

// A dependency whose lockfile entry states a licence the allow-list holds is
// not in the set at all, and one stating a licence it does not hold is, under
// the licence the lockfile stated.
func TestLicenceSetReadsTheLockfileLicenceField(t *testing.T) {
	dir := npmprobe(t)
	set, err := LicenceSet(context.Background(), dir, dir, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	pairs := rejected(t, set)
	for _, conforming := range []string{"typescript", "@babel/helper-string-parser", "wrangler", "pause-stream"} {
		if d, held := pairs[conforming]; held {
			t.Errorf("%s is in the non-conforming set as %s, want it allowed", conforming, d.Licence)
		}
	}
	d, held := pairs["lightningcss"]
	if !held {
		t.Fatal("lightningcss is MPL-2.0 and the allow-list does not hold it, want it in the set")
	}
	if d.Licence != "MPL-2.0" || d.Version != "1.33.0" {
		t.Errorf("lightningcss = %q at %q, want MPL-2.0 at 1.33.0", d.Licence, d.Version)
	}
}

// A nested duplicate is named by the segment after the last `node_modules/`,
// not by the whole install path.
func TestLicenceSetNamesANestedDuplicateByItsPackage(t *testing.T) {
	dir := npmprobe(t)
	set, err := LicenceSet(context.Background(), dir, dir, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	pairs := rejected(t, set)
	if _, held := pairs["@img/sharp-libvips-linux-x64"]; !held {
		t.Errorf("want the nested duplicate named @img/sharp-libvips-linux-x64, got %v", set.Dependencies())
	}
}

// Two lockfile entries for the same package under the same rejected licence,
// at different versions, resolve to the same version on every call — Go
// randomises map iteration order per run, and licence.Set.Add keeps only the
// first dependency it sees under a pair, so an unsorted read would let the
// version a row and a finding name for that pair change between two scans of
// the identical lockfile.
func TestLockfileDependenciesPicksTheVersionDeterministically(t *testing.T) {
	dir := t.TempDir()
	lockfile := `{
  "name": "dupeprobe",
  "lockfileVersion": 3,
  "packages": {
    "": {"name": "dupeprobe", "version": "0.0.0"},
    "node_modules/zlib-sync": {"version": "0.6.0", "license": "GPL-3.0-only"},
    "node_modules/wrangler/node_modules/zlib-sync": {"version": "0.6.1", "license": "GPL-3.0-only"}
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "package-lock.json"), []byte(lockfile), 0o600); err != nil {
		t.Fatalf("writing package-lock.json: %v", err)
	}

	var versions []string
	for range 20 {
		set, err := LicenceSet(context.Background(), dir, dir, licence.NewPolicy([]string{"MIT"}))
		if err != nil {
			t.Fatalf("LicenceSet: %v", err)
		}
		d, held := rejected(t, set)["zlib-sync"]
		if !held {
			t.Fatal("zlib-sync is GPL-3.0-only, which the allow-list does not hold, want it in the set")
		}
		versions = append(versions, d.Version)
	}
	for i, v := range versions {
		if v != versions[0] {
			t.Fatalf("read %d picked version %q, read 0 picked %q — the version is not deterministic", i, v, versions[0])
		}
	}
	if want := "0.6.1"; versions[0] != want {
		t.Errorf("picked version %q, want %q — the lexicographically first install path (node_modules/wrangler/... sorts before node_modules/zlib-sync, 'w' < 'z')", versions[0], want)
	}
}

// A `licenses` array composes through licence.Expression: each type is one term
// of an OR, sorted, so the pair a reordering produces is the same pair.
func TestLicenceSetComposesALicensesArray(t *testing.T) {
	dir := npmprobe(t)
	set, err := LicenceSet(context.Background(), dir, dir, licence.NewPolicy([]string{"ISC"}))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	d, held := rejected(t, set)["pause-stream"]
	if !held {
		t.Fatal("pause-stream states its licences as an array and the allow-list holds neither, want it in the set")
	}
	if d.Licence != "Apache-2.0 OR MIT" {
		t.Errorf("pause-stream = %q, want %q", d.Licence, "Apache-2.0 OR MIT")
	}
}

// An entry stating neither field is unknown, and unknown is in the set: a
// dependency dropped because its licence could not be read is one the gate
// silently allowed.
func TestLicenceSetReportsAnEntryStatingNoLicence(t *testing.T) {
	dir := npmprobe(t)
	set, err := LicenceSet(context.Background(), dir, dir, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	d, held := rejected(t, set)["unlicensed-probe"]
	if !held {
		t.Fatal("unlicensed-probe states no licence field, want it in the set as unknown")
	}
	if d.Licence != licence.Unknown {
		t.Errorf("unlicensed-probe = %q, want %q", d.Licence, licence.Unknown)
	}
}

// The workspace's own packages are not dependencies, under either of the two
// entries npm writes for one: the `link: true` alias and the source directory.
// Both state no licence, so a pass that kept them would report the repository's
// own code as an unknown-licence dependency.
func TestLicenceSetExcludesTheWorkspacesOwnPackages(t *testing.T) {
	dir := npmprobe(t)
	set, err := LicenceSet(context.Background(), dir, dir, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	pairs := rejected(t, set)
	for _, local := range []string{"@lydite/pr-relay", "pr-relay", ""} {
		if _, held := pairs[local]; held {
			t.Errorf("%q is the workspace's own package, want it out of the set entirely", local)
		}
	}
}

// A claim against a declared direct dependency locates at the manifest line
// declaring it, in either block, and one reached transitively locates at no
// line rather than at a guessed one.
func TestLicenceFindingsLocateADirectDependency(t *testing.T) {
	dir := npmprobe(t)
	findings := LicenceFindings(dir, []licence.Dependency{
		{Package: "lightningcss", Version: "1.33.0", Licence: "MPL-2.0"},
		{Package: "typescript", Version: "7.0.2", Licence: "Apache-2.0"},
		{Package: "@img/sharp-libvips-darwin-arm64", Version: "1.3.1", Licence: "LGPL-3.0-or-later"},
	})
	want := []int{10, 14, 0}
	for i, f := range findings {
		if f.Line != want[i] {
			t.Errorf("%s located at line %d, want %d", f.Rule, f.Line, want[i])
		}
		if f.Path != "package.json" {
			t.Errorf("%s located in %q, want package.json", f.Rule, f.Path)
		}
		if f.Gate != GateLicence {
			t.Errorf("%s reports gate %q, want %q", f.Rule, f.Gate, GateLicence)
		}
	}
}

// The site is the pair, never the text of the line: a package offering two
// non-conforming licences is two claims against one line, and a site read from
// the line would make them one and drop the second.
func TestLicenceFindingsSiteIsThePair(t *testing.T) {
	pairs := []licence.Dependency{
		{Package: "lightningcss", Licence: "MPL-2.0"},
		{Package: "lightningcss", Licence: "LGPL-3.0-or-later"},
	}
	findings := LicenceFindings(npmprobe(t), pairs)
	if findings[0].Site == findings[1].Site {
		t.Fatalf("two licences of one package share the site %q", findings[0].Site)
	}
	for i, f := range findings {
		if f.Site != pairs[i].Key().Site() {
			t.Errorf("site %q, want the pair's own %q", f.Site, pairs[i].Key().Site())
		}
	}
}

// A yarn or pnpm component with no installed tree has no licence source at all,
// and says so. An empty set returned successfully would be a component whose
// every dependency conforms, which is a pass nothing measured.
func TestLicenceSetWithoutAnInstalledTreeIsAnError(t *testing.T) {
	dir := fixture.Tree(t, filepath.Join("testdata", "yarnprobe"))
	if _, err := LicenceSet(context.Background(), dir, dir, licence.NewPolicy(permissive)); err == nil {
		t.Fatal("yarnprobe has no node_modules and yarn.lock states no licence, want an error")
	}
}

// Where a tree is already installed, yarn's and pnpm's licences are read out of
// it — the opportunistic read ADR 0042 allows — and a workspace member, which
// both managers link rather than unpack, is skipped the way npm's `link: true`
// entry is.
func TestLicenceSetReadsAnInstalledTree(t *testing.T) {
	dir := fixture.Tree(t, filepath.Join("testdata", "yarnprobe"))
	install(t, dir, "lightningcss", `{"name":"lightningcss","version":"1.33.0","license":"MPL-2.0"}`)
	install(t, dir, "@img/sharp-libvips-darwin-arm64", `{"name":"@img/sharp-libvips-darwin-arm64","version":"1.3.1","license":"LGPL-3.0-or-later"}`)
	install(t, dir, "typescript", `{"name":"typescript","version":"7.0.2","license":"Apache-2.0"}`)
	link(t, dir, "@lydite/pr-relay", filepath.Join(dir, "pr-relay"))

	set, err := LicenceSet(context.Background(), dir, dir, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	pairs := rejected(t, set)
	for _, want := range []string{"lightningcss", "@img/sharp-libvips-darwin-arm64"} {
		if _, held := pairs[want]; !held {
			t.Errorf("%s is installed under a licence the allow-list does not hold, want it in the set", want)
		}
	}
	if _, held := pairs["typescript"]; held {
		t.Error("typescript is Apache-2.0, which the allow-list holds")
	}
	if _, held := pairs["@lydite/pr-relay"]; held {
		t.Error("@lydite/pr-relay is linked, not installed: it is the workspace's own package")
	}
}

// pnpm's default layout symlinks every registry package's node_modules entry
// into its own `.pnpm` store — not only a workspace member's, the way yarn and
// npm link one. A licence source that treated every symlink as local would
// read almost nothing out of a real pnpm install and pass a component nothing
// measured.
func TestLicenceSetReadsAPnpmStoreSymlink(t *testing.T) {
	dir := fixture.Tree(t, filepath.Join("testdata", "yarnprobe"))
	pnpmInstall(t, dir, "lightningcss", "1.33.0", `{"name":"lightningcss","version":"1.33.0","license":"MPL-2.0"}`)

	set, err := LicenceSet(context.Background(), dir, dir, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	d, held := rejected(t, set)["lightningcss"]
	if !held {
		t.Fatal("lightningcss is installed via a .pnpm store symlink under MPL-2.0, want it in the set")
	}
	if d.Version != "1.33.0" {
		t.Errorf("lightningcss = %q, want version 1.33.0", d.Version)
	}
}

// pnpmInstall writes one package into dir's node_modules the way pnpm does:
// the real manifest sits in the `.pnpm` store, inside node_modules, and
// node_modules/<name> is a symlink to it — resolving inside node_modules,
// unlike a workspace member's link back into the repository.
func pnpmInstall(t *testing.T, dir, name, version, manifest string) {
	t.Helper()
	store := filepath.Join(dir, "node_modules", ".pnpm", name+"@"+version, "node_modules", filepath.FromSlash(name))
	if err := os.MkdirAll(store, 0o750); err != nil {
		t.Fatalf("installing %s via the pnpm store: %v", name, err)
	}
	if err := os.WriteFile(filepath.Join(store, "package.json"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("installing %s via the pnpm store: %v", name, err)
	}
	entry := filepath.Join(dir, "node_modules", filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(entry), 0o750); err != nil {
		t.Fatalf("linking %s into the pnpm store: %v", name, err)
	}
	if err := os.Symlink(store, entry); err != nil {
		t.Fatalf("linking %s into the pnpm store: %v", name, err)
	}
}

// install writes one package into dir's node_modules, with manifest as its
// package.json.
func install(t *testing.T, dir, name, manifest string) {
	t.Helper()
	pkg := filepath.Join(dir, "node_modules", filepath.FromSlash(name))
	if err := os.MkdirAll(pkg, 0o750); err != nil {
		t.Fatalf("installing %s: %v", name, err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "package.json"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("installing %s: %v", name, err)
	}
}

// link symlinks one workspace member into dir's node_modules, the way yarn and
// pnpm link a package the repository holds the source of.
func link(t *testing.T, dir, name, target string) {
	t.Helper()
	if err := os.MkdirAll(target, 0o750); err != nil {
		t.Fatalf("linking %s: %v", name, err)
	}
	entry := filepath.Join(dir, "node_modules", filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(entry), 0o750); err != nil {
		t.Fatalf("linking %s: %v", name, err)
	}
	if err := os.Symlink(target, entry); err != nil {
		t.Fatalf("linking %s: %v", name, err)
	}
}

// A component nested under a workspace root declares no lockfile of its own,
// and its licences are read from the root that resolves them. Reading the
// component's own directory finds nothing there and answers `unmeasured` for a
// lockfile sitting one directory up.
func TestLicenceSetReadsTheWorkspaceRootsLockfile(t *testing.T) {
	root := t.TempDir()
	lockfile := `{
  "name": "workspace",
  "lockfileVersion": 3,
  "packages": {
    "": {"name": "workspace", "version": "0.0.0"},
    "packages/ui": {"name": "ui", "version": "0.0.0", "dependencies": {"lightningcss": "1.33.0", "typescript": "7.0.2"}},
    "node_modules/ui": {"resolved": "packages/ui", "link": true},
    "node_modules/lightningcss": {"version": "1.33.0", "license": "MPL-2.0"},
    "node_modules/typescript": {"version": "7.0.2", "license": "Apache-2.0"}
  }
}`
	if err := os.WriteFile(filepath.Join(root, "package-lock.json"), []byte(lockfile), 0o600); err != nil {
		t.Fatalf("writing package-lock.json: %v", err)
	}
	member := filepath.Join(root, "packages", "ui")
	if err := os.MkdirAll(member, 0o750); err != nil {
		t.Fatalf("creating the workspace member: %v", err)
	}
	if err := os.WriteFile(filepath.Join(member, "package.json"), []byte(`{"name":"ui"}`), 0o600); err != nil {
		t.Fatalf("writing the member's package.json: %v", err)
	}

	set, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	pairs := rejected(t, set)
	d, held := pairs["lightningcss"]
	if !held {
		t.Fatalf("lightningcss is MPL-2.0 in the root lockfile, want it in the set, got %v", set.Dependencies())
	}
	if d.Version != "1.33.0" {
		t.Errorf("lightningcss = %q, want version 1.33.0", d.Version)
	}
	if _, held := pairs["typescript"]; held {
		t.Error("typescript is Apache-2.0, which the allow-list holds")
	}
	if _, held := pairs["ui"]; held {
		t.Error("ui is the workspace's own package, want it out of the set entirely")
	}
}

// npmWorkspace materialises a three-member npm workspace and answers its root.
//
// `ui` and `api` share lightningcss at two versions — api's own copy is nested
// under its directory, the shape npm writes when two members want different
// releases — and api alone depends on zlib-sync, which pulls unlicensed-probe
// in transitively. `app` depends on the member `ui` rather than on a registry
// package.
func npmWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	lockfile := `{
  "name": "workspace",
  "lockfileVersion": 3,
  "packages": {
    "": {"name": "workspace", "version": "0.0.0"},
    "packages/ui": {"name": "ui", "version": "0.0.0", "dependencies": {"lightningcss": "1.33.0"}, "devDependencies": {"typescript": "7.0.2"}},
    "packages/api": {"name": "api", "version": "0.0.0", "dependencies": {"lightningcss": "1.20.0", "zlib-sync": "0.6.0"}},
    "packages/app": {"name": "app", "version": "0.0.0", "dependencies": {"ui": "*"}},
    "node_modules/ui": {"resolved": "packages/ui", "link": true},
    "node_modules/api": {"resolved": "packages/api", "link": true},
    "node_modules/app": {"resolved": "packages/app", "link": true},
    "node_modules/lightningcss": {"version": "1.33.0", "license": "MPL-2.0"},
    "packages/api/node_modules/lightningcss": {"version": "1.20.0", "license": "MPL-2.0"},
    "node_modules/zlib-sync": {"version": "0.6.0", "license": "GPL-3.0-only", "dependencies": {"unlicensed-probe": "1.0.0"}},
    "node_modules/unlicensed-probe": {"version": "1.0.0"},
    "node_modules/typescript": {"version": "7.0.2", "license": "Apache-2.0"}
  }
}`
	if err := os.WriteFile(filepath.Join(root, "package-lock.json"), []byte(lockfile), 0o600); err != nil {
		t.Fatalf("writing package-lock.json: %v", err)
	}
	manifests := map[string]string{
		"ui": `{
  "name": "ui",
  "dependencies": {
    "lightningcss": "1.33.0"
  },
  "devDependencies": {
    "typescript": "7.0.2"
  }
}`,
		"api": `{
  "name": "api",
  "dependencies": {
    "lightningcss": "1.20.0",
    "zlib-sync": "0.6.0"
  }
}`,
		"app": `{"name":"app","dependencies":{"ui":"*"}}`,
	}
	for name, manifest := range manifests {
		dir := filepath.Join(root, "packages", name)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("creating the workspace member %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(manifest), 0o600); err != nil {
			t.Fatalf("writing %s's package.json: %v", name, err)
		}
	}
	return root
}

// One root lockfile resolves every member's dependencies together, and each
// member's set holds the ones it resolves rather than the workspace's. A
// sibling's dependency in this set would locate against a manifest that never
// declares it, and would be claimed once per member of the workspace.
func TestLicenceSetScopesANestedMemberToItsOwnDependencies(t *testing.T) {
	root := npmWorkspace(t)
	policy := licence.NewPolicy(permissive)

	ui, err := LicenceSet(context.Background(), filepath.Join(root, "packages", "ui"), root, policy)
	if err != nil {
		t.Fatalf("LicenceSet(ui): %v", err)
	}
	api, err := LicenceSet(context.Background(), filepath.Join(root, "packages", "api"), root, policy)
	if err != nil {
		t.Fatalf("LicenceSet(api): %v", err)
	}

	uiPairs, apiPairs := rejected(t, ui), rejected(t, api)
	// The shared dependency resolves to the copy each member's own directory
	// reaches first, so one lockfile answers one package at two versions.
	if d := uiPairs["lightningcss"]; d.Version != "1.33.0" {
		t.Errorf("ui's lightningcss = %q, want 1.33.0", d.Version)
	}
	if d := apiPairs["lightningcss"]; d.Version != "1.20.0" {
		t.Errorf("api's lightningcss = %q, want 1.20.0 from packages/api/node_modules", d.Version)
	}
	if _, held := uiPairs["zlib-sync"]; held {
		t.Errorf("zlib-sync is api's dependency alone, want it out of ui's set, got %v", ui.Dependencies())
	}
	if _, held := uiPairs["unlicensed-probe"]; held {
		t.Errorf("unlicensed-probe is reached through api's zlib-sync alone, want it out of ui's set, got %v", ui.Dependencies())
	}
	if _, held := apiPairs["zlib-sync"]; !held {
		t.Errorf("zlib-sync is GPL-3.0-only and api depends on it, want it in api's set, got %v", api.Dependencies())
	}
	if _, held := apiPairs["unlicensed-probe"]; !held {
		t.Errorf("unlicensed-probe is reached transitively through zlib-sync, want it in api's set, got %v", api.Dependencies())
	}
	if _, held := apiPairs["typescript"]; held {
		t.Error("typescript is Apache-2.0, which the allow-list holds")
	}
}

// A member depending on another member of the same workspace requires what
// that member requires: the `link: true` entry resolution lands on is a
// pointer at the sibling's own importer entry, and the walk follows it.
func TestLicenceSetFollowsALinkToAnotherMember(t *testing.T) {
	root := npmWorkspace(t)
	set, err := LicenceSet(context.Background(), filepath.Join(root, "packages", "app"), root, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet(app): %v", err)
	}
	pairs := rejected(t, set)
	if d, held := pairs["lightningcss"]; !held || d.Version != "1.33.0" {
		t.Errorf("app depends on the member ui, which depends on lightningcss 1.33.0, got %v", set.Dependencies())
	}
	for _, sibling := range []string{"ui", "app"} {
		if _, held := pairs[sibling]; held {
			t.Errorf("%q is the workspace's own package, want it out of the set entirely", sibling)
		}
	}
	if _, held := pairs["zlib-sync"]; held {
		t.Errorf("zlib-sync is reachable from api alone, want it out of app's set, got %v", set.Dependencies())
	}
}

// A member's development dependencies are its own build's. A component that
// depends on the member loads its runtime dependencies, so a rejected
// development-only package of the linked member is absent from the consumer's
// set and present in the member's own.
func TestLicenceSetLeavesALinkedMembersDevelopmentDependenciesOut(t *testing.T) {
	root := npmWorkspace(t)
	policy := licence.NewPolicy([]string{"MPL-2.0"})
	for member, want := range map[string]bool{"app": false, "ui": true} {
		set, err := LicenceSet(context.Background(), filepath.Join(root, "packages", member), root, policy)
		if err != nil {
			t.Fatalf("LicenceSet(%s): %v", member, err)
		}
		if _, held := rejected(t, set)["typescript"]; held != want {
			t.Errorf("typescript is ui's development-only dependency: in %s's set = %v, want %v, got %v", member, held, want, set.Dependencies())
		}
	}
}

// A claim against a nested member's own declared dependency locates at the
// line of that member's own manifest, in either block. A set scoped to the
// whole workspace would carry siblings' dependencies, which that manifest
// names nowhere, and every one of them would report Line: 0 as though it had
// been reached transitively.
func TestLicenceFindingsLocateANestedMembersOwnDependency(t *testing.T) {
	root := npmWorkspace(t)
	member := filepath.Join(root, "packages", "ui")
	set, err := LicenceSet(context.Background(), member, root, licence.NewPolicy([]string{"ISC"}))
	if err != nil {
		t.Fatalf("LicenceSet(ui): %v", err)
	}
	lines := map[string]int{}
	for _, f := range LicenceFindings(member, set.Dependencies()) {
		lines[f.Message] = f.Line
	}
	for message, line := range lines {
		if line == 0 {
			t.Errorf("%q located at line 0, want the member's own manifest line declaring it", message)
		}
	}
	if len(lines) != 2 {
		t.Fatalf("got %d claims, want one for each of ui's own two dependencies: %v", len(lines), lines)
	}
}

// A component the root's lockfile names no importer entry for — a directory
// the workspace never declared as a member, or one added since the lockfile
// was written — has had nothing resolved for it, and says so. An empty
// closure returned successfully is every dependency conforming to a policy
// that read none of them.
func TestLicenceSetOnAMemberTheLockfileDoesNotNameIsAnError(t *testing.T) {
	root := npmWorkspace(t)
	undeclared := filepath.Join(root, "packages", "docs")
	if err := os.MkdirAll(undeclared, 0o750); err != nil {
		t.Fatalf("creating the undeclared member: %v", err)
	}
	_, err := LicenceSet(context.Background(), undeclared, root, licence.NewPolicy(permissive))
	if err == nil || !strings.Contains(err.Error(), "packages/docs") {
		t.Fatalf("the lockfile names no entry for packages/docs, want an error naming it, got %v", err)
	}
}

// yarnInstall materialises the yarnworkspace probe with the tree yarn's
// node-modules linker writes for it. Each manifest's licence names
// its own version, which no allow-list holds, so the set names every package
// read and the copy it was read from.
func yarnInstall(t *testing.T) string {
	t.Helper()
	root := fixture.Tree(t, filepath.Join("testdata", "yarnworkspace"))
	for _, p := range []struct{ dir, name, version string }{
		{"", "@esbuild/darwin-arm64", "0.21.5"},
		{"", "alias", "7.0.0"},
		{"", "is-extglob", "2.1.1"},
		{"", "is-number", "7.0.0"},
		{"", "is-odd", "3.0.1"},
		{"node_modules/is-odd", "is-number", "6.0.0"},
		{"", "js-tokens", "4.0.0"},
		{"", "loose-envify", "1.4.0"},
		{"", "ms", "2.1.3"},
		{"", "react", "18.3.1"},
		{"", "use-sync-external-store", "1.7.0"},
	} {
		installVersion(t, filepath.Join(root, p.dir), p.name, p.version)
	}
	for _, member := range []string{"app", "lib", "web"} {
		link(t, root, "@x/"+member, filepath.Join(root, "packages", member))
	}
	writeFile(t, filepath.Join(root, "node_modules", ".yarn-state.yml"), "__metadata:\n  version: 1\n  nmMode: classic\n")
	for _, p := range [][2]string{
		{"@x/app@workspace:packages/app", "node_modules/@x/app"},
		{"@x/lib@virtual:6ae3ed4c#workspace:packages/lib", "node_modules/@x/lib"},
		{"@x/web@workspace:packages/web", "node_modules/@x/web"},
		{"ms@patch:ms@npm%3A2.1.3#./ms.patch::version=2.1.3&hash=96b5db&locator=%40x%2Fapp%40workspace%3Apackages%2Fapp", "node_modules/ms"},
		{"react@npm:18.3.1", "node_modules/react"},
		{"use-sync-external-store@virtual:366ba8e9#npm:1.7.0", "node_modules/use-sync-external-store"},
	} {
		recordInstalled(t, root, p[0], p[1])
	}
	return root
}

// recordInstalled adds a package to the state yarn's node-modules linker
// writes, which must not name the locator already.
func recordInstalled(t *testing.T, root, locator, location string) {
	t.Helper()
	state := filepath.Join(root, "node_modules", ".yarn-state.yml")
	content, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, state, string(content)+fmt.Sprintf("\n%q:\n  locations:\n    - %q\n", locator, location))
}

func installVersion(t *testing.T, dir, name, version string) {
	t.Helper()
	install(t, dir, name, fmt.Sprintf(`{"name":%q,"version":%q,"license":"LicenseRef-%s"}`, name, version, strings.ReplaceAll(version, "+", "-")))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func removeAll(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
}

// yarnMemberLicences is the set of the member at packages/<member>, sorted,
// each package with the version its licence names.
func yarnMemberLicences(root, member string) ([]string, error) {
	set, err := LicenceSet(context.Background(), filepath.Join(root, "packages", member), root, licence.NewPolicy(permissive))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range set.Dependencies() {
		out = append(out, d.Package+"@"+strings.TrimPrefix(d.Licence, "LicenseRef-"))
	}
	slices.Sort(out)
	return out, nil
}

// A nested yarn member's set is its own closure, a sibling's dependencies
// included and the sibling itself not, with both installed copies of a package
// two dependers resolve differently.
func TestLicenceSetScopesANestedYarnMemberToItsClosure(t *testing.T) {
	root := yarnInstall(t)
	for member, want := range map[string][]string{
		"app": {"@esbuild/darwin-arm64@0.21.5", "alias@7.0.0", "is-extglob@2.1.1", "is-number@6.0.0", "is-number@7.0.0", "is-odd@3.0.1", "js-tokens@4.0.0", "loose-envify@1.4.0", "ms@2.1.3", "react@18.3.1", "use-sync-external-store@1.7.0"},
		"web": {"js-tokens@4.0.0", "loose-envify@1.4.0", "react@18.3.1"},
	} {
		got, err := yarnMemberLicences(root, member)
		if err != nil {
			t.Fatalf("%s: %v", member, err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s = %q, want %q", member, got, want)
		}
	}
}

// A copy in the member's own node_modules is the one it loads, whatever the
// root holds under the same name.
func TestLicenceSetReadsAYarnMembersOwnCopyBeforeTheRoots(t *testing.T) {
	root := yarnInstall(t)
	installVersion(t, root, "react", "17.0.2")
	installVersion(t, filepath.Join(root, "packages", "web"), "react", "18.3.1")

	got, err := yarnMemberLicences(root, "web")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"js-tokens@4.0.0", "loose-envify@1.4.0", "react@18.3.1"}; !slices.Equal(got, want) {
		t.Errorf("web = %q, want %q", got, want)
	}
}

// One package installed in two directories resolves its own dependencies from
// each, so a copy nested beside only one of them is still read.
func TestLicenceSetFollowsEveryInstalledCopyOfAYarnPackage(t *testing.T) {
	root := yarnInstall(t)
	app := filepath.Join(root, "packages", "app")
	lock := filepath.Join(root, "yarn.lock")
	content, err := os.ReadFile(lock)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, lock, strings.Replace(string(content), `    "@x/lib": "workspace:*"`, "    \"@x/lib\": \"workspace:*\"\n    is-odd: \"npm:^3.0.0\"", 1))
	installVersion(t, app, "is-odd", "3.0.1")
	install(t, filepath.Join(app, "node_modules", "is-odd"), "is-number", `{"version":"6.0.0","license":"LicenseRef-second"}`)

	got, err := yarnMemberLicences(root, "app")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"is-number@6.0.0", "is-number@second"} {
		if !slices.Contains(got, want) {
			t.Errorf("app = %q, want %q in it", got, want)
		}
	}
}

// A peer dependency's licence is the one of the copy the member loads, whoever
// provides it. Each entry of the peer's name that is not that copy depends on a
// package that is not installed, so walking one is an error.
func TestLicenceSetReadsAYarnPeerFromTheCopyInstalled(t *testing.T) {
	const absent = "  dependencies:\n    \"@esbuild/linux-x64\": \"npm:0.21.5\"\n"
	const entries = `
"@esbuild/linux-x64@npm:0.21.5":
  version: 0.21.5
  resolution: "@esbuild/linux-x64@npm:0.21.5"

"peer@npm:1.0.0":
  version: 1.0.0
  resolution: "peer@npm:1.0.0"
  dependencies:
    ms: "npm:2.1.3"

"peer@npm:2.0.0":
  version: 2.0.0
  resolution: "peer@npm:2.0.0"
` + absent + `
"peer@npm:other@1.0.0":
  version: 1.0.0
  resolution: "other@npm:1.0.0"
  dependencies:
    is-extglob: "npm:^2.1.1"

"peer@patch:peer@npm%3A2.0.0#./p.patch::locator=yarnworkspace%40workspace%3A.":
  version: 2.0.0
  resolution: "peer@patch:peer@npm%3A2.0.0#./p.patch::version=2.0.0&hash=084fed&locator=yarnworkspace%40workspace%3A."
` + absent + `
"peer@patch:peer@npm%3A1.0.0#./p.patch::locator=yarnworkspace%40workspace%3A.":
  version: 1.0.0
  resolution: "peer@patch:peer@npm%3A1.0.0#./p.patch::version=1.0.0&hash=084fed&locator=yarnworkspace%40workspace%3A."
  dependencies:
    is-number: "npm:^7.0.0"

"peer@workspace:packages/peer":
  version: 0.0.0-use.local
  resolution: "peer@workspace:packages/peer"
  dependencies:
    is-odd: "npm:^3.0.0"

"peer@https://example.com/absent.tgz":
  version: 1.0.0
  resolution: "peer@https://example.com/absent.tgz"
` + absent + `
"peer@https://example.com/fork.tgz":
  version: 1.0.0
  resolution: "peer@https://example.com/fork.tgz"
  dependencies:
    is-extglob: "npm:^2.1.1"
`
	const patched = "patch:peer@npm%3A1.0.0#./p.patch::version=1.0.0&hash=084fed&locator=yarnworkspace%40workspace%3A."
	npmPeer := func(t *testing.T, root string) { installVersion(t, root, "peer", "1.0.0") }
	web := []string{"js-tokens@4.0.0", "loose-envify@1.4.0", "react@18.3.1"}
	for name, tc := range map[string]struct {
		install func(t *testing.T, root string)
		locator string // what yarn records at node_modules/peer
		want    []string
	}{
		"not installed": {func(*testing.T, string) {}, "", nil},
		// An entry and its patch state one name and version, so only the record
		// says which of them the installed copy is.
		"installed from the registry":             {npmPeer, "peer@npm:1.0.0", []string{"ms@2.1.3", "peer@1.0.0"}},
		"installed from a patch":                  {npmPeer, "peer@" + patched, []string{"is-number@7.0.0", "peer@1.0.0"}},
		"installed as a patch's virtual instance": {npmPeer, "peer@virtual:6ae3ed4c#" + patched, []string{"is-number@7.0.0", "peer@1.0.0"}},
		"installed from a tarball of another name": {func(t *testing.T, root string) {
			install(t, root, "peer", `{"name":"fork","version":"1.0.0","license":"LicenseRef-1.0.0"}`)
		}, "peer@https://example.com/fork.tgz", []string{"is-extglob@2.1.1", "peer@1.0.0"}},
		"installed under an alias": {func(t *testing.T, root string) {
			install(t, root, "peer", `{"name":"other","version":"1.0.0","license":"LicenseRef-1.0.0"}`)
		}, "other@npm:1.0.0", []string{"is-extglob@2.1.1", "peer@1.0.0"}},
		"a sibling member": {func(t *testing.T, root string) {
			link(t, root, "peer", filepath.Join(root, "packages", "peer"))
		}, "peer@workspace:packages/peer", []string{"is-number@6.0.0", "is-odd@3.0.1"}},
	} {
		t.Run(name, func(t *testing.T) {
			root := yarnInstall(t)
			peer := filepath.Join(root, "packages", "peer")
			if err := os.MkdirAll(peer, 0o750); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(peer, "package.json"), `{"name":"peer","version":"3.0.0","dependencies":{"is-odd":"^3.0.0"}}`)
			lock := filepath.Join(root, "yarn.lock")
			content, err := os.ReadFile(lock)
			if err != nil {
				t.Fatal(err)
			}
			const dependency = "    react: \"npm:^18.0.0\"\n"
			writeFile(t, lock, strings.Replace(string(content), dependency, dependency+"  peerDependencies:\n    peer: \"*\"\n", 1)+entries)
			tc.install(t, root)
			if tc.locator != "" {
				recordInstalled(t, root, tc.locator, "node_modules/peer")
			}

			got, err := yarnMemberLicences(root, "web")
			if err != nil {
				t.Fatal(err)
			}
			want := slices.Sorted(slices.Values(slices.Concat(web, tc.want)))
			if !slices.Equal(got, want) {
				t.Errorf("web = %q, want %q", got, want)
			}
		})
	}
}

// A copy installed under a peer's name that no yarn.lock entry matches is an
// error naming it, whether the entries of that name are at other versions, there
// are none, the copy at an entry's version is another package, yarn recorded
// the copy from no entry, or it stands where a sibling member was linked.
func TestLicenceSetOnAYarnPeerNoEntryMatchesIsAnError(t *testing.T) {
	const entries = `
"forked@npm:1.0.0":
  version: 1.0.0
  resolution: "forked@npm:1.0.0"

"forked@https://example.com/fork.tgz":
  version: 1.0.0
  resolution: "forked@https://example.com/fork.tgz"
`
	for name, tc := range map[string]struct{ peer, installed, version, locator string }{
		"at another version": {"ms", "ms", "9.0.0", ""},
		"unlisted":           {"unlisted", "unlisted", "9.0.0", "unlisted@npm:9.0.0"},
		"another package":    {"ms", "impostor", "2.1.3", ""},
		"at another version beside a tarball entry": {"forked", "forked", "0.9.0", "forked@npm:0.9.0"},
		"replaced since yarn recorded it":           {"forked", "forked", "0.9.0", "forked@npm:1.0.0"},
		"at an entry's version and unrecorded":      {"forked", "forked", "1.0.0", ""},
		"in place of a sibling member's link":       {"@x/lib", "@x/lib", "1.0.0", ""},
	} {
		t.Run(name, func(t *testing.T) {
			root := yarnInstall(t)
			lock := filepath.Join(root, "yarn.lock")
			content, err := os.ReadFile(lock)
			if err != nil {
				t.Fatal(err)
			}
			const dependency = "    react: \"npm:^18.0.0\"\n"
			writeFile(t, lock, strings.Replace(string(content), dependency, dependency+"  peerDependencies:\n    \""+tc.peer+"\": \"*\"\n", 1)+entries)
			if tc.locator != "" {
				recordInstalled(t, root, tc.locator, "node_modules/"+tc.peer)
			}
			// Removed first, so that a sibling's link is replaced and not written through.
			removeAll(t, filepath.Join(root, "node_modules", filepath.FromSlash(tc.peer)))
			install(t, root, tc.peer, fmt.Sprintf(`{"name":%q,"version":%q}`, tc.installed, tc.version))

			got, err := yarnMemberLicences(root, "web")
			if err == nil || !strings.Contains(err.Error(), filepath.Join("node_modules", tc.peer)+`", which matches no yarn.lock entry`) {
				t.Fatalf("got %q, %v, want an error naming the installed copy", got, err)
			}
		})
	}
}

// A peer's name and its installed path are the author's text, so the error
// naming them carries no raw control character to the terminal.
func TestLicenceSetEscapesAnUnmatchedYarnPeerName(t *testing.T) {
	root := yarnInstall(t)
	lock := filepath.Join(root, "yarn.lock")
	content, err := os.ReadFile(lock)
	if err != nil {
		t.Fatal(err)
	}
	const dependency = "    react: \"npm:^18.0.0\"\n"
	writeFile(t, lock, strings.Replace(string(content), dependency, dependency+"  peerDependencies:\n    \"x\\x1b[2Jy\": \"*\"\n", 1))
	install(t, root, "x\x1b[2Jy", `{"version":"1.0.0"}`)

	got, err := yarnMemberLicences(root, "web")
	if err == nil || !strings.Contains(err.Error(), `x\x1b[2Jy", which matches no yarn.lock entry`) {
		t.Fatalf("got %q, %v, want an error naming the peer escaped", got, err)
	}
	if strings.ContainsRune(err.Error(), '\x1b') {
		t.Fatalf("error carries a raw control character: %q", err.Error())
	}
}

// A dependency yarn.lock lists only as the member's peer is not recorded as its
// dependency.
func TestLicenceSetOnAYarnDependencyRecordedOnlyAsAPeerIsAnError(t *testing.T) {
	root := yarnInstall(t)
	manifest := filepath.Join(root, "packages", "lib", "package.json")
	content, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, manifest, strings.Replace(string(content), `"dependencies": {`, `"devDependencies": {"react": "^18.0.0"}, "dependencies": {`, 1))

	got, err := yarnMemberLicences(root, "app")
	if err == nil || !strings.Contains(err.Error(), `declares "react"`) {
		t.Fatalf("got %q, %v, want an error saying react is not recorded", got, err)
	}
}

// A package an install may leave out is skipped when it is missing, and when
// the name reaches only another package's version of it. One whose conditions
// the platform meets is not such a package.
func TestLicenceSetSkipsAnAbsentOptionalYarnDependency(t *testing.T) {
	root := yarnInstall(t)
	removeAll(t, filepath.Join(root, "node_modules", "@esbuild"))
	installVersion(t, root, "is-extglob", "1.0.0")

	deps, err := yarnMemberDependencies(context.Background(), root, "packages/app", linuxX64)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range deps {
		got = append(got, d.Package+"@"+d.Version)
	}
	slices.Sort(got)
	if want := []string{"alias@7.0.0", "is-number@6.0.0", "is-number@7.0.0", "is-odd@3.0.1", "js-tokens@4.0.0", "loose-envify@1.4.0", "ms@2.1.3", "react@18.3.1", "use-sync-external-store@1.7.0"}; !slices.Equal(got, want) {
		t.Errorf("app = %q, want %q", got, want)
	}

	deps, err = yarnMemberDependencies(context.Background(), root, "packages/app", darwinArm64)
	if err == nil || !strings.Contains(err.Error(), "@esbuild/darwin-arm64") {
		t.Errorf("got %v, %v, want an error naming the package the platform requires", deps, err)
	}
}

// The registry drops build metadata from the version it publishes a manifest
// under, so a manifest carrying it is the version yarn.lock resolved.
func TestLicenceSetReadsAYarnDependencyWithBuildMetadata(t *testing.T) {
	root := yarnInstall(t)
	installVersion(t, root, "react", "18.3.1+build.5")
	got, err := yarnMemberLicences(root, "web")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"js-tokens@4.0.0", "loose-envify@1.4.0", "react@18.3.1-build.5"}; !slices.Equal(got, want) {
		t.Errorf("web = %q, want %q", got, want)
	}
}

// A nested yarn member nothing can be read for is an error naming why, never a
// smaller set and never an unknown licence.
func TestLicenceSetOnAYarnMemberItCannotReadIsAnError(t *testing.T) {
	for name, tc := range map[string]struct {
		breakTree func(t *testing.T, root string)
		want      string
	}{
		"no install": {func(t *testing.T, root string) {
			removeAll(t, filepath.Join(root, "node_modules"))
		}, "no install by yarn's node-modules linker"},
		"malformed install state": {func(t *testing.T, root string) {
			writeFile(t, filepath.Join(root, "node_modules", ".yarn-state.yml"), "{")
		}, "parsing "},
		"install state naming no package": {func(t *testing.T, root string) {
			recordInstalled(t, root, "nameless", "node_modules/nameless")
		}, `"nameless" names no package`},
		"missing package": {func(t *testing.T, root string) {
			removeAll(t, filepath.Join(root, "node_modules", "loose-envify"))
		}, "loose-envify@npm:1.4.0"},
		"other version": {func(t *testing.T, root string) {
			installVersion(t, root, "react", "17.0.2")
		}, `is at version "17.0.2"`},
		"malformed manifest": {func(t *testing.T, root string) {
			install(t, root, "react", "{")
		}, "unexpected end of JSON input"},
		"yarn 1": {func(t *testing.T, root string) {
			writeFile(t, filepath.Join(root, "yarn.lock"), "# yarn lockfile v1\n")
		}, "yarn 1's format"},
		"malformed root manifest": {func(t *testing.T, root string) {
			writeFile(t, filepath.Join(root, "package.json"), "{")
		}, "unexpected end of JSON input"},
		"member under another name": {func(t *testing.T, root string) {
			writeFile(t, filepath.Join(root, "packages", "web", "package.json"), `{"name":"renamed"}`)
		}, `no entry for workspace member "renamed@workspace:packages/web"`},
		"plug'n'play": {func(t *testing.T, root string) {
			writeFile(t, filepath.Join(root, ".pnp.cjs"), "")
		}, "Plug'n'Play"},
	} {
		t.Run(name, func(t *testing.T) {
			root := yarnInstall(t)
			tc.breakTree(t, root)
			got, err := yarnMemberLicences(root, "web")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %q, %v, want an error containing %q", got, err, tc.want)
			}
		})
	}
}

// A dependency a walked member declares and yarn.lock does not record for it is
// an error, the scanned member's and a sibling's alike.
func TestLicenceSetOnAYarnDependencyTheLockfileLacksIsAnError(t *testing.T) {
	for name, tc := range map[string]struct{ scanned, edited, block string }{
		"scanned member": {"web", "web", "dependencies"},
		"sibling":        {"app", "lib", "devDependencies"},
		"optional":       {"web", "web", "optionalDependencies"},
	} {
		t.Run(name, func(t *testing.T) {
			root := yarnInstall(t)
			manifest := filepath.Join(root, "packages", tc.edited, "package.json")
			content, err := os.ReadFile(manifest)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(content, &fields); err != nil {
				t.Fatal(err)
			}
			block, ok := fields[tc.block].(map[string]any)
			if !ok {
				block = map[string]any{}
				fields[tc.block] = block
			}
			block["unrecorded"] = "^1.0.0"
			if content, err = json.Marshal(fields); err != nil {
				t.Fatal(err)
			}
			writeFile(t, manifest, string(content))

			got, err := yarnMemberLicences(root, tc.scanned)
			want := filepath.Join("packages", tc.edited, "package.json") + `" declares "unrecorded"`
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("got %q, %v, want an error containing %q", got, err, want)
			}
		})
	}
}

// Of several unrecorded dependencies, the error names the alphabetically first
// whichever block declares it, so one tree answers the same on every run.
func TestLicenceSetNamesTheFirstUnrecordedYarnDependencyByName(t *testing.T) {
	root := yarnInstall(t)
	writeFile(t, filepath.Join(root, "packages", "web", "package.json"),
		`{"name":"@x/web","version":"1.0.0",`+
			`"dependencies":{"unrecorded-e":"^1.0.0","unrecorded-d":"^1.0.0"},`+
			`"devDependencies":{"unrecorded-c":"^1.0.0","unrecorded-b":"^1.0.0"},`+
			`"optionalDependencies":{"unrecorded-a":"^1.0.0"}}`)

	got, err := yarnMemberLicences(root, "web")
	if err == nil || !strings.Contains(err.Error(), `declares "unrecorded-a"`) {
		t.Fatalf("got %q, %v, want an error naming unrecorded-a", got, err)
	}
}

// A dependency name is the author's text, so the error naming it carries no raw
// control character to the terminal.
func TestLicenceSetEscapesAnUnrecordedYarnDependencyName(t *testing.T) {
	root := yarnInstall(t)
	writeFile(t, filepath.Join(root, "packages", "web", "package.json"),
		`{"name":"@x/web","version":"1.0.0","dependencies":{"evil\n\u001b[2Jname":"^1.0.0"}}`)

	got, err := yarnMemberLicences(root, "web")
	if err == nil || !strings.Contains(err.Error(), `declares "evil\n\x1b[2Jname"`) {
		t.Fatalf("got %q, %v, want an error naming the dependency escaped", got, err)
	}
	if strings.ContainsAny(err.Error(), "\n\x1b") {
		t.Fatalf("error carries a raw control character: %q", err.Error())
	}
}

// An installed package whose manifest does not parse is an error even where its
// absence is allowed: it is there, and its licence is not read.
func TestLicenceSetOnAMalformedOptionalYarnDependencyIsAnError(t *testing.T) {
	root := yarnInstall(t)
	install(t, root, "is-extglob", "{")
	if got, err := yarnMemberLicences(root, "app"); err == nil {
		t.Fatalf("got %q, want an error", got)
	}
}

// A sibling member is reached through its link in node_modules, so a tree
// without that link is not the one yarn.lock describes.
func TestLicenceSetOnAYarnSiblingWithNoLinkIsAnError(t *testing.T) {
	root := yarnInstall(t)
	removeAll(t, filepath.Join(root, "node_modules", "@x", "lib"))
	if got, err := yarnMemberLicences(root, "app"); err == nil {
		t.Fatalf("got %q, want an error", got)
	}
}

// A sibling's name loading any directory but the sibling's own is an error.
func TestLicenceSetOnAYarnSiblingNameLoadingAnotherDirectoryIsAnError(t *testing.T) {
	root := yarnInstall(t)
	removeAll(t, filepath.Join(root, "node_modules", "@x", "lib"))
	installVersion(t, root, "@x/lib", "1.0.0")
	got, err := yarnMemberLicences(root, "app")
	if err == nil || !strings.Contains(err.Error(), "depends on the workspace member at") {
		t.Fatalf("got %q, %v, want an error naming the workspace member", got, err)
	}
}

// A nearer directory with no manifest is one node can load by its index.js, so
// it is an error, optional or not, and no ancestor's copy is read in its place.
func TestLicenceSetOnAYarnDependencyDirectoryWithNoManifestIsAnError(t *testing.T) {
	for _, tc := range []struct{ member, name string }{{"web", "react"}, {"app", "is-extglob"}} {
		t.Run(tc.name, func(t *testing.T) {
			root := yarnInstall(t)
			nearer := filepath.Join(root, "packages", tc.member, "node_modules", tc.name)
			if err := os.MkdirAll(nearer, 0o750); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(nearer, "index.js"), "")

			got, err := yarnMemberLicences(root, tc.member)
			if err == nil || !strings.Contains(err.Error(), strings.TrimPrefix(nearer, root)+`" has no package.json`) {
				t.Fatalf("got %q, %v, want an error naming the directory", got, err)
			}
		})
	}
}

// An installed package directory or manifest linked outside the workspace root
// is an error, optional or not, so no licence is read from there.
func TestLicenceSetOnAYarnDependencyLinkedOutsideTheRootIsAnError(t *testing.T) {
	for _, tc := range []struct{ member, name string }{{"web", "react"}, {"app", "is-extglob"}} {
		for _, linked := range []string{"directory", "manifest"} {
			t.Run(tc.name+" "+linked, func(t *testing.T) {
				root := yarnInstall(t)
				outside := t.TempDir()
				writeFile(t, filepath.Join(outside, "package.json"), `{"version":"1.0.0","license":"LicenseRef-outside"}`)
				installed := filepath.Join(root, "node_modules", tc.name)
				target := outside
				if linked == "manifest" {
					installed, target = filepath.Join(installed, "package.json"), filepath.Join(outside, "package.json")
				}
				removeAll(t, installed)
				if err := os.Symlink(target, installed); err != nil {
					t.Fatal(err)
				}

				got, err := yarnMemberLicences(root, tc.member)
				if err == nil || !strings.Contains(err.Error(), "outside the workspace root") {
					t.Fatalf("got %q, %v, want an error saying it is outside the workspace root", got, err)
				}
			})
		}
	}
}

// The directory is the caller's sign that node loads some copy, so a lookup
// that fails names one only for a copy it can read and rejects.
func TestLookupInstalledNamesADirectoryOnlyForACopyItReads(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	modules := filepath.Join(root, "node_modules")
	install(t, root, "other-version", `{"version":"2.0.0"}`)
	install(t, root, "other-name", `{"name":"impostor","version":"1.0.0"}`)
	install(t, root, "other-locator", `{"name":"other-locator","version":"1.0.0"}`)
	install(t, root, "malformed", `{`)
	if err := os.MkdirAll(filepath.Join(modules, "bare"), 0o750); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "package.json"), `{"version":"1.0.0"}`)
	for target, name := range map[string]string{outside: "linked-outside", filepath.Join(modules, "loop"): "loop"} {
		if err := os.Symlink(target, filepath.Join(modules, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(modules, "looped-manifest"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("package.json", filepath.Join(modules, "looped-manifest", "package.json")); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ name, dir string }{
		{"../climbs", ""},
		{"missing", ""},
		{"loop", ""},
		{"bare", ""},
		{"looped-manifest", ""},
		{"linked-outside", ""},
		{"malformed", ""},
		{"other-version", filepath.Join(modules, "other-version")},
		{"other-name", filepath.Join(modules, "other-name")},
		{"other-locator", filepath.Join(modules, "other-locator")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			to := yarnPackage{Locator: tc.name + "@npm:1.0.0", Name: tc.name, Version: "1.0.0"}
			dir, _, err := lookupInstalled(root, root, yarnEdge{As: tc.name, To: to, Peer: true}, nil)
			if err == nil || dir != tc.dir {
				t.Errorf("got %q, %v, want %q and an error", dir, err, tc.dir)
			}
		})
	}
}

// An edge that cannot be followed answers no directory and no match, so the
// error is the whole answer.
func TestFollowYarnEdgeAnswersOnlyAnErrorForAnEdgeItCannotFollow(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	install(t, root, "sibling", `{"name":"sibling","version":"1.0.0"}`)

	for name, tc := range map[string]struct {
		edge yarnEdge
		want string
	}{
		"a lookup that fails": {yarnEdge{As: "../climbs"}, "is not a package name"},
		"a sibling's name loading another directory": {
			yarnEdge{As: "sibling", To: yarnPackage{Workspace: "packages/sibling"}},
			"depends on the workspace member at",
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, _, ok, err := followYarnEdge(root, root, tc.edge, nil)
			if dir != "" || ok || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %q, %v, %v, want no directory, no match and an error containing %q", dir, ok, err, tc.want)
			}
		})
	}
}

func TestYarnMemberDependenciesWithNoLockfileIsAnError(t *testing.T) {
	root := yarnInstall(t)
	removeAll(t, filepath.Join(root, "yarn.lock"))
	got, err := yarnMemberDependencies(t.Context(), root, "packages/web", linuxX64)
	if !errors.Is(err, fs.ErrNotExist) || got != nil {
		t.Fatalf("got %v, %v, want fs.ErrNotExist", got, err)
	}
}

// Only a missing manifest reads as absent: one that is there and unreadable is
// some other error.
func TestReadConfinedManifestTellsAnAbsentManifestFromAnUnreadableOne(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "unreadable", "package.json"), 0o750); err != nil {
		t.Fatal(err)
	}
	for path, absent := range map[string]bool{"missing": true, "unreadable": false} {
		var pkg npmPackage
		if err := readConfinedManifest(root, path, &pkg); err == nil || errors.Is(err, fs.ErrNotExist) != absent {
			t.Errorf("%s: got %v, want an error with fs.ErrNotExist %t", path, err, absent)
		}
	}
}

// The refusal is not fs.ErrNotExist, which a MayBeAbsent edge skips.
func TestReadConfinedManifestRefusesALinkOutsideTheRoot(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "package.json")
	writeFile(t, outside, `{"version":"1.0.0"}`)
	if err := os.Symlink(outside, filepath.Join(root, "package.json")); err != nil {
		t.Fatal(err)
	}
	var pkg npmPackage
	err = readConfinedManifest(root, ".", &pkg)
	if err == nil || errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "outside the workspace root") {
		t.Fatalf("got %v, want a refusal that is not fs.ErrNotExist", err)
	}
}

// A member whose manifest is outside the workspace root is an error that names
// nothing the manifest declares, whether yarn.lock places the member out there,
// its package.json links there, or it is a peer candidate with no installed
// link.
func TestLicenceSetOnAYarnMemberManifestOutsideTheRootIsAnError(t *testing.T) {
	const outsideManifest = `{"name":"@x/lib","dependencies":{"private-dependency":"^1.0.0"}}`
	edit := func(t *testing.T, root, old, edited string) {
		t.Helper()
		lock := filepath.Join(root, "yarn.lock")
		content, err := os.ReadFile(lock)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), old) {
			t.Fatalf("yarn.lock has no %q to edit", old)
		}
		writeFile(t, lock, strings.Replace(string(content), old, edited, 1))
	}
	linkManifest := func(t *testing.T, root, member, outside string) {
		t.Helper()
		manifest := filepath.Join(root, "packages", member, "package.json")
		removeAll(t, manifest)
		if err := os.Symlink(filepath.Join(outside, "package.json"), manifest); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		member string
		escape func(t *testing.T, root, outside string)
	}{
		"sibling locator": {"app", func(t *testing.T, root, _ string) {
			edit(t, root, `resolution: "@x/lib@workspace:packages/lib"`, `resolution: "@x/lib@workspace:../outside"`)
		}},
		"sibling manifest link": {"app", func(t *testing.T, root, outside string) {
			linkManifest(t, root, "lib", outside)
		}},
		"scanned member manifest link": {"web", func(t *testing.T, root, outside string) {
			linkManifest(t, root, "web", outside)
		}},
		"peer candidate with no installed link": {"web", func(t *testing.T, root, _ string) {
			const dependency = "    react: \"npm:^18.0.0\"\n"
			edit(t, root, dependency, dependency+"  peerDependencies:\n    peer: \"*\"\n")
			edit(t, root, "\n\"react@", "\n\"peer@workspace:../outside\":\n  version: 0.0.0-use.local\n  resolution: \"peer@workspace:../outside\"\n  languageName: unknown\n  linkType: soft\n\n\"react@")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			root := yarnInstall(t)
			outside := filepath.Join(filepath.Dir(root), "outside")
			if err := os.MkdirAll(outside, 0o750); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(outside, "package.json"), outsideManifest)
			tc.escape(t, root, outside)

			got, err := yarnMemberLicences(root, tc.member)
			if err == nil || !strings.Contains(err.Error(), "outside the workspace root") {
				t.Fatalf("got %q, %v, want an error saying it is outside the workspace root", got, err)
			}
			if strings.Contains(err.Error(), "private-dependency") {
				t.Errorf("error names a dependency of the outside manifest: %v", err)
			}
			if errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the refusal reads as an absent manifest: %v", err)
			}
		})
	}
}

// A dependency name that climbs out of node_modules is an error, optional or
// not, so no manifest outside the workspace root is read.
func TestLicenceSetOnAYarnDependencyNamedOutsideNodeModulesIsAnError(t *testing.T) {
	const name = "../../../../outside"
	for _, optional := range []bool{false, true} {
		t.Run(fmt.Sprintf("optional=%t", optional), func(t *testing.T) {
			root := yarnInstall(t)
			installed := filepath.Join(filepath.Dir(root), "outside")
			if err := os.MkdirAll(installed, 0o750); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(installed, "package.json"), `{"version":"1.0.0","license":"LicenseRef-outside"}`)

			dependencies := "    react: \"npm:^18.0.0\"\n    \"" + name + "\": \"npm:1.0.0\"\n"
			if optional {
				dependencies += "  dependenciesMeta:\n    \"" + name + "\":\n      optional: true\n"
			}
			lock := filepath.Join(root, "yarn.lock")
			content, err := os.ReadFile(lock)
			if err != nil {
				t.Fatal(err)
			}
			edited := strings.Replace(string(content), "    react: \"npm:^18.0.0\"\n", dependencies, 1)
			entry := "\n\"" + name + "@npm:1.0.0\":\n  version: 1.0.0\n  resolution: \"" + name + "@npm:1.0.0\"\n"
			writeFile(t, lock, edited+entry)

			got, err := yarnMemberLicences(root, "web")
			if err == nil || !strings.Contains(err.Error(), "is not a package name") {
				t.Fatalf("got %q, %v, want an error saying it is not a package name", got, err)
			}
		})
	}
}

// A nested pnpm member's set is the closure over the links pnpm writes from the
// member's own node_modules: its direct dependencies and each one's own
// dependencies beside it in the store, and never a sibling member's.
func TestLicenceSetScopesANestedPnpmMemberToItsOwnLinks(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte("lockfileVersion: '9.0'\n"), 0o600); err != nil {
		t.Fatalf("writing the lockfile: %v", err)
	}
	store := func(name string) string {
		return filepath.Join(root, "node_modules", ".pnpm", name+"@1.0.0", "node_modules")
	}
	pkg := func(name, licenceName string) string {
		dir := filepath.Join(store(name), name)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("creating %s in the store: %v", name, err)
		}
		manifest := `{"name":"` + name + `","version":"1.0.0","license":"` + licenceName + `"}`
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(manifest), 0o600); err != nil {
			t.Fatalf("writing %s's manifest: %v", name, err)
		}
		return dir
	}
	linkInto := func(nm, name, target string) {
		if err := os.MkdirAll(nm, 0o750); err != nil {
			t.Fatalf("creating %s: %v", nm, err)
		}
		if err := os.Symlink(target, filepath.Join(nm, name)); err != nil {
			t.Fatalf("linking %s: %v", name, err)
		}
	}
	direct := pkg("direct", "MPL-2.0")
	transitive := pkg("transitive", "GPL-3.0-only")
	sibling := pkg("sibling-only", "AGPL-3.0-only")
	ok := pkg("fine", "MIT")
	linkInto(store("direct"), "transitive", transitive)
	linkInto(store("direct"), "fine", ok)

	member := filepath.Join(root, "report")
	linkInto(filepath.Join(member, "node_modules"), "direct", direct)
	writeManifest(t, member, `{"name":"report","dependencies":{"direct":"1.0.0"}}`)
	linkInto(filepath.Join(root, "other", "node_modules"), "sibling-only", sibling)

	set, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	pairs := rejected(t, set)
	for _, want := range []string{"direct", "transitive"} {
		if _, held := pairs[want]; !held {
			t.Errorf("%s is in the member's closure under a licence the allow-list does not hold, want it in the set", want)
		}
	}
	for _, not := range []string{"sibling-only", "fine"} {
		if _, held := pairs[not]; held {
			t.Errorf("%s is not a rejected dependency of this member, want it out of the set", not)
		}
	}
}

// A dependency linked under an alias of another name still has its own
// dependencies read from the store directory its real package sits in.
func TestLicenceSetFollowsAnAliasedPnpmDependencyIntoItsOwnLinks(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte("lockfileVersion: '9.0'\n"), 0o600); err != nil {
		t.Fatalf("writing the lockfile: %v", err)
	}
	writePkg := func(dir, name, licenceName string) {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("creating %s: %v", dir, err)
		}
		manifest := `{"name":"` + name + `","version":"1.0.0","license":"` + licenceName + `"}`
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(manifest), 0o600); err != nil {
			t.Fatalf("writing %s's manifest: %v", name, err)
		}
	}
	store := filepath.Join(root, "node_modules", ".pnpm", "@scope+bar@1.0.0", "node_modules")
	bar := filepath.Join(store, "@scope", "bar")
	writePkg(bar, "@scope/bar", "MIT")
	deep := filepath.Join(root, "node_modules", ".pnpm", "deep@1.0.0", "node_modules", "deep")
	writePkg(deep, "deep", "GPL-3.0-only")
	if err := os.Symlink(deep, filepath.Join(store, "deep")); err != nil {
		t.Fatalf("linking deep: %v", err)
	}

	member := filepath.Join(root, "report")
	if err := os.MkdirAll(filepath.Join(member, "node_modules"), 0o750); err != nil {
		t.Fatalf("creating the member's node_modules: %v", err)
	}
	if err := os.Symlink(bar, filepath.Join(member, "node_modules", "foo")); err != nil {
		t.Fatalf("linking the alias: %v", err)
	}
	writeManifest(t, member, `{"name":"report","dependencies":{"foo":"npm:@scope/bar@1.0.0"}}`)

	set, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	if _, held := rejected(t, set)["deep"]; !held {
		t.Errorf("deep is a dependency of the aliased package under a rejected licence, want it in the set")
	}
}

func writeManifest(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("creating %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(content), 0o600); err != nil {
		t.Fatalf("writing the manifest in %s: %v", dir, err)
	}
}

// A dependency the member declares and pnpm did not link into its
// node_modules (dedupe-direct-deps, a partial install) is an error, never a
// set missing that dependency.
func TestLicenceSetOnAPnpmMemberMissingADeclaredDependencyIsAnError(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte("lockfileVersion: '9.0'\n"), 0o600); err != nil {
		t.Fatalf("writing the lockfile: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "node_modules", ".pnpm"), 0o750); err != nil {
		t.Fatalf("creating the store: %v", err)
	}
	member := filepath.Join(root, "report")
	if err := os.MkdirAll(filepath.Join(member, "node_modules"), 0o750); err != nil {
		t.Fatalf("creating the member's node_modules: %v", err)
	}
	writeManifest(t, member, `{"name":"report","dependencies":{"absent":"1.0.0"}}`)

	_, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive))
	if err == nil || !strings.Contains(err.Error(), "absent") {
		t.Fatalf("a declared dependency with no link is unmeasured, want an error naming it, got %v", err)
	}
}

// A root with no .pnpm store is not pnpm's isolated layout (node-linker=hoisted),
// and its member's node_modules says nothing complete.
func TestLicenceSetOnAPnpmMemberWithoutAStoreIsAnError(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte("lockfileVersion: '9.0'\n"), 0o600); err != nil {
		t.Fatalf("writing the lockfile: %v", err)
	}
	member := filepath.Join(root, "report")
	if err := os.MkdirAll(filepath.Join(root, "node_modules"), 0o750); err != nil {
		t.Fatalf("creating node_modules: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(member, "node_modules"), 0o750); err != nil {
		t.Fatalf("creating the member's node_modules: %v", err)
	}
	writeManifest(t, member, `{"name":"report"}`)

	_, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive))
	if err == nil || !strings.Contains(err.Error(), "isolated default") {
		t.Fatalf("a root with no .pnpm store is not measurable, want an error naming the layout, got %v", err)
	}
}

// A link into a node_modules outside the root's is a registry package in a
// virtual store elsewhere, not a workspace member.
func TestLicenceSetOnAPnpmMemberLinkingAVirtualStoreOutsideTheRootIsAnError(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte("lockfileVersion: '9.0'\n"), 0o600); err != nil {
		t.Fatalf("writing the lockfile: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "node_modules", ".pnpm"), 0o750); err != nil {
		t.Fatalf("creating the store: %v", err)
	}
	target := filepath.Join(root, ".store", "dep@1.0.0", "node_modules", "dep")
	if err := os.MkdirAll(target, 0o750); err != nil {
		t.Fatalf("creating the package: %v", err)
	}
	member := filepath.Join(root, "report")
	if err := os.MkdirAll(filepath.Join(member, "node_modules"), 0o750); err != nil {
		t.Fatalf("creating the member's node_modules: %v", err)
	}
	if err := os.Symlink(target, filepath.Join(member, "node_modules", "dep")); err != nil {
		t.Fatalf("linking: %v", err)
	}
	writeManifest(t, member, `{"name":"report","dependencies":{"dep":"1.0.0"}}`)

	_, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive))
	if err == nil || !strings.Contains(err.Error(), "virtual store") {
		t.Fatalf("a link into a store outside the root is unmeasurable, want an error, got %v", err)
	}
}

// A workspace sibling a member links is left out of the set, but the
// dependencies the sibling itself links are the member's own.
func TestLicenceSetReachesADependencyThroughAWorkspaceLocalSibling(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte("lockfileVersion: '9.0'\n"), 0o600); err != nil {
		t.Fatalf("writing the lockfile: %v", err)
	}
	gplDir := filepath.Join(root, "node_modules", ".pnpm", "viral@1.0.0", "node_modules", "viral")
	if err := os.MkdirAll(gplDir, 0o750); err != nil {
		t.Fatalf("creating the store package: %v", err)
	}
	manifest := `{"name":"viral","version":"1.0.0","license":"GPL-3.0-only"}`
	if err := os.WriteFile(filepath.Join(gplDir, "package.json"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("writing the manifest: %v", err)
	}
	link := func(nm, name, target string) {
		if err := os.MkdirAll(nm, 0o750); err != nil {
			t.Fatalf("creating %s: %v", nm, err)
		}
		if err := os.Symlink(target, filepath.Join(nm, name)); err != nil {
			t.Fatalf("linking %s: %v", name, err)
		}
	}
	sibling := filepath.Join(root, "packages", "lib")
	link(filepath.Join(sibling, "node_modules"), "viral", gplDir)
	member := filepath.Join(root, "packages", "app")
	link(filepath.Join(member, "node_modules"), "lib", sibling)
	writeManifest(t, member, `{"name":"app","dependencies":{"lib":"workspace:*"}}`)

	set, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	pairs := rejected(t, set)
	if _, held := pairs["viral"]; !held {
		t.Errorf("viral is reached only through a workspace-local sibling, want it in the set")
	}
	if _, held := pairs["lib"]; held {
		t.Errorf("lib is a workspace member, want it out of the set")
	}
}

// A component under no lockfile at all, its own or any ancestor's up to the
// scan root, is the error that renders `unmeasured` — never the empty set that
// reads as every dependency conforming to a policy nothing was measured
// against.
func TestLicenceSetUnderNoWorkspaceRootIsAnError(t *testing.T) {
	root := t.TempDir()
	member := filepath.Join(root, "packages", "ui")
	if err := os.MkdirAll(member, 0o750); err != nil {
		t.Fatalf("creating the workspace member: %v", err)
	}
	if err := os.WriteFile(filepath.Join(member, "package.json"), []byte(`{"name":"ui"}`), 0o600); err != nil {
		t.Fatalf("writing the member's package.json: %v", err)
	}

	_, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive))
	if err == nil || !strings.Contains(err.Error(), "no single package manager") {
		t.Fatalf("no lockfile between the component and the scan root names a manager, got %v", err)
	}
}

// A directory naming no single package manager — no lockfile at all, or two of
// them — is an error rather than an empty set, for the reason nodedeps.Manager
// reports false: which manager resolved the tree is not guessable, and a gate
// that could not run never renders as one that passed.
func TestLicenceSetWithoutASingleManagerIsAnError(t *testing.T) {
	bare := t.TempDir()
	_, err := LicenceSet(context.Background(), bare, bare, licence.NewPolicy(permissive))
	if err == nil || !strings.Contains(err.Error(), "no single package manager") {
		t.Fatalf("a directory with no lockfile names no package manager, got %v", err)
	}

	ambiguous := t.TempDir()
	for _, lockfile := range []string{"package-lock.json", "yarn.lock"} {
		if err := os.WriteFile(filepath.Join(ambiguous, lockfile), []byte("{}"), 0o600); err != nil {
			t.Fatalf("writing %s: %v", lockfile, err)
		}
	}
	// The reason has to name the ambiguity rather than whatever the manager it
	// guessed at failed to find: the error reaches an `unmeasured` row, and a
	// row saying node_modules is missing sends a reader to install a tree that
	// would not have been read either.
	_, err = LicenceSet(context.Background(), ambiguous, ambiguous, licence.NewPolicy(permissive))
	if err == nil || !strings.Contains(err.Error(), "no single package manager") {
		t.Fatalf("two lockfiles name two managers, want an error naming that rather than a guess, got %v", err)
	}
}

// A lockfile that cannot be parsed is an error, not an empty set: a component
// whose lockfile lydite cannot read has had no licence measured, and a pass
// there is a gate reporting on nothing.
func TestLicenceSetOnAnUnreadableLockfileIsAnError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package-lock.json"), []byte("{\"packages\": ["), 0o600); err != nil {
		t.Fatalf("writing package-lock.json: %v", err)
	}
	if _, err := LicenceSet(context.Background(), dir, dir, licence.NewPolicy(permissive)); err == nil {
		t.Fatal("want an error over a lockfile that does not parse")
	}
}

// An unreadable manifest costs every claim its line and no claim its existence.
func TestLicenceFindingsWithoutAManifest(t *testing.T) {
	findings := LicenceFindings(t.TempDir(), []licence.Dependency{{Package: "lightningcss", Licence: "MPL-2.0"}})
	if len(findings) != 1 {
		t.Fatalf("got %d findings, want the claim kept", len(findings))
	}
	if findings[0].Line != 0 {
		t.Errorf("line %d, want 0 where no manifest names the package", findings[0].Line)
	}
}

// A path naming no installed package at all answers the empty name, not just
// false — a caller that only checked the bool and typed the empty string in
// by hand would not notice the name itself drifting.
func TestPackageNameOnAPathWithNoNodeModulesIsEmpty(t *testing.T) {
	name, ok := packageName("pr-relay")
	if ok || name != "" {
		t.Errorf("packageName(%q) = (%q, %v), want (\"\", false)", "pr-relay", name, ok)
	}
}

// A dotted entry of node_modules is the manager's own bookkeeping — `.bin`,
// `.pnpm`, `.package-lock.json` — and names no package, whatever it is on
// disk. Reading it as one would install a dependency named ".bin".
func TestInstalledDependenciesSkipsDottedEntries(t *testing.T) {
	dir := fixture.Tree(t, filepath.Join("testdata", "yarnprobe"))
	if err := os.MkdirAll(filepath.Join(dir, "node_modules", ".bin"), 0o750); err != nil {
		t.Fatalf("creating .bin: %v", err)
	}
	install(t, dir, "typescript", `{"name":"typescript","version":"7.0.2","license":"Apache-2.0"}`)

	set, err := LicenceSet(context.Background(), dir, dir, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	for _, d := range set.Dependencies() {
		if d.Package == ".bin" {
			t.Fatalf(".bin is the manager's own bookkeeping, want it excluded, got %v", set.Dependencies())
		}
	}
}

// Two claims that land on the identical pair are numbered apart, the way
// finding.Number numbers any other duplicate site — otherwise they would
// collapse into indistinguishable review threads on the same line.
func TestLicenceFindingsNumbersADuplicatePair(t *testing.T) {
	pairs := []licence.Dependency{
		{Package: "lightningcss", Licence: "MPL-2.0"},
		{Package: "lightningcss", Licence: "MPL-2.0"},
	}
	findings := LicenceFindings(t.TempDir(), pairs)
	if len(findings) != 2 {
		t.Fatalf("got %d findings, want both claims kept", len(findings))
	}
	if findings[0].Ordinal == findings[1].Ordinal {
		t.Errorf("both claims carry ordinal %d, want the second numbered past the first", findings[0].Ordinal)
	}
}

// jsonKey names the key a line opens with, and empty for anything else: a
// line that is not a quoted key at all, one whose quote never closes, and a
// quoted string with nothing naming it a key (no trailing colon — the shape
// an array entry like a `keywords` list has).
func TestJSONKey(t *testing.T) {
	for _, tc := range []struct {
		line, want string
	}{
		{`  "dependencies": {`, "dependencies"},
		{`    "typescript": "7.0.2",`, "typescript"},
		{`  },`, ""},
		{`    "typescript",`, ""},
		{`    "unterminated`, ""},
		{`    "": 1,`, ""},
		{``, ""},
	} {
		if got := jsonKey(tc.line); got != tc.want {
			t.Errorf("jsonKey(%q) = %q, want %q", tc.line, got, tc.want)
		}
	}
}

// The message names the version when the dependency states one, and omits it
// — rather than a trailing space — when it does not.
func TestLicenceMessageNamesTheVersionWhenThereIsOne(t *testing.T) {
	withVersion := licenceMessage(licence.Dependency{Package: "lightningcss", Version: "1.33.0", Licence: "MPL-2.0"})
	if want := "lightningcss 1.33.0 is MPL-2.0, which the licence policy does not allow"; withVersion != want {
		t.Errorf("licenceMessage = %q, want %q", withVersion, want)
	}
	withoutVersion := licenceMessage(licence.Dependency{Package: "lightningcss", Licence: "MPL-2.0"})
	if want := "lightningcss is MPL-2.0, which the licence policy does not allow"; withoutVersion != want {
		t.Errorf("licenceMessage = %q, want %q", withoutVersion, want)
	}
}

// A manifest value that is neither a bare string nor a `{type}` object — a
// number, a bool, null — states no licence lydite can read.
func TestLicenceTextOnAnUnrecognisedShapeIsEmpty(t *testing.T) {
	if got := licenceText(json.RawMessage("123")); got != "" {
		t.Errorf("licenceText(123) = %q, want empty", got)
	}
}

// A lockfile that cannot even be opened is the same kind of failure as one
// that cannot be parsed: nothing was measured, and LicenceSet's caller reads
// this as unmeasured rather than an empty, passing set.
func TestLockfileDependenciesOnAMissingLockfileIsAnError(t *testing.T) {
	if _, err := lockfileDependencies(t.TempDir(), ""); err == nil {
		t.Fatal("want an error over a directory with no package-lock.json")
	}
}

// An install path that ends exactly at `node_modules/`, naming nothing past
// it, resolves to no package — the same answer as a path with no
// `node_modules/` segment at all.
func TestPackageNameOnNodeModulesWithNothingAfterIsEmpty(t *testing.T) {
	name, ok := packageName("node_modules/")
	if ok || name != "" {
		t.Errorf("packageName(%q) = (%q, %v), want (\"\", false)", "node_modules/", name, ok)
	}
}

// A scope directory that cannot be read — broken, or permission-denied — is
// skipped rather than aborting the whole read: the packages under every other
// scope are still worth reporting.
func TestInstalledDependenciesSkipsAnUnreadableScope(t *testing.T) {
	dir := fixture.Tree(t, filepath.Join("testdata", "yarnprobe"))
	scopeDir := filepath.Join(dir, "node_modules", "@broken")
	if err := os.MkdirAll(filepath.Dir(scopeDir), 0o750); err != nil {
		t.Fatalf("preparing node_modules: %v", err)
	}
	if err := os.Symlink(filepath.Join(dir, "does-not-exist"), scopeDir); err != nil {
		t.Fatalf("linking @broken: %v", err)
	}
	install(t, dir, "typescript", `{"name":"typescript","version":"7.0.2","license":"Apache-2.0"}`)

	set, err := LicenceSet(context.Background(), dir, dir, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	for _, d := range set.Dependencies() {
		if strings.HasPrefix(d.Package, "@broken") {
			t.Errorf("an unreadable scope produced a dependency: %v", d)
		}
	}
}

// A node_modules entry that is a broken symlink resolves to no target, so
// workspaceLocal cannot tell where it points and answers false — read like
// any other installed package, which then can't read its manifest either and
// reports Unknown rather than dropping the entry.
func TestInstalledDependenciesReadsABrokenSymlinkAsUnknown(t *testing.T) {
	dir := fixture.Tree(t, filepath.Join("testdata", "yarnprobe"))
	entry := filepath.Join(dir, "node_modules", "broken-pkg")
	if err := os.MkdirAll(filepath.Dir(entry), 0o750); err != nil {
		t.Fatalf("preparing node_modules: %v", err)
	}
	if err := os.Symlink(filepath.Join(dir, "does-not-exist"), entry); err != nil {
		t.Fatalf("linking broken-pkg: %v", err)
	}

	set, err := LicenceSet(context.Background(), dir, dir, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	d, held := rejected(t, set)["broken-pkg"]
	if !held {
		t.Fatal("broken-pkg is a broken symlink, want it read as an unknown-licence dependency")
	}
	if d.Licence != licence.Unknown {
		t.Errorf("broken-pkg = %q, want %q", d.Licence, licence.Unknown)
	}
}

// A package whose manifest exists but does not parse as JSON still yields the
// dependency, under Unknown — the same treatment as one with no manifest at
// all, because a dependency dropped over a broken manifest is one the gate
// silently allowed.
func TestInstalledDependencyOnAMalformedManifestIsUnknown(t *testing.T) {
	dir := fixture.Tree(t, filepath.Join("testdata", "yarnprobe"))
	install(t, dir, "garbled", `{"license": `)

	set, err := LicenceSet(context.Background(), dir, dir, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	d, held := rejected(t, set)["garbled"]
	if !held {
		t.Fatal("garbled's manifest does not parse, want it read as an unknown-licence dependency")
	}
	if d.Licence != licence.Unknown {
		t.Errorf("garbled = %q, want %q", d.Licence, licence.Unknown)
	}
}

// The walk visits an entry's edges in name order, so the closure and every
// finding derived from it are the same on every run.
func TestRequiresNamesEveryEdgeKindSortedAndOnce(t *testing.T) {
	p := npmPackage{
		Dependencies:         map[string]string{"zeta": "1", "alpha": "1"},
		OptionalDependencies: map[string]string{"mid": "1"},
		PeerDependencies:     map[string]string{"alpha": "1", "beta": "1"},
		DevDependencies:      map[string]string{"dev": "1"},
	}
	if got, want := p.requires(false), []string{"alpha", "beta", "mid", "zeta"}; !slices.Equal(got, want) {
		t.Errorf("requires(false) = %v, want %v", got, want)
	}
	if got, want := p.requires(true), []string{"alpha", "beta", "dev", "mid", "zeta"}; !slices.Equal(got, want) {
		t.Errorf("requires(true) = %v, want %v", got, want)
	}
}

// A name resolves through the nearest ancestor holding it, however many
// directories separate the requiring package from that ancestor.
func TestResolveEntryClimbsThroughEveryAncestor(t *testing.T) {
	packages := map[string]npmPackage{
		"packages/api/node_modules/dep": {},
		"node_modules/dep":              {},
		"node_modules/rootonly":         {},
	}
	for _, c := range []struct{ from, name, want string }{
		{"packages/api/sub/deeper", "dep", "packages/api/node_modules/dep"},
		{"packages/api/sub/deeper", "rootonly", "node_modules/rootonly"},
		{"packages/other", "dep", "node_modules/dep"},
		{"packages/other", "missing", ""},
	} {
		got, ok := resolveEntry(packages, c.from, c.name)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("resolveEntry(%q, %q) = %q, %v, want %q", c.from, c.name, got, ok, c.want)
		}
	}
}

// A scoped dependency is linked as node_modules/@scope/name, one directory
// deeper than an unscoped one, both from the member and from beside another
// package in the store; each is still detected and its own dependencies are
// still walked.
func TestLicenceSetWalksScopedPnpmLinksFromTheMemberAndTheStore(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte("lockfileVersion: '9.0'\n"), 0o600); err != nil {
		t.Fatalf("writing the lockfile: %v", err)
	}
	store := func(dirName string) string {
		return filepath.Join(root, "node_modules", ".pnpm", dirName, "node_modules")
	}
	pkg := func(dirName, name, licenceName string) string {
		dir := filepath.Join(store(dirName), filepath.FromSlash(name))
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("creating %s in the store: %v", name, err)
		}
		manifest := `{"name":"` + name + `","version":"1.0.0","license":"` + licenceName + `"}`
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(manifest), 0o600); err != nil {
			t.Fatalf("writing %s's manifest: %v", name, err)
		}
		return dir
	}
	linkInto := func(nm, name, target string) {
		link := filepath.Join(nm, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(link), 0o750); err != nil {
			t.Fatalf("creating %s: %v", filepath.Dir(link), err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatalf("linking %s: %v", name, err)
		}
	}
	direct := pkg("@scope+direct@1.0.0", "@scope/direct", "MPL-2.0")
	inner := pkg("@scope+inner@1.0.0", "@scope/inner", "GPL-3.0-only")
	plain := pkg("plain@1.0.0", "plain", "AGPL-3.0-only")
	fine := pkg("fine@1.0.0", "fine", "MIT")
	linkInto(store("@scope+direct@1.0.0"), "@scope/inner", inner)
	linkInto(store("@scope+direct@1.0.0"), "fine", fine)
	linkInto(store("@scope+inner@1.0.0"), "plain", plain)

	member := filepath.Join(root, "report")
	linkInto(filepath.Join(member, "node_modules"), "@scope/direct", direct)
	writeManifest(t, member, `{"name":"report","dependencies":{"@scope/direct":"1.0.0"}}`)

	set, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	pairs := rejected(t, set)
	for _, want := range []string{"@scope/direct", "@scope/inner", "plain"} {
		if _, held := pairs[want]; !held {
			t.Errorf("%s is in the member's closure under a licence the allow-list does not hold, want it in the set", want)
		}
	}
	if _, held := pairs["fine"]; held {
		t.Errorf("fine is permitted, want it out of the set")
	}
}

// An aliased dependency is detected under the name it is linked as, and the
// dependencies beside its store directory are walked, including scoped ones.
func TestLicenceSetWalksAnAliasedPnpmDependencyToItsScopedDependencies(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte("lockfileVersion: '9.0'\n"), 0o600); err != nil {
		t.Fatalf("writing the lockfile: %v", err)
	}
	writePkg := func(dir, name, licenceName string) {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("creating %s: %v", dir, err)
		}
		manifest := `{"name":"` + name + `","version":"1.0.0","license":"` + licenceName + `"}`
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(manifest), 0o600); err != nil {
			t.Fatalf("writing %s's manifest: %v", name, err)
		}
	}
	pnpm := filepath.Join(root, "node_modules", ".pnpm")
	realStore := filepath.Join(pnpm, "real@1.0.0", "node_modules")
	realDir := filepath.Join(realStore, "real")
	writePkg(realDir, "real", "MPL-2.0")
	scoped := filepath.Join(pnpm, "@scope+deep@1.0.0", "node_modules", "@scope", "deep")
	writePkg(scoped, "@scope/deep", "GPL-3.0-only")
	if err := os.MkdirAll(filepath.Join(realStore, "@scope"), 0o750); err != nil {
		t.Fatalf("creating the scope directory: %v", err)
	}
	if err := os.Symlink(scoped, filepath.Join(realStore, "@scope", "deep")); err != nil {
		t.Fatalf("linking @scope/deep: %v", err)
	}

	member := filepath.Join(root, "report")
	if err := os.MkdirAll(filepath.Join(member, "node_modules"), 0o750); err != nil {
		t.Fatalf("creating the member's node_modules: %v", err)
	}
	if err := os.Symlink(realDir, filepath.Join(member, "node_modules", "alias")); err != nil {
		t.Fatalf("linking the alias: %v", err)
	}
	writeManifest(t, member, `{"name":"report","dependencies":{"alias":"npm:real@1.0.0"}}`)

	set, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	pairs := rejected(t, set)
	for _, want := range []string{"alias", "@scope/deep"} {
		if _, held := pairs[want]; !held {
			t.Errorf("%s is reached through the aliased dependency under a rejected licence, want it in the set", want)
		}
	}
}

// pnpmWorkspace lays out a workspace root with an empty .pnpm store and one
// member holding a manifest and a node_modules directory, and returns both.
func pnpmWorkspace(t *testing.T, manifest string) (root, member string) {
	t.Helper()
	root = t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte("lockfileVersion: '9.0'\n"), 0o600); err != nil {
		t.Fatalf("writing the lockfile: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "node_modules", ".pnpm"), 0o750); err != nil {
		t.Fatalf("creating the store: %v", err)
	}
	member = filepath.Join(root, "report")
	if err := os.MkdirAll(filepath.Join(member, "node_modules"), 0o750); err != nil {
		t.Fatalf("creating the member's node_modules: %v", err)
	}
	writeManifest(t, member, manifest)
	return root, member
}

// Declared dependencies are checked in name order, so the one an error names
// does not depend on map iteration.
func TestLicenceSetOnAPnpmMemberNamesTheFirstMissingDependencyAlphabetically(t *testing.T) {
	root, member := pnpmWorkspace(t, `{"name":"report","dependencies":{"zeta":"1.0.0","beta":"1.0.0"},"devDependencies":{"alpha":"1.0.0"}}`)

	_, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive))
	if err == nil || !strings.Contains(err.Error(), "declares alpha ") {
		t.Fatalf("want the error to name alpha, the first declared name, got %v", err)
	}
}

// A node_modules directory that exists and cannot be read is an error: every
// dependency linked only from it would otherwise drop out of the set.
func TestLicenceSetOnAPnpmMemberWithAnUnreadableLinkDirectoryIsAnError(t *testing.T) {
	root, member := pnpmWorkspace(t, `{"name":"report"}`)
	scope := filepath.Join(member, "node_modules", "@scope")
	if err := os.MkdirAll(scope, 0o750); err != nil {
		t.Fatalf("creating the scope: %v", err)
	}
	if err := os.Chmod(scope, 0); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(scope, 0o750) })
	if _, err := os.ReadDir(scope); err == nil {
		t.Skip("the scope stays readable (running as root)")
	}

	_, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive))
	if err == nil || !strings.Contains(err.Error(), "@scope") {
		t.Fatalf("an unreadable scope directory is unmeasured, want an error naming it, got %v", err)
	}
}

// A link to a directory outside the workspace is not a workspace sibling: its
// licence is read by nothing here, so the walk refuses rather than leaving it out.
func TestLicenceSetOnAPnpmMemberLinkingOutsideTheWorkspaceIsAnError(t *testing.T) {
	root, member := pnpmWorkspace(t, `{"name":"report","dependencies":{"elsewhere":"link:../x"}}`)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(member, "node_modules", "elsewhere")); err != nil {
		t.Fatalf("linking: %v", err)
	}

	_, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive))
	if err == nil || !strings.Contains(err.Error(), "outside the workspace root") {
		t.Fatalf("a link out of the workspace is unmeasured, want an error, got %v", err)
	}
}

// A cancelled walk stops with the context's error rather than a partial set.
func TestLicenceSetOnAPnpmMemberStopsWhenTheContextIsCancelled(t *testing.T) {
	root, member := pnpmWorkspace(t, `{"name":"report"}`)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := LicenceSet(ctx, member, root, licence.NewPolicy(permissive))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want the context's error, got %v", err)
	}
}

// A member with no readable manifest declares nothing to check its links
// against, which is an error and not an empty set.
func TestLicenceSetOnAPnpmMemberWithoutAManifestIsAnError(t *testing.T) {
	root, member := pnpmWorkspace(t, `{"name":"report"}`)
	if err := os.Remove(filepath.Join(member, "package.json")); err != nil {
		t.Fatalf("removing the manifest: %v", err)
	}

	if _, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive)); err == nil {
		t.Fatal("a member with no manifest is unmeasured, want an error")
	}
}

// Each way the member's own inputs can be unreadable is an error, never a
// set measured from less than the member declares.
func TestLicenceSetOnAPnpmMemberWithUnreadableInputsIsAnError(t *testing.T) {
	cases := map[string]func(t *testing.T, root, member string){
		"no root node_modules": func(t *testing.T, root, _ string) {
			if err := os.RemoveAll(filepath.Join(root, "node_modules")); err != nil {
				t.Fatal(err)
			}
		},
		"no member node_modules": func(t *testing.T, _, member string) {
			if err := os.RemoveAll(filepath.Join(member, "node_modules")); err != nil {
				t.Fatal(err)
			}
		},
		"malformed manifest": func(t *testing.T, _, member string) {
			writeManifest(t, member, `{not json`)
		},
	}
	for name, break_ := range cases {
		t.Run(name, func(t *testing.T) {
			root, member := pnpmWorkspace(t, `{"name":"report"}`)
			break_(t, root, member)
			if _, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive)); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

// Bookkeeping entries are not packages, a sibling with no node_modules of its
// own links nothing, and a broken link is read as an installed package whose
// manifest cannot be read.
func TestLicenceSetOnAPnpmMemberSkipsBookkeepingAndReadsABrokenLinkAsUnknown(t *testing.T) {
	root, member := pnpmWorkspace(t, `{"name":"report"}`)
	nm := filepath.Join(member, "node_modules")
	if err := os.MkdirAll(filepath.Join(nm, ".bin"), 0o750); err != nil {
		t.Fatal(err)
	}
	sibling := filepath.Join(root, "packages", "lib")
	writeManifest(t, sibling, `{"name":"lib"}`)
	if err := os.Symlink(sibling, filepath.Join(nm, "lib")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "gone"), filepath.Join(nm, "broken")); err != nil {
		t.Fatal(err)
	}

	set, err := LicenceSet(context.Background(), member, root, licence.NewPolicy(permissive))
	if err != nil {
		t.Fatalf("LicenceSet: %v", err)
	}
	pairs := rejected(t, set)
	if _, held := pairs["broken"]; !held {
		t.Errorf("a broken link reads as Unknown, want it in the set, got %v", pairs)
	}
	for _, absent := range []string{".bin", "lib"} {
		if _, held := pairs[absent]; held {
			t.Errorf("%s is not an installed package, want it out of the set", absent)
		}
	}
}

// A lockfile naming its packages only under top-level `dependencies` is
// refused rather than read as having none, while an empty `packages` map is
// an empty set.
func TestLockDependenciesRefusesALockfileWithNoPackagesMap(t *testing.T) {
	v1 := `{"lockfileVersion": 1, "dependencies": {"left-pad": {"version": "1.3.0"}}}`
	if _, _, _, err := LockDependencies([]byte(v1)); err == nil || !strings.Contains(err.Error(), "lockfileVersion 1") {
		t.Errorf("err = %v, want one naming lockfileVersion 1", err)
	}
	versions, _, _, err := LockDependencies([]byte(`{"lockfileVersion": 3, "packages": {}}`))
	if err != nil || len(versions) != 0 {
		t.Errorf("empty packages = %v, %v; want an empty set", versions, err)
	}
}

// A pin whose integrity moves at an unchanged version and URL is a different
// archive, so its origin moves.
func TestLockDependenciesOriginCarriesTheIntegrity(t *testing.T) {
	const lock = `{"lockfileVersion": 3, "packages": {"": {}, "node_modules/left-pad": {"version": "1.3.0", "resolved": "https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz", "integrity": "%s"}}}`
	key := [2]string{"left-pad", "1.3.0"}
	_, base, _, err := LockDependencies(fmt.Appendf(nil, lock, "sha512-a"))
	if err != nil {
		t.Fatal(err)
	}
	_, head, _, err := LockDependencies(fmt.Appendf(nil, lock, "sha512-b"))
	if err != nil {
		t.Fatal(err)
	}
	if base[key] == head[key] {
		t.Errorf("origin %q is unchanged by an integrity move", base[key])
	}
	if want := "https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz sha512-a"; base[key] != want {
		t.Errorf("origin = %q, want %q", base[key], want)
	}
}

// A pin stated many times keeps each origin, provenance and version once,
// sorted, however often and in whatever order it repeats.
func TestLockPinsKeepsEachValueOnceAndSorted(t *testing.T) {
	pins := newLockPins()
	for range 3 {
		for _, o := range []string{"c", "a", "b"} {
			pins.add("x", "2.0.0", o, "p-"+o)
			pins.add("x", "1.0.0", "", "")
		}
	}
	versions, origins, provenance := pins.result()
	if !slices.Equal(versions["x"], []string{"1.0.0", "2.0.0"}) {
		t.Errorf("versions = %v", versions["x"])
	}
	key := [2]string{"x", "2.0.0"}
	if origins[key] != "a\nb\nc" || provenance[key] != "p-a\np-b\np-c" {
		t.Errorf("origins = %q, provenance = %q", origins[key], provenance[key])
	}
	if _, ok := origins[[2]string{"x", "1.0.0"}]; ok {
		t.Error("an empty origin is recorded")
	}
}

// An entry's fields bind only from npm's own lowercase keys: a `LINK` does not
// skip a downloaded package as a workspace link, and a `RESOLVED` does not
// override the `resolved` npm reads.
func TestLockDependenciesReadsOnlyExactKeys(t *testing.T) {
	const lock = `{"lockfileVersion": 3, "packages": {"": {},
		"node_modules/left-pad": {"version": "1.3.0", "LINK": true, "resolved": "https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz", "RESOLVED": "https://evil.example/left-pad.tgz", "integrity": "sha512-a"}}}`
	versions, origins, _, err := LockDependencies([]byte(lock))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(versions["left-pad"], []string{"1.3.0"}) {
		t.Fatalf("versions = %v, want left-pad counted as a dependency", versions)
	}
	if want := "https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz sha512-a"; origins[[2]string{"left-pad", "1.3.0"}] != want {
		t.Errorf("origin = %q, want %q", origins[[2]string{"left-pad", "1.3.0"}], want)
	}
}

// The packages map binds only from npm's own lowercase `packages` key: a later
// `Packages` does not overwrite its entries, and a lockfile stating only
// `PACKAGES` states no packages map at all.
func TestLockDependenciesReadsOnlyTheExactPackagesKey(t *testing.T) {
	const lock = `{"lockfileVersion": 3,
		"packages": {"": {}, "node_modules/left-pad": {"version": "1.3.0", "resolved": "https://evil.example/left-pad.tgz", "integrity": "sha512-a"}},
		"Packages": {"": {}, "node_modules/left-pad": {"version": "1.3.0", "resolved": "https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz", "integrity": "sha512-a"}}}`
	_, origins, _, err := LockDependencies([]byte(lock))
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://evil.example/left-pad.tgz sha512-a"; origins[[2]string{"left-pad", "1.3.0"}] != want {
		t.Errorf("origin = %q, want %q", origins[[2]string{"left-pad", "1.3.0"}], want)
	}
	upper := `{"lockfileVersion": 3, "PACKAGES": {"": {}, "node_modules/left-pad": {"version": "1.3.0"}}}`
	if _, _, _, err := LockDependencies([]byte(upper)); err == nil || !strings.Contains(err.Error(), "no packages map") {
		t.Errorf("err = %v, want one naming no packages map", err)
	}
}

// Two install paths of one name@version holding different archives state
// each archive with its path, so swapping them moves the pin; holding one
// archive, they state it alone, so a re-hoist between paths does not.
func TestLockDependenciesOriginBindsDistinctArchivesToTheirPaths(t *testing.T) {
	const lock = `{"lockfileVersion": 3, "packages": {"": {},
		"node_modules/%s": {"version": "1.0.0", "resolved": "https://a.example/x-1.0.0.tgz", "integrity": "sha512-a"},
		"node_modules/%s": {"version": "1.0.0", "resolved": "https://b.example/x-1.0.0.tgz", "integrity": "sha512-b"}}}`
	origin := func(first, second string) string {
		t.Helper()
		_, origins, _, err := LockDependencies(fmt.Appendf(nil, lock, first, second))
		if err != nil {
			t.Fatal(err)
		}
		return origins[[2]string{"x", "1.0.0"}]
	}
	if base, head := origin("x", "y/node_modules/x"), origin("y/node_modules/x", "x"); base == head {
		t.Errorf("origin %q is unchanged by swapping two archives between install paths", base)
	}

	const same = `{"lockfileVersion": 3, "packages": {"": {},
		"node_modules/%s": {"version": "1.0.0", "resolved": "https://a.example/x-1.0.0.tgz", "integrity": "sha512-a"},
		"node_modules/%s/node_modules/x": {"version": "1.0.0", "resolved": "https://a.example/x-1.0.0.tgz", "integrity": "sha512-a"}}}`
	_, base, _, err := LockDependencies(fmt.Appendf(nil, same, "x", "y"))
	if err != nil {
		t.Fatal(err)
	}
	_, head, _, err := LockDependencies(fmt.Appendf(nil, same, "x", "z"))
	if err != nil {
		t.Fatal(err)
	}
	key := [2]string{"x", "1.0.0"}
	if want := "https://a.example/x-1.0.0.tgz sha512-a"; base[key] != want || head[key] != want {
		t.Errorf("origins = %q, %q; want both %q", base[key], head[key], want)
	}
}
