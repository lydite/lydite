package reviewdecision

import (
	"strings"
	"testing"
)

// nestedLock is a package-lock.json pinning name at v both at the top and
// under react, the layout npm leaves when it cannot hoist a single copy.
func nestedLock(name, v string) string {
	pin := `{"version": "` + v + `", "resolved": "https://registry.npmjs.org/` + name + `/-/` + name + `-` + v + `.tgz"}`
	return `{"name": "web", "lockfileVersion": 3, "packages": {"": {"name": "web"}, ` +
		`"node_modules/` + name + `": ` + pin + `, ` +
		`"node_modules/react": {"version": "2.0.0", "resolved": "https://registry.npmjs.org/react/-/react-2.0.0.tgz"}, ` +
		`"node_modules/react/node_modules/` + name + `": ` + pin + `}}`
}

// A manifest requirement is resolved only by a lockfile whose every pin of
// the package is a version the new requirement admits: a lockfile moving
// left-pad to 1.2.1 beside a requirement moving to ^1.3.0 leaves the versions
// condition unmet, and one moving it to 1.3.1 clears.
func TestAManifestRequirementIsResolvedOnlyByALockfileVersionThatSatisfiesIt(t *testing.T) {
	e := ecosystems[0]
	single := func(v string) string { return e.lock(map[string]string{e.name: v}) }
	for name, c := range map[string]struct {
		lock    func(string) string
		head    string
		resolve bool
	}{
		"nested pins outside the requirement": {func(v string) string { return nestedLock(e.name, v) }, "1.2.1", false},
		"one pin outside the requirement":     {single, "1.2.1", false},
		"nested pins inside the requirement":  {func(v string) string { return nestedLock(e.name, v) }, "1.3.1", true},
		"one pin inside the requirement":      {single, "1.3.1", true},
	} {
		got, m := declaredOutcome(t, e, e.manifest,
			map[string]string{e.manifest: e.declare(e.name, "^1.2.0"), e.lockfile: c.lock("1.2.0")},
			map[string]string{e.manifest: e.declare(e.name, "^1.3.0"), e.lockfile: c.lock(c.head)},
			e.manifest, e.lockfile)
		assertResolved(t, name, got, m, c.resolve)
	}
}

// A tilde or exact requirement is held to the versions it spans in every
// ecosystem: a lockfile moving past them leaves the versions condition unmet.
func TestATildeOrExactRequirementRefusesALockfileVersionOutsideIt(t *testing.T) {
	for _, e := range ecosystems {
		tilde, exact := "~", "="
		switch e.manifest {
		case "package.json":
			exact = ""
		case "pyproject.toml":
			tilde, exact = "~=", "=="
		}
		for name, op := range map[string]string{"tilde": tilde, "exact": exact} {
			got, m := declaredOutcome(t, e, e.manifest,
				map[string]string{e.manifest: e.declare(e.name, e.requirement(op, "1.2.0")), e.lockfile: e.lock(map[string]string{e.name: "1.2.0"})},
				map[string]string{e.manifest: e.declare(e.name, e.requirement(op, "1.2.1")), e.lockfile: e.lock(map[string]string{e.name: "1.3.0"})},
				e.manifest, e.lockfile)
			assertResolved(t, e.manifest+" "+name, got, m, false)
		}
	}
}

// assertResolved checks a declaring manifest's outcome: resolved and exempt,
// or held as not version-only with the versions condition unmet.
func assertResolved(t *testing.T, name string, got Result, m ManifestDelta, resolve bool) {
	t.Helper()
	if resolve {
		if m.NotVersionOnly != "" || !versionsPatchAndMinor(got.Dependencies) || got.Decision.Referred {
			t.Errorf("%s: measured %+v, decision %+v, want exempt", name, m, got.Decision)
		}
		return
	}
	if !strings.Contains(m.NotVersionOnly, "does not admit") {
		t.Errorf("%s: not version-only = %q, want the lockfile's version refused", name, m.NotVersionOnly)
	}
	if versionsPatchAndMinor(got.Dependencies) || !got.Decision.Referred || len(got.Decision.Unsatisfied) != 1 {
		t.Errorf("%s: decision = %+v, want the versions condition unmet", name, got.Decision)
	}
}
