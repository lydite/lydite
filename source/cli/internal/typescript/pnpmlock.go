package typescript

import (
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

const pnpmLockFile = "pnpm-lock.yaml"

// pnpmLockfile is the part of a `pnpm-lock.yaml` a dependency comparison
// reads. Version is decoded as text, so `'9.0'` and a bare `9.0` read the
// same.
type pnpmLockfile struct {
	LockfileVersion string                 `yaml:"lockfileVersion"`
	Packages        map[string]pnpmPackage `yaml:"packages"`
	Snapshots       map[string]yaml.Node   `yaml:"snapshots"`
}

// pnpmPackage is one `packages:` entry. Version is set only when the key's
// own reference is not a version — a tarball URL, a git remote, a `file:`
// path.
type pnpmPackage struct {
	Resolution map[string]string `yaml:"resolution"`
	Version    string            `yaml:"version"`
}

// PnpmLockDependencies is every package a v9 `pnpm-lock.yaml`'s content
// resolved, mapped to the versions resolved for it, and the origin each
// (name, version) pin was fetched from.
//
// `packages:` holds one entry per resolved package and version, keyed
// `name@version` with no peer-dependency suffix; `snapshots:` holds the same
// packages once per peer combination, keyed `name@version(peer@x)`. Only
// `packages:` is read, and every snapshot must name one of its entries once
// its peer suffix is stripped — a snapshot that names none is a package this
// reading would otherwise miss, and a missed package reads as no delta.
//
// The origin is the entry's whole `resolution` mapping, rendered as sorted
// `key=value` pairs: a registry package's `integrity`, a tarball's URL, a
// git remote and commit, a local directory. Any of those moving at an
// unchanged version is a different install of the same label. The provenance
// is pnpmProvenance's.
//
// Workspace members are importers linked with `link:` and never `packages:`
// entries, so a workspace member is never read as a dependency. A lockfile format
// other than 9.x is an error, because a reader guessing at another layout
// fails by reporting no additions.
func PnpmLockDependencies(content []byte) (map[string][]string, map[[2]string]string, map[[2]string]string, error) {
	var lock pnpmLockfile
	if err := yaml.Unmarshal(content, &lock); err != nil {
		return nil, nil, nil, fmt.Errorf("parsing %s: %w", pnpmLockFile, err)
	}
	if lock.LockfileVersion != "9" && !strings.HasPrefix(lock.LockfileVersion, "9.") {
		return nil, nil, nil, fmt.Errorf("%s: lockfileVersion %q is not one this reads (9.x)", pnpmLockFile, lock.LockfileVersion)
	}
	pins := newLockPins()
	for key, p := range lock.Packages {
		name, ref, ok := splitDescriptor(stripPeers(key))
		if !ok {
			return nil, nil, nil, fmt.Errorf("%s: package key %q names no package", pnpmLockFile, key)
		}
		version := p.Version
		if version == "" {
			if strings.ContainsAny(ref, ":/") || ref == "" {
				return nil, nil, nil, fmt.Errorf("%s: package %q states no version", pnpmLockFile, key)
			}
			version = ref
		}
		if len(p.Resolution) == 0 {
			return nil, nil, nil, fmt.Errorf("%s: package %q has no resolution", pnpmLockFile, key)
		}
		pins.add(name, version, pnpmOrigin(p.Resolution), pnpmProvenance(name, version, p.Resolution))
	}
	for key := range lock.Snapshots {
		if _, ok := lock.Packages[stripPeers(key)]; !ok {
			return nil, nil, nil, fmt.Errorf("%s: snapshot %q names no package entry", pnpmLockFile, key)
		}
	}
	versions, origins, provenance := pins.result()
	return versions, origins, provenance, nil
}

// stripPeers is a pnpm key without its trailing peer-dependency suffix:
// `react-dom@18.2.0(react@18.2.0)` is `react-dom@18.2.0`.
func stripPeers(key string) string {
	if !strings.HasSuffix(key, ")") {
		return key
	}
	if i := strings.Index(key, "("); i > 0 {
		return key[:i]
	}
	return key
}

// pnpmOrigin renders a resolution mapping as its sorted `key=value` pairs.
func pnpmOrigin(resolution map[string]string) string {
	pairs := make([]string, 0, len(resolution))
	for k, v := range resolution {
		pairs = append(pairs, k+"="+v)
	}
	slices.Sort(pairs)
	return strings.Join(pairs, ",")
}

// pnpmProvenance is where a resolution fetches its package from, stated so
// that a version bump leaves it alone. A resolution holding only `integrity`
// is a package from the configured registry, `registry`; a `tarball` is that
// URL's fetchProvenance; anything else — a git `repo`, a local `directory` —
// is the mapping without the `integrity` and `commit` that pin one version.
func pnpmProvenance(name, version string, resolution map[string]string) string {
	if tarball := resolution["tarball"]; tarball != "" {
		return fetchProvenance(tarball, name, version)
	}
	if len(resolution) == 1 && resolution["integrity"] != "" {
		return "registry"
	}
	kept := map[string]string{}
	for k, v := range resolution {
		if k != "integrity" && k != "commit" {
			kept[k] = v
		}
	}
	return pnpmOrigin(kept)
}
