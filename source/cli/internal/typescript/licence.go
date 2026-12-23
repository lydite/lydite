package typescript

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"golang.org/x/mod/semver"
	"gopkg.in/yaml.v3"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/finding"
	"lydite/lydite/internal/licence"
	"lydite/lydite/internal/nodedeps"
)

// GateLicence is the licence gate as this package reports it. It is
// licence.Gate rather than a second literal, so the row a TypeScript component
// carries and the row a Go component carries can never drift apart.
const GateLicence = licence.Gate

// packageJSONFile is the manifest a component declares its direct dependencies
// in, and the file a licence claim against one of them is located in.
const packageJSONFile = "package.json"

// npmLockFile is the one lockfile that states a dependency's licence. Neither
// yarn.lock nor pnpm-lock.yaml carries a licence in any format, which is why
// those two managers read an installed tree or report nothing at all.
const npmLockFile = "package-lock.json"

// nodeModulesDir is where an install puts what it resolved.
const nodeModulesDir = "node_modules"

// npmLockfile is `package-lock.json` as far as licences go: schema version 3's
// flat `packages` map, keyed by the path an entry was installed at.
type npmLockfile struct {
	Packages map[string]npmPackage `json:"packages"`
}

// UnmarshalJSON binds Packages from the exact key `packages` only. encoding/json's
// own struct decoding matches keys case-insensitively, so a later `Packages` or
// `PACKAGES` object — a key npm itself never reads — would overwrite the entries
// npm installs.
func (l *npmLockfile) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*l = npmLockfile{}
	raw, ok := fields["packages"]
	if !ok {
		return nil
	}
	if err := json.Unmarshal(raw, &l.Packages); err != nil {
		return fmt.Errorf("packages: %w", err)
	}
	return nil
}

// npmPackage is one entry of that map.
//
// License and Licenses are raw, because npm's manifests spell a licence three
// ways — a string, an old-style array of `{type, url}` objects, and an even
// older single `{type, url}` object — and a typed field for one of them makes
// the whole lockfile fail to decode over a single dependency using another.
type npmPackage struct {
	// Name is the package the manifest says it is, which under an alias is not
	// the name it is installed or keyed by.
	Name     string            `json:"name"`
	Version  string            `json:"version"`
	License  json.RawMessage   `json:"license"`
	Licenses []json.RawMessage `json:"licenses"`
	// Link marks a workspace's own local package, whose entry is a pointer at
	// a directory in the repository rather than at a downloaded tarball. It is
	// skipped the way internal/golang skips the main module: a repository's own
	// licence is not a dependency's, and is not this gate's to judge.
	Link bool `json:"link"`
	// Resolved is the tarball URL or git reference npm fetched this entry
	// from — the origin that names the pin, alongside its name and version.
	// On a `link: true` entry it is instead the workspace member's own
	// directory, which is the `packages` key holding that member's own edges.
	Resolved string `json:"resolved"`
	// Integrity is the digest npm verifies the fetched bytes against, so an
	// archive replaced at an unchanged URL moves it.
	Integrity string `json:"integrity"`
	// The edges resolution walks from this entry. Peers are among them because
	// npm installs a peer dependency into the tree like any other, and a
	// package whose peer resolves is a package that requires it at runtime.
	Dependencies         map[string]string `json:"dependencies"`
	DevDependencies      map[string]string `json:"devDependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
	PeerDependencies     map[string]string `json:"peerDependencies"`
}

// UnmarshalJSON binds each field from its exact key only. encoding/json's own
// struct decoding matches keys case-insensitively, so `"LINK": true` would
// skip a downloaded package as a workspace link and a `RESOLVED` would
// override `resolved` — keys npm itself never reads.
func (p *npmPackage) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*p = npmPackage{}
	for _, f := range []struct {
		key string
		dst any
	}{
		{"name", &p.Name},
		{"version", &p.Version},
		{"license", &p.License},
		{"licenses", &p.Licenses},
		{"link", &p.Link},
		{"resolved", &p.Resolved},
		{"integrity", &p.Integrity},
		{"dependencies", &p.Dependencies},
		{"devDependencies", &p.DevDependencies},
		{"optionalDependencies", &p.OptionalDependencies},
		{"peerDependencies", &p.PeerDependencies},
	} {
		raw, ok := fields[f.key]
		if !ok {
			continue
		}
		if err := json.Unmarshal(raw, f.dst); err != nil {
			return fmt.Errorf("%s: %w", f.key, err)
		}
	}
	return nil
}

// requires is every package name an entry depends on, sorted. Development
// edges are included only when dev is set: they are what building the
// component itself needs, and a package that depends on a workspace member
// loads its runtime dependencies and never the member's development ones. An
// edge naming a package the lockfile resolved nowhere — an optional dependency
// npm skipped on this platform, a peer it did not install — resolves to nothing
// and drops out of the walk.
func (p npmPackage) requires(dev bool) []string {
	blocks := []map[string]string{p.Dependencies, p.OptionalDependencies, p.PeerDependencies}
	if dev {
		blocks = append(blocks, p.DevDependencies)
	}
	var names []string
	for _, block := range blocks {
		for name := range block {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	return names
}

// licenceOf is the SPDX expression an entry states, or Unknown when it states
// none.
//
// The `licenses` array composes through licence.Expression the way Go composes
// a module offering more than one licence file: each type is one term of an OR,
// so a package satisfying any one allowed identifier conforms. A `license`
// string passes through as written, including free text no SPDX parser accepts
// — licence.Policy contains that parse and answers Unclassifiable, so the pair
// reaches the set as Unknown rather than dropping out of it.
func licenceOf(p npmPackage) string {
	if id := licenceText(p.License); id != "" {
		return id
	}
	ids := make([]string, 0, len(p.Licenses))
	for _, raw := range p.Licenses {
		if id := licenceText(raw); id != "" {
			ids = append(ids, id)
		}
	}
	return licence.Expression(ids)
}

// licenceText is the licence a raw manifest value names, in either spelling: a
// bare string, or an object whose `type` holds the identifier.
func licenceText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return strings.TrimSpace(obj.Type)
	}
	return ""
}

// lockfileDependencies is every dependency `package-lock.json` resolved, with
// the licence it states.
//
// Only entries installed under a `node_modules/` path are dependencies. The
// root entry is keyed by the empty string and a workspace member by its own
// directory — `pr-relay`, `libs/github-app` — and both are the repository's own
// code, which states no licence field and must not be reported as a dependency
// that failed to state one. The `link: true` alias each workspace member also
// carries under `node_modules/` is skipped for the same reason.
//
// A package is named by the segment after the last `node_modules/`, because a
// duplicate is nested — `node_modules/wrangler/node_modules/esbuild` is esbuild.
//
// The install paths are sorted before the slice is built, because
// licence.Set.Add keeps only the first dependency it sees under a pair, and a
// plain range over lock.Packages would hand it whichever nested duplicate Go's
// randomised map order produced first — the version a row and a finding name
// for a rejected pair would then change between two scans of the identical
// lockfile, even though the verdict itself would not.
// A member names the workspace member the set is scoped to, as its directory
// relative to dir in slash form — `packages/ui`, the key npm writes that
// member's importer entry under. The empty member is the root itself, whose
// dependencies are the whole lockfile's: a component that owns the lockfile
// owns every entry resolved under it.
func lockfileDependencies(dir, member string) ([]licence.Dependency, error) {
	data, err := os.ReadFile(filepath.Join(dir, npmLockFile)) // #nosec G304 -- dir is the workspace root resolved for a declared component
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", npmLockFile, err)
	}
	var lock npmLockfile
	if err := json.Unmarshal(data, &lock); err != nil {
		return nil, fmt.Errorf("parsing %s in %s: %w", npmLockFile, dir, err)
	}
	paths := make([]string, 0, len(lock.Packages))
	for path := range lock.Packages {
		paths = append(paths, path)
	}
	if member != "" {
		reachable, err := memberClosure(lock.Packages, member, dir)
		if err != nil {
			return nil, err
		}
		paths = slices.DeleteFunc(paths, func(path string) bool { return !reachable[path] })
	}
	sort.Strings(paths)
	out := make([]licence.Dependency, 0, len(paths))
	for _, path := range paths {
		p := lock.Packages[path]
		name, ok := packageName(path)
		if !ok || p.Link {
			continue
		}
		out = append(out, licence.Dependency{Package: name, Version: p.Version, Licence: licenceOf(p)})
	}
	return out, nil
}

// memberPath is the workspace member dir names, relative to the root that
// resolves it, in the slash form npm keys an importer entry by. The root
// itself is the empty member.
func memberPath(root, dir string) (string, error) {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return "", fmt.Errorf("locating %s under the workspace root %s: %w", dir, root, err)
	}
	if rel == "." {
		return "", nil
	}
	return filepath.ToSlash(rel), nil
}

// memberClosure is every `packages` key one workspace member resolves to,
// walked from that member's own importer entry.
//
// A root lockfile resolves every member's dependencies into one tree, so the
// entries under it are the workspace's and not any one member's. Reporting the
// whole tree for a nested member puts a sibling's dependency in this
// component's set, where it locates against a manifest that never declares it
// and reads as transitive, and files the same claim once per member of the
// workspace. The lockfile already holds the structure that separates them: an
// importer entry names the member's own edges, and each `node_modules/` entry
// names its own, so the member's set is the closure over them.
//
// Resolution follows node's, because that is what decides which copy of a
// package an entry actually loads: a name required from the package installed
// at P resolves to `P/node_modules/<name>` if the lockfile holds one, and
// otherwise to the nearest ancestor directory's `node_modules/<name>`. A
// `link: true` entry resolves on to the member it points at, whose own
// dependencies a package depending on that member does require.
//
// A member the lockfile names no importer entry for is an error rather than an
// empty closure: nothing was resolved for it, and a set nothing was resolved
// into is every dependency conforming to a policy that read none of them.
func memberClosure(packages map[string]npmPackage, member, dir string) (map[string]bool, error) {
	if _, ok := packages[member]; !ok {
		return nil, fmt.Errorf("%s in %s resolves no dependencies for the workspace member %s: it names no entry for that path, so this component's dependencies are not among the ones it resolved", npmLockFile, dir, member)
	}
	reachable := map[string]bool{}
	queue := []string{member}
	for len(queue) > 0 {
		from := queue[0]
		queue = queue[1:]
		for _, name := range packages[from].requires(from == member) {
			target, ok := resolveEntry(packages, from, name)
			if !ok || reachable[target] {
				continue
			}
			reachable[target] = true
			queue = append(queue, target)
			if linked := packages[target]; linked.Link && linked.Resolved != "" {
				if _, ok := packages[linked.Resolved]; ok && !reachable[linked.Resolved] {
					reachable[linked.Resolved] = true
					queue = append(queue, linked.Resolved)
				}
			}
		}
	}
	return reachable, nil
}

// resolveEntry is the `packages` key a name required from the package
// installed at from resolves to, and false when the lockfile resolved that
// name nowhere reachable from there.
//
// The search climbs from's own directory and then each ancestor, skipping a
// `node_modules` directory itself — node looks in `<dir>/node_modules`, never
// in `node_modules/node_modules`.
func resolveEntry(packages map[string]npmPackage, from, name string) (string, bool) {
	for dir := from; ; {
		if dir != nodeModulesDir && !strings.HasSuffix(dir, "/"+nodeModulesDir) {
			candidate := strings.TrimPrefix(dir+"/", "/") + nodeModulesDir + "/" + name
			if _, ok := packages[candidate]; ok {
				return candidate, true
			}
		}
		if dir == "" {
			return "", false
		}
		// No slash leaves the empty directory, the root.
		dir = dir[:max(strings.LastIndex(dir, "/"), 0)]
	}
}

// LockDependencies is every package a `package-lock.json`'s content resolved,
// mapped to the versions resolved for it, and the tarball or git origin each
// (name, version) pin was fetched from with the integrity it was verified
// against. A lockfile with no `packages` map is an error rather than an empty
// set: lockfileVersion 1 names its packages only under `dependencies`, and
// reading none there would miss every package it adds.
//
// It skips exactly what lockfileDependencies skips, and for the same reason:
// the root entry and a workspace member are the repository's own code rather
// than a dependency, and a package the repository itself contains is not one a
// change can be said to have added. The versions are a list because a nested
// duplicate resolves one name at two versions. The origin travels alongside
// rather than inside the version, because a pin keeping its name and version
// while `resolved` points somewhere else is a different install of the same
// label, not the same dependency it was. The provenance is the `resolved`
// URL's fetchProvenance, which a version bump leaves alone.
//
// The base side of a comparison is `git show`n rather than checked out, so this
// takes bytes and never a directory.
func LockDependencies(content []byte) (map[string][]string, map[[2]string]string, map[[2]string]string, error) {
	var lock npmLockfile
	if err := json.Unmarshal(content, &lock); err != nil {
		return nil, nil, nil, fmt.Errorf("parsing %s: %w", npmLockFile, err)
	}
	if lock.Packages == nil {
		return nil, nil, nil, fmt.Errorf("%s states no packages map: lockfileVersion 1, whose top-level dependencies alone name its packages, is not read", npmLockFile)
	}
	type install struct{ path, origin, provenance string }
	installs := map[[2]string][]install{}
	for path, p := range lock.Packages {
		name, ok := packageName(path)
		if !ok || p.Link {
			continue
		}
		key := [2]string{name, p.Version}
		installs[key] = append(installs[key], install{path, strings.TrimSpace(p.Resolved + " " + p.Integrity), fetchProvenance(p.Resolved, name, p.Version)})
	}
	pins := newLockPins()
	for key, entries := range installs {
		// One origin across every install path is stated alone, so a re-hoist
		// moving a copy between paths reads as no move. Two or more are each
		// stated with their path, or swapping which path holds which archive
		// would leave the set of origins, and so the pin, unchanged.
		shared := !slices.ContainsFunc(entries, func(e install) bool { return e.origin != entries[0].origin })
		for _, e := range entries {
			origin := e.origin
			if !shared {
				origin = strings.TrimSpace(e.path + " " + e.origin)
			}
			pins.add(key[0], key[1], origin, e.provenance)
		}
	}
	versions, origins, provenance := pins.result()
	return versions, origins, provenance, nil
}

// packageName is the package an entry's install path names, and false when the
// path names no installed package at all.
func packageName(path string) (string, bool) {
	i := strings.LastIndex(path, nodeModulesDir+"/")
	if i < 0 {
		return "", false
	}
	name := path[i+len(nodeModulesDir)+1:]
	if name == "" {
		return "", false
	}
	return name, true
}

// installedDependencies is every package present in dir's node_modules, with
// the licence its own manifest states.
//
// This is yarn's and pnpm's only source: neither lockfile format states a
// licence, and scan runs no install to produce one. A tree an earlier step
// already installed is read opportunistically, and a tree that is not there is
// the caller's error rather than an empty answer.
//
// A symlink is not, by itself, a local workspace package: pnpm's default
// layout links every registry package's node_modules entry into its own
// `.pnpm` store, so treating every symlink as local would read almost nothing
// out of a real pnpm install and pass a component nothing measured — the
// fail-open ADR 0038 forbids. workspaceLocal tells the two apart by where the
// link resolves to.
func installedDependencies(ctx context.Context, dir string) ([]licence.Dependency, error) {
	root := filepath.Join(dir, nodeModulesDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	// Resolved once, and compared against below rather than root itself: a
	// test's own TempDir, and some real systems, reach node_modules through a
	// symlinked ancestor — /var on darwin is one — and resolving only the
	// entry against an unresolved root would read every entry as escaping it.
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	var out []licence.Dependency
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !installedPackage(e) || workspaceLocal(resolvedRoot, filepath.Join(root, e.Name())) {
			continue
		}
		// A scope is a plain directory holding the packages under it, so its
		// members are read one level down and named `@scope/package`.
		if strings.HasPrefix(e.Name(), "@") {
			scoped, err := os.ReadDir(filepath.Join(root, e.Name()))
			if err != nil {
				continue
			}
			for _, s := range scoped {
				path := filepath.Join(root, e.Name(), s.Name())
				if !installedPackage(s) || workspaceLocal(resolvedRoot, path) {
					continue
				}
				out = append(out, installedDependency(root, e.Name()+"/"+s.Name()))
			}
			continue
		}
		out = append(out, installedDependency(root, e.Name()))
	}
	return out, nil
}

// pnpmMemberDependencies is the dependencies one pnpm workspace member
// resolves, read out of the installed tree rather than the root's whole store.
//
// pnpm links each of a member's declared dependencies into the member's own
// node_modules, pointing into the workspace root's `.pnpm` store, and links
// each of a stored package's own dependencies beside it inside that store. The
// member's set is therefore the closure over those links from the member's
// node_modules, and a sibling member's dependencies, which no link from this
// one reaches, are not in it.
//
// A link resolving outside the root's node_modules is a workspace member and
// not a dependency, the same line workspaceLocal draws for the root.
//
// The walk only measures pnpm's isolated default layout, and every way it can
// be unable to is an error, never a smaller set: a missing `.pnpm` store
// (node-linker=hoisted), a link into a `node_modules` outside the root's (a
// virtualStoreDir elsewhere, which would read registry packages as workspace
// members), and a dependency the member's package.json declares with no link
// in its node_modules (dedupe-direct-deps, a partial install).
func pnpmMemberDependencies(ctx context.Context, root, dir string) ([]licence.Dependency, error) {
	resolvedRoot, err := filepath.EvalSymlinks(filepath.Join(root, nodeModulesDir))
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(filepath.Join(resolvedRoot, ".pnpm")); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s holds no .pnpm store, so the layout is not pnpm's isolated default", resolvedRoot)
	}
	declared, err := declaredDependencies(dir)
	if err != nil {
		return nil, err
	}
	start := filepath.Join(dir, nodeModulesDir)
	if _, err := os.ReadDir(start); err != nil {
		return nil, err
	}
	w := &pnpmWalk{
		resolvedRoot: resolvedRoot,
		workspace:    filepath.Dir(resolvedRoot),
		seenDirs:     map[string]bool{},
		seenPackages: map[string]bool{},
		queue:        []string{start},
	}
	linked := map[string]bool{}
	for len(w.queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		nm := w.queue[0]
		w.queue = w.queue[1:]
		names, err := linkNames(nm)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if nm == start {
				linked[name] = true
			}
			if err := w.visit(nm, name); err != nil {
				return nil, err
			}
		}
	}
	for _, name := range declared {
		if !linked[name] {
			return nil, fmt.Errorf("%s declares %s and %s has no link for it", filepath.Join(dir, packageJSONFile), name, start)
		}
	}
	return w.out, nil
}

// pnpmWalk is the state of one pnpmMemberDependencies walk: the directories
// still to read, those already queued, and the packages collected so far.
type pnpmWalk struct {
	resolvedRoot string
	workspace    string
	seenDirs     map[string]bool
	seenPackages map[string]bool
	queue        []string
	out          []licence.Dependency
}

// enqueue schedules a node_modules directory for reading once.
func (w *pnpmWalk) enqueue(nm string) {
	if !w.seenDirs[nm] {
		w.seenDirs[nm] = true
		w.queue = append(w.queue, nm)
	}
}

// visit classifies one link in nm. A workspace sibling is left out of the
// output but its own links are queued; anything else is an installed package,
// collected once, whose own links are queued.
//
// A sibling must resolve inside the workspace root: a `link:` to a directory
// elsewhere on the machine is a dependency whose licence nothing here reads,
// and leaving it out would pass the gate over it, so it is an error.
func (w *pnpmWalk) visit(nm, name string) error {
	path := filepath.Join(nm, filepath.FromSlash(name))
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		resolved = path
	} else if outsideStore(w.resolvedRoot, resolved) {
		if outsideStore(w.workspace, resolved) {
			return fmt.Errorf("%s links %s to %s, outside the workspace root %s, so its licence is not read", nm, name, resolved, w.workspace)
		}
		if slices.Contains(strings.Split(filepath.ToSlash(resolved), "/"), nodeModulesDir) {
			return fmt.Errorf("%s links %s into %s, a node_modules outside %s, so the virtual store is not under the workspace root", nm, name, resolved, w.resolvedRoot)
		}
		w.enqueue(filepath.Join(resolved, nodeModulesDir))
		return nil
	}
	if w.seenPackages[resolved] {
		return nil
	}
	w.seenPackages[resolved] = true
	w.out = append(w.out, installedDependency(nm, name))
	// The link name may be an alias for a package of another name, so the
	// directory holding the package's own links is found by walking up from
	// where it resolved, not by counting name segments.
	home := resolved
	for home != filepath.Dir(home) && filepath.Base(home) != nodeModulesDir {
		home = filepath.Dir(home)
	}
	if filepath.Base(home) == nodeModulesDir {
		w.enqueue(home)
	}
	return nil
}

// linkNames is the package names linked in the node_modules directory nm,
// `@scope/name` for a scoped one. A directory that does not exist links
// nothing; one that exists and cannot be read is an error, because every
// dependency linked only from it would otherwise drop out of the set.
func linkNames(nm string) ([]string, error) {
	entries, err := os.ReadDir(nm)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !installedPackage(e) {
			continue
		}
		if !strings.HasPrefix(e.Name(), "@") {
			names = append(names, e.Name())
			continue
		}
		scoped, err := os.ReadDir(filepath.Join(nm, e.Name()))
		if err != nil {
			return nil, err
		}
		for _, s := range scoped {
			if installedPackage(s) {
				names = append(names, e.Name()+"/"+s.Name())
			}
		}
	}
	return names, nil
}

// declaredDependencies is the names dir's package.json declares under
// dependencies and devDependencies, which pnpm links into the member's own
// node_modules. A manifest that cannot be read is an error: with no declared
// set there is nothing to check the links against.
func declaredDependencies(dir string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(dir, packageJSONFile)) // #nosec G304 -- dir is a declared component's directory
	if err != nil {
		return nil, err
	}
	var manifest struct {
		Dependencies    map[string]json.RawMessage `json:"dependencies"`
		DevDependencies map[string]json.RawMessage `json:"devDependencies"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, packageJSONFile), err)
	}
	var names []string
	for n := range manifest.Dependencies {
		names = append(names, n)
	}
	for n := range manifest.DevDependencies {
		names = append(names, n)
	}
	sort.Strings(names)
	return names, nil
}

// installedPackage reports whether an entry of a node_modules directory is a
// package to consider at all: a real directory or a symlink to one, and never
// a dotted name — `.bin`, `.package-lock.json`, `.pnpm` — which is the
// manager's own bookkeeping and names no package. Whether a symlink among
// these is a workspace member rather than an installed one is workspaceLocal's
// question, not this one.
func installedPackage(e fs.DirEntry) bool {
	if strings.HasPrefix(e.Name(), ".") {
		return false
	}
	return e.IsDir() || e.Type()&fs.ModeSymlink != 0
}

// workspaceLocal reports whether path — a node_modules entry, symlinked or
// not — resolves outside resolvedRoot (node_modules, itself already resolved)
// and back into the repository's own tree, which is how both yarn and pnpm
// link a workspace member, the way npm writes `link: true` for the same case.
// A registry package pnpm symlinks resolves inside node_modules' own `.pnpm`
// store, which is not local and is read like any other installed package.
//
// A link that cannot be resolved at all — broken, or not a symlink — answers
// false rather than true: installedDependency then reads it as it stands, and
// an unreadable manifest already yields Unknown rather than being dropped.
func workspaceLocal(resolvedRoot, path string) bool {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	return outsideStore(resolvedRoot, resolved)
}

// outsideStore reports whether resolved lies outside resolvedRoot, a path
// that cannot be made relative to it counting as outside.
func outsideStore(resolvedRoot, resolved string) bool {
	rel, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil {
		return true
	}
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// installedDependency reads one installed package's manifest. A manifest that
// cannot be read or parsed still yields the dependency, under Unknown: a
// dependency dropped because its licence could not be read is a dependency the
// gate silently allowed.
func installedDependency(root, name string) licence.Dependency {
	var manifest npmPackage
	if err := readManifest(filepath.Join(root, filepath.FromSlash(name)), &manifest); err != nil {
		return licence.Dependency{Package: name, Licence: licence.Unknown}
	}
	return licence.Dependency{Package: name, Version: manifest.Version, Licence: licenceOf(manifest)}
}

// readManifest decodes the package.json in dir into manifest.
func readManifest(dir string, manifest any) error {
	path := filepath.Join(dir, packageJSONFile)
	data, err := os.ReadFile(path) // #nosec G304 -- dir is a component, its workspace root, or a package installed under one
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, manifest); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// readConfinedManifest decodes the package.json of the directory at path,
// slash-separated and relative to root. root has its own symlinks resolved.
//
// path can come from yarn.lock or from a link in node_modules, both of which the
// change's author can write, and an error names what a manifest declares, so one
// outside root is refused unread. The refusal does not wrap fs.ErrNotExist, so
// it never reads as an absent manifest. The read goes through os.Root, which
// also refuses a link swapped in after the check, and takes the resolved path,
// because os.Root refuses an absolute link even to a file inside root.
func readConfinedManifest(root, path string, manifest any) error {
	file := filepath.Join(root, filepath.FromSlash(path), packageJSONFile)
	resolved, err := filepath.EvalSymlinks(file)
	if err != nil {
		return err
	}
	if outsideStore(root, resolved) {
		return fmt.Errorf("%s resolves to %s, outside the workspace root %s, so it is not read", file, resolved, root)
	}
	name, err := filepath.Rel(root, resolved)
	if err != nil {
		return err
	}
	confined, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { _ = confined.Close() }()
	data, err := confined.ReadFile(name)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, manifest); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	return nil
}

// yarnMemberDependencies is the dependencies one Yarn Berry workspace member
// resolves, with the licence each one's installed manifest states.
//
// yarn.lock names the member's closure and node_modules holds the licences, so
// each edge of the closure is looked up in the tree the way node does it, from
// the directory of the package that depends on it. A package can be installed
// in several directories, and each sees its own nested copies, so the walk
// visits directories rather than locators. A sibling member is looked up the
// same way and walked through, but is not listed, because it is the
// repository's own code.
//
// Every way the walk can be unable to measure is an error, never a smaller set
// and never an Unknown: a tree yarn's node-modules linker did not write, a
// package that is not installed, an installed directory with no manifest, a
// manifest that does not parse, a registry
// package at a version other than the one yarn.lock resolved, a sibling
// member's name loading anything but that member's directory, and a dependency
// a walked member declares that yarn.lock does not record for it. Only a
// package an install may leave out by design is skipped when it is missing.
//
// An installed peer dependency is a dependency, as it is under npm. yarn.lock
// names only candidates for it, so one that is not the copy node loads is
// skipped too, and a copy node loads that no candidate matches is an error.
func yarnMemberDependencies(ctx context.Context, root, member string, platform yarnPlatform) ([]licence.Dependency, error) {
	workspace, err := readYarnWorkspace(root, member)
	if err != nil {
		return nil, err
	}
	root = workspace.root
	edges, err := yarnMemberClosure(ctx, workspace.lock, workspace.resolutions, platform, workspace.memberName, member)
	if err != nil {
		return nil, err
	}
	if err := yarnRecordsDeclared(root, member, edges); err != nil {
		return nil, err
	}

	type installed struct{ dir, locator string }
	var queue []installed
	// Keyed by the locator too, because only a Peer edge is held to the locator
	// yarn recorded: another edge can match the same directory under a different
	// one, and the edges of whichever came second would go unwalked.
	seen := map[installed]bool{}
	enqueue := func(dir, locator string) bool {
		at := installed{dir, locator}
		if seen[at] {
			return false
		}
		seen[at] = true
		queue = append(queue, at)
		return true
	}
	from := map[string][]yarnEdge{}
	for _, e := range edges {
		from[e.From.Locator] = append(from[e.From.Locator], e)
		if e.From.Workspace == member {
			enqueue(filepath.Join(root, filepath.FromSlash(e.From.Workspace)), e.From.Locator)
		}
	}
	var out []licence.Dependency
	for ; len(queue) > 0; queue = queue[1:] {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		loaded, matched := map[string]string{}, map[string]bool{} // by peer name
		for _, e := range from[queue[0].locator] {
			dir, pkg, ok, err := followYarnEdge(root, queue[0].dir, e, workspace.locators)
			if err != nil {
				return nil, err
			}
			if e.Peer && dir != "" {
				loaded[e.As] = dir
			}
			if !ok {
				continue
			}
			matched[e.As] = true
			if enqueue(dir, e.To.Locator) && e.To.Workspace == "" {
				out = append(out, licence.Dependency{Package: e.As, Version: pkg.Version, Licence: licenceOf(pkg)})
			}
		}
		for _, name := range slices.Sorted(maps.Keys(loaded)) {
			if !matched[name] {
				return nil, fmt.Errorf("%q has %q as a peer dependency and loads %q, which matches no %s entry of that name", queue[0].locator, name, loaded[name], yarnLockFile)
			}
		}
	}
	return out, nil
}

// yarnWorkspace is what a member's dependencies are read from.
type yarnWorkspace struct {
	// root is the workspace root with its symlinks resolved, because an
	// installed package's directory is resolved and the lookup compares the two.
	root        string
	lock        []byte
	locators    map[string]string // yarnInstalledLocators' answer for root
	resolutions yarnResolutions
	memberName  string
}

// readYarnWorkspace reads the workspace at root for the member at the
// slash-separated path member. An install with no node_modules to look a
// package up in, and a yarn 1 lockfile, are errors.
func readYarnWorkspace(root, member string) (yarnWorkspace, error) {
	for _, name := range []string{".pnp.cjs", ".pnp.js"} {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			return yarnWorkspace{}, fmt.Errorf("%s is a Plug'n'Play install, which unpacks no package to read a licence from", filepath.Join(root, name))
		}
	}
	lock, err := os.ReadFile(filepath.Join(root, yarnLockFile)) // #nosec G304 -- root is the workspace root resolved for a declared component
	if err != nil {
		return yarnWorkspace{}, err
	}
	if yarnClassic(lock) {
		return yarnWorkspace{}, fmt.Errorf("%s is in yarn 1's format, which lists no workspace member to scope the dependencies by", yarnLockFile)
	}
	// Without this, a member whose every dependency may be absent reads an
	// uninstalled tree as an empty set.
	locators, err := yarnInstalledLocators(root)
	if err != nil {
		return yarnWorkspace{}, err
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return yarnWorkspace{}, err
	}
	var rootManifest struct {
		Resolutions yarnResolutions `json:"resolutions"`
	}
	if err := readManifest(root, &rootManifest); err != nil {
		return yarnWorkspace{}, err
	}
	var manifest struct {
		Name string `json:"name"`
	}
	if err := readConfinedManifest(root, member, &manifest); err != nil {
		return yarnWorkspace{}, err
	}
	return yarnWorkspace{root: root, lock: lock, locators: locators, resolutions: rootManifest.Resolutions, memberName: manifest.Name}, nil
}

// followYarnEdge is lookupInstalled's directory and manifest for e, and whether
// the copy there is e.To. It is not when e.To may be absent and is, and when a
// Peer edge's candidate is not the copy node loads; the directory is then the
// copy node loads instead, or empty where the lookup names none. Any other way
// to miss e.To is an error.
func followYarnEdge(root, from string, e yarnEdge, locators map[string]string) (string, npmPackage, bool, error) {
	dir, pkg, err := lookupInstalled(root, from, e, locators)
	if e.Peer && dir != "" && e.To.Locator == "" {
		return dir, npmPackage{}, false, nil
	}
	if e.MayBeAbsent && errors.Is(err, fs.ErrNotExist) {
		return dir, npmPackage{}, false, nil
	}
	if err != nil {
		return "", npmPackage{}, false, err
	}
	if e.To.Workspace == "" {
		return dir, pkg, true, nil
	}
	want := filepath.Join(root, filepath.FromSlash(e.To.Workspace))
	if dir != want && !e.Peer {
		return "", npmPackage{}, false, fmt.Errorf("%s: %q depends on the workspace member at %q, and %q loads %q", yarnLockFile, e.From.Locator, want, e.As, dir)
	}
	return dir, pkg, dir == want, nil
}

// yarnInstalledLocators is the locator of the package yarn's node-modules
// linker installed at each location, which is slash-separated and relative to
// root. A linked package's location is the link's own path, not its target.
//
// yarn installs a package with peer dependencies as one virtual instance per
// depender, `<name>@virtual:<hash>#<reference>`. The locator returned is the one
// yarn.lock states, without the instance. A `patch:` reference has a `#` of its
// own, so only the first ends the hash.
func yarnInstalledLocators(root string) (map[string]string, error) {
	file := filepath.Join(root, nodeModulesDir, ".yarn-state.yml")
	content, err := os.ReadFile(file) // #nosec G304 -- root is the workspace root resolved for a declared component
	if err != nil {
		return nil, fmt.Errorf("no install by yarn's node-modules linker, and this scan runs none: %w", err)
	}
	var state map[string]struct {
		Locations []string `yaml:"locations"`
	}
	if err := yaml.Unmarshal(content, &state); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", file, err)
	}
	delete(state, "__metadata")
	locators := map[string]string{}
	for locator, installed := range state {
		name, reference, ok := splitDescriptor(locator)
		if !ok {
			return nil, fmt.Errorf("parsing %s: %q names no package", file, locator)
		}
		if instance, ok := strings.CutPrefix(reference, "virtual:"); ok {
			_, reference, _ = strings.Cut(instance, "#")
			locator = name + "@" + reference
		}
		for _, location := range installed.Locations {
			locators[location] = locator
		}
	}
	return locators, nil
}

// yarnRecordsDeclared is an error when the manifest of member, or of a sibling
// member edges reach, declares a dependency no edge out of that member carries.
// A stale yarn.lock otherwise drops the dependency from the set unread. Only
// names are compared, because `resolutions` rewrites a range and never a name.
// A peer edge records nothing: it is there whether or not yarn.lock lists the
// name among the member's own dependencies.
func yarnRecordsDeclared(root, member string, edges []yarnEdge) error {
	members := []string{member}
	recorded := map[[2]string]bool{}
	for _, e := range edges {
		if !e.Peer {
			recorded[[2]string{e.From.Workspace, e.As}] = true
		}
		if e.To.Workspace != "" && !slices.Contains(members, e.To.Workspace) {
			members = append(members, e.To.Workspace)
		}
	}
	for _, path := range members {
		var manifest npmPackage
		if err := readConfinedManifest(root, path, &manifest); err != nil {
			// path is yarn.lock's text, and the error spells it out raw.
			return fmt.Errorf("%q", err.Error())
		}
		// yarn.lock records an optional dependency on every platform, unlike
		// the links pnpm writes, so it is held to the same check.
		declared := slices.Collect(maps.Keys(manifest.Dependencies))
		declared = slices.AppendSeq(declared, maps.Keys(manifest.DevDependencies))
		declared = slices.AppendSeq(declared, maps.Keys(manifest.OptionalDependencies))
		slices.Sort(declared)
		for _, name := range declared {
			if !recorded[[2]string{path, name}] {
				return fmt.Errorf("%q declares %q and %s does not record it for that member", filepath.Join(root, filepath.FromSlash(path), packageJSONFile), name, yarnLockFile)
			}
		}
	}
	return nil
}

// lookupInstalled is the directory, symlinks resolved, and the manifest of the
// package node loads for e from the depending package installed at from: the
// first `node_modules/<e.As>` in from or an ancestor, up to root. locators is
// yarnInstalledLocators' answer for root.
//
// The error is fs.ErrNotExist when there is none, and also when a registry
// package is found at another version, or a Peer edge's is found under another
// package's name or installed from another locator: node then loads some other
// package's copy, and the one e names is not installed where from can reach it.
// That copy's path is returned with the error. A directory with no manifest,
// and a directory or manifest resolving outside root, are other errors, so no
// edge skips them. A linked package is not held to its version, because
// yarn.lock states a placeholder for it, and neither is a patched one, whose
// patch can rewrite the manifest, unless e is a Peer edge.
//
// A Peer edge names one candidate of several, and the locator yarn recorded for
// the copy is what tells them apart: a package and its patch share a name and a
// version, and a git, tarball, `file:` or linked candidate is held to neither.
// The version and name are checked as well, because a copy replaced since the
// install keeps its record. Only a Peer edge is held to its name and locator,
// because every other edge that MayBeAbsent skips fs.ErrNotExist, which drops
// the package from the set.
func lookupInstalled(root, from string, e yarnEdge, locators map[string]string) (string, npmPackage, error) {
	// e.As is a yarn.lock key the change's author writes. The error stays apart
	// from fs.ErrNotExist, which a MayBeAbsent edge skips.
	if !filepath.IsLocal(filepath.FromSlash(e.As)) {
		return "", npmPackage{}, fmt.Errorf("%s: %q depends on %q, which is not a package name", yarnLockFile, e.From.Locator, e.As)
	}
	for dir := from; !outsideStore(root, dir); dir = filepath.Dir(dir) {
		path := filepath.Join(dir, nodeModulesDir, filepath.FromSlash(e.As))
		resolved, err := filepath.EvalSymlinks(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			// The filesystem's errors spell the path out raw, so they are quoted
			// whole, here and below.
			return "", npmPackage{}, fmt.Errorf("%q", err.Error())
		}
		// Neither refusal wraps fs.ErrNotExist, which a MayBeAbsent edge skips.
		// The directory and its manifest are each checked, because either can be
		// a link out of the workspace.
		manifest, err := filepath.EvalSymlinks(filepath.Join(resolved, packageJSONFile))
		if errors.Is(err, fs.ErrNotExist) {
			// node loads a directory with no manifest by its index.js, so only
			// an absent directory lets the lookup climb.
			return "", npmPackage{}, fmt.Errorf("%q has no %s to read a licence from", path, packageJSONFile)
		}
		if err != nil {
			return "", npmPackage{}, fmt.Errorf("%q", err.Error())
		}
		for _, target := range []string{resolved, manifest} {
			if outsideStore(root, target) {
				return "", npmPackage{}, fmt.Errorf("%q resolves to %q, outside the workspace root %q, so its licence is not read", path, target, root)
			}
		}
		name, err := filepath.Rel(root, resolved)
		if err != nil {
			return "", npmPackage{}, err
		}
		var pkg npmPackage
		if err := readConfinedManifest(root, filepath.ToSlash(name), &pkg); err != nil {
			// A manifest gone since it was resolved is not an absent package.
			return "", npmPackage{}, fmt.Errorf("%q: %q", path, err.Error())
		}
		_, reference, _ := splitDescriptor(e.To.Locator)
		// Compared as semver, because the registry drops the build metadata a
		// manifest can carry.
		versioned := strings.HasPrefix(reference, "npm:") || e.Peer && strings.HasPrefix(reference, "patch:")
		if versioned && semver.Compare("v"+strings.TrimLeft(pkg.Version, "v="), "v"+e.To.Version) != 0 {
			return path, npmPackage{}, fmt.Errorf("%q is at version %q and %s resolves %q: %w", path, pkg.Version, yarnLockFile, e.To.Locator, fs.ErrNotExist)
		}
		if versioned && e.Peer && pkg.Name != e.To.Name {
			return path, npmPackage{}, fmt.Errorf("%q is the package %q and %s resolves %q: %w", path, pkg.Name, yarnLockFile, e.To.Locator, fs.ErrNotExist)
		}
		if e.Peer {
			// The path before its links are resolved, which is how yarn records a
			// linked package.
			location, err := filepath.Rel(root, path)
			if err != nil {
				return "", npmPackage{}, err
			}
			if locator := locators[filepath.ToSlash(location)]; locator != e.To.Locator {
				return path, npmPackage{}, fmt.Errorf("%q is installed from %q and %s resolves %q: %w", path, locator, yarnLockFile, e.To.Locator, fs.ErrNotExist)
			}
		}
		return resolved, pkg, nil
	}
	return "", npmPackage{}, fmt.Errorf("%q, which %q depends on as %q, is not installed: %w", e.To.Locator, from, e.As, fs.ErrNotExist)
}

// LicenceSet is the component's non-conforming dependencies under policy.
//
// It is only ever the non-conforming ones and never a full inventory, which is
// what makes recomputing it at the merge-base affordable.
//
// The lockfile and the installed tree are read at the workspace root
// nodedeps.WorkspaceRoot resolves for dir, bounded by scanRoot, because a
// member of a workspace declares neither: both sit at the root that resolves
// the whole workspace, and reading dir alone answers a nested component
// `unmeasured` for a lockfile that exists one directory up. A component whose
// own directory holds the lockfile resolves to itself, and a component under no
// resolvable root is the error the row reports as `unmeasured` — never an empty
// set, which is every dependency conforming to a policy nothing was read
// against.
//
// What is read at that root is scoped to the one component. npm's lockfile
// holds the structure that separates a member's dependencies from its
// siblings' — see memberClosure — so a nested npm component's set is its own
// closure. yarn and pnpm are read out of an installed `node_modules`, which
// records no importer. A nested pnpm member is scoped by the links pnpm writes
// from the member's own node_modules — see pnpmMemberDependencies — and a
// nested Yarn Berry member by the edges yarn.lock records, looked up in the
// tree — see yarnMemberDependencies. A nested member of a yarn 1 workspace, or
// of a Plug'n'Play install, is the error the row reports as `unmeasured`,
// rather than a set carrying every sibling's dependencies. A component whose
// own directory holds the lockfile is the workspace root and is read whole,
// under all three.
//
// No install is run, for either manager and on either side of the comparison.
// npm's lockfile states every dependency's licence outright, and under the
// frozen install lydite's runner performs it states what an install is required
// to produce; yarn and pnpm state none, and an error here is the row saying so.
// See docs/adr/0042.
func LicenceSet(ctx context.Context, dir, scanRoot string, policy licence.Policy) (licence.Set, error) {
	root, ok := nodedeps.WorkspaceRoot(dir, scanRoot)
	if !ok {
		return licence.Set{}, fmt.Errorf("no single package manager for %s: exactly one lockfile of %s names one, in the component's own directory or in a workspace root above it", dir, strings.Join(nodedeps.Managers(), ", "))
	}
	// WorkspaceRoot ends its walk only at a directory naming exactly one
	// manager, so this lookup cannot disagree with it.
	manager, _ := nodedeps.Manager(root)
	member, err := memberPath(root, dir)
	if err != nil {
		return licence.Set{}, err
	}
	if manager == "npm" {
		deps, err := lockfileDependencies(root, member)
		if err != nil {
			return licence.Set{}, err
		}
		return policy.Reject(deps), nil
	}
	if member != "" && manager == "pnpm" {
		deps, err := pnpmMemberDependencies(ctx, root, dir)
		if err != nil {
			return licence.Set{}, fmt.Errorf("pnpm states no dependency licence and the %s of the member %s in %s is unreadable, and this scan runs no install to produce one: %w", nodeModulesDir, member, root, err)
		}
		return policy.Reject(deps), nil
	}
	if member != "" {
		deps, err := yarnMemberDependencies(ctx, root, member, hostYarnPlatform())
		if err != nil {
			return licence.Set{}, fmt.Errorf("reading the dependency licences of the member %s of the yarn workspace at %s: %w", member, root, err)
		}
		return policy.Reject(deps), nil
	}
	deps, err := installedDependencies(ctx, root)
	if err != nil {
		return licence.Set{}, fmt.Errorf("%s states no dependency licence and %s in %s is unreadable, and this scan runs no install to produce one: %w", manager, nodeModulesDir, root, err)
	}
	return policy.Reject(deps), nil
}

// LicenceFindings is each introduced pair as a claim on the manifest line
// naming its package.
//
// The dependencies entry, because the one edit that clears the claim is to the
// dependency — dropping it, or moving to a release under a licence the policy
// allows. A package reached only transitively is named by no line in this
// manifest and reports zero rather than a guess: a guessed line is a review
// thread on code that has nothing to do with the claim.
//
// The site is the pair rather than the text of that line: a package offering
// two non-conforming licences is two claims against one line, and a site read
// from the line would make them one and drop the second.
func LicenceFindings(dir string, pairs []licence.Dependency) []contract.Finding {
	manifest := readPackageJSON(dir)
	out := make([]contract.Finding, 0, len(pairs))
	for _, d := range pairs {
		out = append(out, contract.Finding{
			Gate:     GateLicence,
			Path:     packageJSONFile,
			Line:     manifest.Line(d.Package),
			Rule:     d.Licence,
			Severity: "licence",
			Message:  licenceMessage(d),
			Site:     d.Key().Site(),
		})
	}
	finding.Number(out)
	return out
}

// packageJSON is a component's manifest read for the lines its direct
// dependencies are named on.
//
// The lines are scanned out of the raw text rather than read off a decoded
// document, because encoding/json keeps no positions and a claim's line has to
// be the one an author can edit.
type packageJSON struct {
	// dependencies maps a package name to its one-based line in the manifest.
	dependencies map[string]int
}

// readPackageJSON reads dir's manifest, answering an empty one when it cannot.
//
// An unreadable manifest costs every claim its line and no claim its existence:
// the gate has already found what it found, and a claim with no line belongs in
// the standing comment rather than nowhere.
func readPackageJSON(dir string) *packageJSON {
	m := &packageJSON{dependencies: map[string]int{}}
	data, err := os.ReadFile(filepath.Join(dir, packageJSONFile)) // #nosec G304 -- dir is a declared component's directory
	if err != nil {
		return m
	}
	// Whether the line being read is inside a dependencies block, and how deep
	// the object nesting is outside one. Depth is tracked so that a
	// `dependencies` key nested inside some other object — an override block,
	// one workspace member described inline — cannot be read as the manifest's
	// own, which would file a package under a line whose edit changes nothing
	// about it.
	inBlock := false
	depth := 0
	for n, raw := range strings.Split(string(data), "\n") {
		key := jsonKey(raw)
		switch {
		case inBlock:
			if key != "" {
				m.setDependency(key, n+1)
			}
			if strings.HasPrefix(strings.TrimSpace(raw), "}") {
				inBlock = false
			}
		case depth == 1 && (key == "dependencies" || key == "devDependencies"):
			// An entry on the same line as the brace that closes its block is
			// named by no line of its own, so the block is not entered and
			// every package in it keeps zero.
			inBlock = strings.Contains(raw, "{") && !strings.Contains(raw, "}")
		}
		depth += strings.Count(raw, "{") - strings.Count(raw, "}")
	}
	return m
}

// jsonKey is the key a line opens with, or empty when it opens with anything
// else.
func jsonKey(line string) string {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, `"`) {
		return ""
	}
	end := strings.Index(trimmed[1:], `"`)
	if end == -1 {
		return "" // unterminated: no closing quote at all
	}
	key := trimmed[1 : end+1]
	if key == "" {
		return "" // the closing quote follows the opening one directly
	}
	if !strings.HasPrefix(strings.TrimSpace(trimmed[end+2:]), ":") {
		return ""
	}
	return key
}

// setDependency records a package's line, keeping the first of several. A
// manifest naming one package in both `dependencies` and `devDependencies`
// keeps the line an install resolves it from.
func (m *packageJSON) setDependency(name string, line int) {
	if _, seen := m.dependencies[name]; !seen {
		m.dependencies[name] = line
	}
}

// Line is the manifest line naming pkg, or zero when the manifest does not name
// it — a package reached only transitively, which a manifest legitimately never
// mentions.
func (m *packageJSON) Line(pkg string) int { return m.dependencies[pkg] }

// licenceMessage is the one-line claim: which dependency, at which version,
// under which licence.
func licenceMessage(d licence.Dependency) string {
	msg := d.Package
	if d.Version != "" {
		msg += " " + d.Version
	}
	return msg + " is " + d.Licence + ", which the licence policy does not allow"
}
