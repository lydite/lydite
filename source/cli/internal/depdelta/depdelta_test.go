package depdelta

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// extract reads one side of a fixture the way a caller reads a manifest: by
// the path alone, with the content handed to Extract.
func extract(t *testing.T, side, name string) Set {
	t.Helper()
	p := filepath.Join("testdata", side, name)
	content, err := os.ReadFile(p) // #nosec G304 -- a fixture path this test built
	if err != nil {
		t.Fatalf("reading %s: %v", p, err)
	}
	set, err := Extract(Detect(p), content, p)
	if err != nil {
		t.Fatalf("extracting %s: %v", p, err)
	}
	return set
}

// compare is the delta over one fixture case's two sides.
func compare(t *testing.T, dir, manifest string) Delta {
	t.Helper()
	return Compare(extract(t, filepath.Join(dir, "base"), manifest), extract(t, filepath.Join(dir, "head"), manifest))
}

// changed renders the delta's version moves, so an assertion names the pair
// rather than an index into a slice.
func changed(d Delta) []string {
	out := make([]string, 0, len(d.Changed))
	for _, c := range d.Changed {
		out = append(out, c.Name+" "+strings.Join(c.Base, ",")+" -> "+strings.Join(c.Head, ","))
	}
	return out
}

// A manifest is recognised by its file name wherever in the tree it sits,
// because the changed paths are what a diff answers completely.
func TestDetectReadsTheBaseName(t *testing.T) {
	for path, want := range map[string]Manifest{
		"go.mod":            ManifestGoMod,
		"source/cli/go.sum": ManifestGoSum,
		"source/cli/internal/rust/deny-pin/Cargo.lock":  ManifestCargoLock,
		"source/cloud-services/package-lock.json":       ManifestNPMLock,
		"source/web/yarn.lock":                          ManifestYarnLock,
		"pnpm-lock.yaml":                                ManifestPnpmLock,
		".github/scripts/requirements.txt":              ManifestRequirements,
		"tools/poetry.lock":                             ManifestPoetryLock,
		"services/api/uv.lock":                          ManifestUvLock,
		"Pipfile.lock":                                  ManifestPipfileLock,
		"source/cli/internal/rust/deny-pin/Cargo.toml":  ManifestCargoToml,
		"source/cloud-services/pr-relay/package.json":   ManifestPackageJSON,
		"tools/pyproject.toml":                          ManifestPyproject,
		"setup.py":                                      ManifestNone,
		"source/cli/internal/depdelta/depdelta_test.go": ManifestNone,
	} {
		if got := Detect(path); got != want {
			t.Errorf("Detect(%q) = %q, want %q", path, got, want)
		}
	}
}

// Every manifest Detect names has a reader or is compared as a declaration,
// and a Manifest value nothing detects is an error rather than an empty set: a
// kind with no reader is a gap a caller reports, never one that reads as having
// nothing to say.
func TestEveryDetectedManifestIsReadableAndAnUnknownOneIsAnError(t *testing.T) {
	for name, m := range manifests {
		if m.Readable() == m.Declares() {
			t.Errorf("%s: Readable() = %v and Declares() = %v, want exactly one", name, m.Readable(), m.Declares())
		}
		if m.Declares() {
			if _, err := Extract(m, []byte("{}"), name); err == nil || !strings.Contains(err.Error(), "CompareDeclared") {
				t.Errorf("Extract(%s) error = %v, want one naming CompareDeclared", name, err)
			}
		}
	}
	if _, err := Extract(ManifestNone, []byte("x"), "README.md"); err == nil || !strings.Contains(err.Error(), "names no dependency manifest") {
		t.Errorf("Extract(ManifestNone) error = %v, want one saying it names no manifest", err)
	}
	unknown := Manifest("setup.py")
	if unknown.Readable() {
		t.Error("a manifest nothing detects reads as readable")
	}
	if _, err := Extract(unknown, []byte("x"), "setup.py"); err == nil || !strings.Contains(err.Error(), "no dependency reader for setup.py") {
		t.Errorf("Extract(setup.py) error = %v, want one naming the manifest with no reader", err)
	}
}

// A manifest whose content does not parse is an error and never an empty set.
// An empty set is the claim that the change added no dependency, which is
// exactly what nobody knows about a file that could not be read.
func TestUnparseableContentIsAnErrorAndNotAnEmptySet(t *testing.T) {
	if _, err := Extract(ManifestNPMLock, []byte("{ not json"), "package-lock.json"); err == nil {
		t.Error("a malformed package-lock.json extracted a set")
	}
	if _, err := Extract(ManifestGoSum, []byte("github.com/example/pkg v1.2.3\n"), "go.sum"); err == nil {
		t.Error("a go.sum line missing its hash extracted a set")
	}
	for name, content := range map[string]string{
		"pnpm-lock.yaml":                      "lockfileVersion: '9.0'\npackages: [\n",
		"pnpm-lock.yaml at lockfileVersion 6": "lockfileVersion: '6.0'\npackages:\n  /left-pad@1.3.0:\n    resolution: {integrity: sha512-x}\n",
		"pnpm-lock.yaml with no version":      "packages:\n  left-pad@1.3.0:\n    resolution: {integrity: sha512-x}\n",
		"yarn.lock (classic)":                 "# yarn lockfile v1\n\nleft-pad@^1.3.0\n  version \"1.3.0\"\n",
		"yarn.lock (berry)":                   "__metadata:\n  version: 8\n\"left-pad@npm:^1.3.0\": [\n",
		"yarn.lock at berry version 3":        "__metadata:\n  version: 3\n\"left-pad@npm:^1.3.0\":\n  version: 1.3.0\n  resolution: \"left-pad@npm:1.3.0\"\n",
		"yarn.lock at berry version 11":       "__metadata:\n  version: 11\n\"left-pad@npm:^1.3.0\":\n  version: 1.3.0\n  resolution: \"left-pad@npm:1.3.0\"\n",
		"yarn.lock in neither format":         "left-pad: 1.3.0\n",
		"requirements.txt with a range":       "requests>=2.32\n",
		"requirements.txt with a URL":         "requests @ https://example.com/requests-2.32.3.tar.gz\n",
		"poetry.lock":                         "[[package]]\nname = \"requests\"\nversion = [\n",
		"poetry.lock with no lock-version":    "[[package]]\nname = \"requests\"\nversion = \"2.32.3\"\n",
		"uv.lock":                             "version = 1\n[[package]\n",
		"uv.lock at version 2":                "version = 2\n[[package]]\nname = \"requests\"\nversion = \"2.32.3\"\nsource = { registry = \"https://pypi.org/simple\" }\n",
		"uv.lock with no source":              "version = 1\n[[package]]\nname = \"requests\"\nversion = \"2.32.3\"\n",
		"Pipfile.lock":                        "{ \"default\": ",
		"Pipfile.lock with no _meta":          `{"default": {"requests": {"version": "==2.32.3"}}}`,
		"Pipfile.lock with a range":           `{"_meta": {"pipfile-spec": 6}, "default": {"requests": {"version": ">=2.32"}}}`,
	} {
		m := Detect(strings.Fields(name)[0])
		if set, err := Extract(m, []byte(content), name); err == nil {
			t.Errorf("%s extracted %v", name, set.Names())
		}
	}
}

// yarn, pnpm and pip manifests have readers, under the ecosystem each
// belongs to.
func TestYarnPnpmAndPipManifestsAreReadable(t *testing.T) {
	for path, want := range map[string]Ecosystem{
		"yarn.lock":        EcosystemYarn,
		"pnpm-lock.yaml":   EcosystemPnpm,
		"requirements.txt": EcosystemPip,
		"poetry.lock":      EcosystemPip,
		"uv.lock":          EcosystemPip,
		"Pipfile.lock":     EcosystemPip,
	} {
		m := Detect(path)
		if !m.Readable() {
			t.Errorf("%s reads as unreadable", path)
		}
		if got := m.Ecosystem(); got != want {
			t.Errorf("Detect(%q).Ecosystem() = %q, want %q", path, got, want)
		}
	}
}

// Each yarn and pnpm format separates an addition from the version moves
// beside it, and judges each move on its own: a patch and a minor are routine
// maintenance, a major is not. A workspace member is the repository's own
// code and never a dependency.
func TestAYarnOrPnpmDeltaClassifiesEachMove(t *testing.T) {
	for dir, manifest := range map[string]string{
		"pnpm":          "pnpm-lock.yaml",
		"yarn-classic":  "yarn.lock",
		"yarn-berry":    "yarn.lock",
		"yarn-berry-10": "yarn.lock",
	} {
		t.Run(dir, func(t *testing.T) {
			d := compare(t, dir, manifest)
			if want := []string{"is-odd"}; !slices.Equal(d.Added, want) {
				t.Fatalf("added = %v, want %v", d.Added, want)
			}
			if len(d.Removed) != 0 {
				t.Fatalf("removed = %v, want none", d.Removed)
			}
			eligible := map[string]bool{
				"@scope/util 2.1.0 -> 2.2.0": true,
				"left-pad 1.3.0 -> 1.3.1":    true,
				"react 17.0.2 -> 18.2.0":     false,
			}
			if dir == "pnpm" {
				eligible["react-dom 17.0.2 -> 18.2.0"] = false
			}
			got := changed(d)
			if len(got) != len(eligible) {
				t.Fatalf("changed = %v, want %d moves", got, len(eligible))
			}
			for i, c := range d.Changed {
				want, ok := eligible[got[i]]
				if !ok {
					t.Fatalf("changed = %v, unexpected %q", got, got[i])
				}
				if c.PatchOrMinorEligible() != want {
					t.Errorf("%s eligible = %v, want %v", got[i], !want, want)
				}
			}
			if d.PatchOrMinorEligible() {
				t.Error("a delta carrying a major is eligible")
			}
			if extract(t, filepath.Join(dir, "head"), manifest).Has("app") {
				t.Error("a workspace member is read as a dependency")
			}
		})
	}
}

// A yarn or pnpm pin keeping its name and version while it moves from the
// registry to an arbitrary tarball reads as a change, and not a routine one.
func TestAYarnOrPnpmOriginSwapAtTheSameVersionIsNotEligible(t *testing.T) {
	for dir, manifest := range map[string]string{
		"pnpm-swap":         "pnpm-lock.yaml",
		"yarn-classic-swap": "yarn.lock",
		"yarn-berry-swap":   "yarn.lock",
	} {
		t.Run(dir, func(t *testing.T) {
			d := compare(t, dir, manifest)
			if len(d.Added) != 0 || len(d.Removed) != 0 {
				t.Fatalf("added = %v, removed = %v, want neither", d.Added, d.Removed)
			}
			if len(d.Changed) != 1 || d.Changed[0].Name != "left-pad" {
				t.Fatalf("changed = %v, want one entry for left-pad", changed(d))
			}
			if d.PatchOrMinorEligible() {
				t.Error("a same-version origin swap is eligible")
			}
		})
	}
}

// Each pip format separates an addition from the version moves beside it, and
// judges each move on its own: a patch and a minor are routine maintenance, a
// major is not. A name is compared as PEP 503 normalises it, and the
// project's own editable entry sits at both sides, so it is never an addition.
func TestAPipDeltaClassifiesEachMove(t *testing.T) {
	for dir, manifest := range map[string]string{
		"requirements": "requirements.txt",
		"poetry":       "poetry.lock",
		"uv":           "uv.lock",
		"pipfile":      "Pipfile.lock",
	} {
		t.Run(dir, func(t *testing.T) {
			d := compare(t, dir, manifest)
			if want := []string{"six"}; !slices.Equal(d.Added, want) {
				t.Fatalf("added = %v, want %v", d.Added, want)
			}
			if len(d.Removed) != 0 {
				t.Fatalf("removed = %v, want none", d.Removed)
			}
			eligible := map[string]bool{
				"requests 2.32.3 -> 2.32.4": true,
				"urllib3 2.2.1 -> 2.3.0":    true,
				"django 4.2.0 -> 5.0.0":     false,
			}
			got := changed(d)
			if len(got) != len(eligible) {
				t.Fatalf("changed = %v, want %d moves", got, len(eligible))
			}
			for i, c := range d.Changed {
				want, ok := eligible[got[i]]
				if !ok {
					t.Fatalf("changed = %v, unexpected %q", got, got[i])
				}
				if c.PatchOrMinorEligible() != want {
					t.Errorf("%s eligible = %v, want %v", got[i], !want, want)
				}
			}
			if d.PatchOrMinorEligible() {
				t.Error("a delta carrying a major is eligible")
			}
		})
	}
}

// A pip pin keeping its name and version while it moves from the registry to
// a git remote, or while the index it names moves to another URL, reads as a
// change, and not a routine one.
func TestAPipOriginSwapAtTheSameVersionIsNotEligible(t *testing.T) {
	for dir, manifest := range map[string]string{
		"poetry-swap":  "poetry.lock",
		"uv-swap":      "uv.lock",
		"pipfile-swap": "Pipfile.lock",
	} {
		t.Run(dir, func(t *testing.T) {
			d := compare(t, dir, manifest)
			if len(d.Added) != 0 || len(d.Removed) != 0 {
				t.Fatalf("added = %v, removed = %v, want neither", d.Added, d.Removed)
			}
			if len(d.Changed) != 1 || d.Changed[0].Name != "requests" {
				t.Fatalf("changed = %v, want one entry for requests", changed(d))
			}
			if d.PatchOrMinorEligible() {
				t.Error("a same-version origin swap is eligible")
			}
		})
	}
}

// A PEP 440 pre-release, post-release or epoch is not a version semver reads,
// so a move to or from one is not comparable and never eligible.
func TestAPEP440VersionSemverCannotReadIsNotEligible(t *testing.T) {
	for _, head := range []string{"2.32.4rc1", "2.32.3.post1", "1!2.32.3", "2.32.4.dev0"} {
		if got := Classify("2.32.3", head); got != LevelNotComparable {
			t.Errorf("Classify(2.32.3, %s) = %s, want %s", head, got, LevelNotComparable)
		}
	}
}

// go.sum is the fuller source: it pins every module the build resolves, and
// the two lines per version — the zip's hash and the go.mod's — are the one
// version they name.
func TestGoSumHoldsEveryPinnedModuleOncePerVersion(t *testing.T) {
	set := extract(t, filepath.Join("go", "head"), "go.sum")
	want := []string{
		"github.com/cpuguy83/go-md2man/v2",
		"github.com/github/go-spdx/v2",
		"github.com/google/licensecheck",
		"github.com/kr/pretty",
		"github.com/spf13/cobra",
		"github.com/spf13/pflag",
		"golang.org/x/mod",
	}
	if got := set.Names(); !slices.Equal(got, want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
	if got, want := set.Versions("golang.org/x/mod"), []string{"v0.41.0"}; !slices.Equal(got, want) {
		t.Fatalf("golang.org/x/mod = %v, want %v", got, want)
	}
}

// A `go mod tidy` that pulls in a module is an addition whatever the versions
// beside it did, and an `x/mod` minor inside its `0.x` line is not the routine
// maintenance a patch-and-minor exemption covers.
func TestAGoSumDeltaSeparatesTheAdditionFromTheBumps(t *testing.T) {
	d := compare(t, "go", "go.sum")
	if want := []string{"github.com/github/go-spdx/v2"}; !slices.Equal(d.Added, want) {
		t.Fatalf("added = %v, want %v", d.Added, want)
	}
	if len(d.Removed) != 0 {
		t.Fatalf("removed = %v, want none", d.Removed)
	}
	want := []string{
		"github.com/spf13/cobra v1.10.1 -> v1.10.2",
		"golang.org/x/mod v0.40.0 -> v0.41.0",
	}
	if got := changed(d); !slices.Equal(got, want) {
		t.Fatalf("changed = %v, want %v", got, want)
	}
	if d.PatchOrMinorEligible() {
		t.Error("a minor inside a 0.x line is eligible")
	}
}

// The manifest states what the module itself requires; go.sum states what the
// build pins. The two answer different questions and the manifest's answer is
// the smaller one.
func TestGoModStatesOnlyWhatTheManifestRequires(t *testing.T) {
	mod := extract(t, filepath.Join("go", "head"), "go.mod")
	sum := extract(t, filepath.Join("go", "head"), "go.sum")
	if mod.Len() >= sum.Len() {
		t.Fatalf("go.mod holds %d modules and go.sum %d", mod.Len(), sum.Len())
	}
	if !mod.Has("github.com/spf13/pflag") {
		t.Error("an indirect require is not in the manifest's set")
	}
	if mod.Has("github.com/kr/pretty") {
		t.Error("a module only the build graph names is in the manifest's set")
	}
	if got, want := mod.Versions("github.com/spf13/cobra"), []string{"v1.10.2"}; !slices.Equal(got, want) {
		t.Fatalf("cobra = %v, want %v", got, want)
	}
}

// A `=0.20.1` pin becoming `=0.20.2` is an ordinary dependency edit: the
// lockfile it writes is read like any other, and a patch inside a non-zero
// `0.x` minor is the boundary cargo's own caret default treats as compatible.
func TestACargoPinBumpIsPatchOrMinorEligible(t *testing.T) {
	d := compare(t, "cargo", "Cargo.lock")
	if len(d.Added) != 0 || len(d.Removed) != 0 {
		t.Fatalf("added = %v, removed = %v, want neither", d.Added, d.Removed)
	}
	want := []string{
		"anstyle 1.0.13 -> 1.0.14",
		"cargo-deny 0.20.1 -> 0.20.2",
	}
	if got := changed(d); !slices.Equal(got, want) {
		t.Fatalf("changed = %v, want %v", got, want)
	}
	if !d.PatchOrMinorEligible() {
		t.Error("a pin's patch bump is not eligible")
	}
}

// A group update moves several packages at once, and the condition is on every
// pair rather than on most of them.
func TestAnNPMGroupUpdateMovesEveryPackageInTheGroup(t *testing.T) {
	d := compare(t, "npm-group", "package-lock.json")
	want := []string{
		"@biomejs/biome 2.5.11 -> 2.5.12",
		"@biomejs/cli-darwin-arm64 2.5.11 -> 2.5.12",
	}
	if got := changed(d); !slices.Equal(got, want) {
		t.Fatalf("changed = %v, want %v", got, want)
	}
	if !d.PatchOrMinorEligible() {
		t.Error("a patch group update is not eligible")
	}
}

// A major bump brings its own additions with it, and one major among several
// patches is not made boring by them. The repository's own code — the root
// entry and a workspace member's link — is not a dependency the change added.
func TestAVitestMajorAddsPackagesAndIsNotEligible(t *testing.T) {
	d := compare(t, "npm-major", "package-lock.json")
	if want := []string{"@vitest/mocker"}; !slices.Equal(d.Added, want) {
		t.Fatalf("added = %v, want %v", d.Added, want)
	}
	want := []string{
		"@vitest/expect 3.2.4 -> 4.0.1",
		"@vitest/runner 3.2.4 -> 4.0.1",
		"vite 6.3.5 -> 7.1.5",
		"vitest 3.2.4 -> 4.0.1",
	}
	if got := changed(d); !slices.Equal(got, want) {
		t.Fatalf("changed = %v, want %v", got, want)
	}
	if d.PatchOrMinorEligible() {
		t.Error("a major bump is eligible")
	}
	if extract(t, filepath.Join("npm-major", "head"), "package-lock.json").Has("pr-relay") {
		t.Error("a workspace member is read as a dependency")
	}
}

// A package the change dropped is reported and never gated on: a removal is
// the opposite of new untrusted code arriving.
func TestARemovalIsReportedAndLeavesTheDeltaEligible(t *testing.T) {
	base := NewSet(map[string][]string{"serde": {"1.0.219"}, "toml": {"0.8.19"}})
	head := NewSet(map[string][]string{"serde": {"1.0.219"}})
	d := Compare(base, head)
	if want := []string{"toml"}; !slices.Equal(d.Removed, want) {
		t.Fatalf("removed = %v, want %v", d.Removed, want)
	}
	if len(d.Added) != 0 || len(d.Changed) != 0 {
		t.Fatalf("added = %v, changed = %v, want neither", d.Added, changed(d))
	}
	if !d.PatchOrMinorEligible() {
		t.Error("a delta whose only move is a removal is not eligible")
	}
}

// A set is built once from whatever order a reader produced, so two readings
// of one manifest can never differ by a map's iteration order.
func TestASetSortsAndDeduplicatesEveryPackagesVersions(t *testing.T) {
	set := NewSet(map[string][]string{"rand": {"0.9.0", "0.8.5", "0.9.0"}})
	if got, want := set.Versions("rand"), []string{"0.8.5", "0.9.0"}; !slices.Equal(got, want) {
		t.Fatalf("rand = %v, want %v", got, want)
	}
}

// A package keeping its name and version while its origin moves to a
// different registry, git remote or tarball is not a version move at all —
// it is new code wearing an old label, and treating it as boring is exactly
// what a lockfile edit that swaps a dependency's source depends on.
func TestASameVersionOriginSwapIsNotEligible(t *testing.T) {
	base := NewSetWithOrigins(
		map[string][]string{"left-pad": {"1.3.0"}},
		map[[2]string]string{{"left-pad", "1.3.0"}: "https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz"},
	)
	head := NewSetWithOrigins(
		map[string][]string{"left-pad": {"1.3.0"}},
		map[[2]string]string{{"left-pad", "1.3.0"}: "https://evil.example.com/left-pad-1.3.0.tgz"},
	)
	d := Compare(base, head)
	if len(d.Added) != 0 || len(d.Removed) != 0 {
		t.Fatalf("added = %v, removed = %v, want neither: the name and version did not move", d.Added, d.Removed)
	}
	if len(d.Changed) != 1 {
		t.Fatalf("changed = %v, want one entry: an origin swap at an unchanged version is a change", d.Changed)
	}
	if d.PatchOrMinorEligible() {
		t.Error("a same-version origin swap is eligible")
	}
}

// A real Cargo.lock keeping a crate's name and version while its `source`
// moves from the registry to a git remote reads as a change, through the
// same reader an ordinary version bump uses.
func TestACargoSourceSwapAtTheSameVersionIsNotEligible(t *testing.T) {
	d := compare(t, "cargo-swap", "Cargo.lock")
	if len(d.Added) != 0 || len(d.Removed) != 0 {
		t.Fatalf("added = %v, removed = %v, want neither: the name and version did not move", d.Added, d.Removed)
	}
	if len(d.Changed) != 1 || d.Changed[0].Name != "anstyle" {
		t.Fatalf("changed = %v, want one entry for anstyle", d.Changed)
	}
	if d.PatchOrMinorEligible() {
		t.Error("a same-version source swap from registry to git is eligible")
	}
}

// An ordinary version bump legitimately changes npm's `resolved` URL, which
// names the tarball for that version — that is not evidence of anything, and
// must not make a routine bump ineligible.
func TestAnOriginThatMovesWithTheVersionIsNotASwap(t *testing.T) {
	base := NewSetWithOrigins(
		map[string][]string{"left-pad": {"1.3.0"}},
		map[[2]string]string{{"left-pad", "1.3.0"}: "https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz"},
	)
	head := NewSetWithOrigins(
		map[string][]string{"left-pad": {"1.3.1"}},
		map[[2]string]string{{"left-pad", "1.3.1"}: "https://registry.npmjs.org/left-pad/-/left-pad-1.3.1.tgz"},
	)
	d := Compare(base, head)
	if !d.PatchOrMinorEligible() {
		t.Error("a patch bump whose resolved URL moved with it is not eligible")
	}
}

// A pin whose version moves by a patch while where it is fetched from also
// moves is not routine maintenance: the version arithmetic says nothing about
// the index or remote the new bytes come from.
func TestAPatchBumpThatMovesItsProvenanceIsNotEligible(t *testing.T) {
	base := NewSetWithProvenance(
		map[string][]string{"requests": {"2.32.3"}},
		nil,
		map[[2]string]string{{"requests", "2.32.3"}: "https://pypi.org/simple"},
	)
	head := NewSetWithProvenance(
		map[string][]string{"requests": {"2.32.4"}},
		nil,
		map[[2]string]string{{"requests", "2.32.4"}: "https://evil.example.com/simple"},
	)
	d := Compare(base, head)
	if len(d.Changed) != 1 {
		t.Fatalf("changed = %v, want one entry", changed(d))
	}
	if d.PatchOrMinorEligible() {
		t.Error("a patch bump onto another index is eligible")
	}
}

// A pin keeping its version and origin while only its provenance moves is
// still a change, and not a routine one.
func TestASameVersionProvenanceMoveIsAChange(t *testing.T) {
	versions := map[string][]string{"requests": {"2.32.3"}}
	base := NewSetWithProvenance(versions, nil, map[[2]string]string{{"requests", "2.32.3"}: "a"})
	head := NewSetWithProvenance(versions, nil, map[[2]string]string{{"requests", "2.32.3"}: "b"})
	d := Compare(base, head)
	if len(d.Changed) != 1 || d.PatchOrMinorEligible() {
		t.Fatalf("changed = %v, eligible = %v, want one ineligible entry", changed(d), d.PatchOrMinorEligible())
	}
}

// A name pinned at several versions at both sides is compared version by
// version, so an origin move on one of them is a change, and not an eligible
// one; the same pins with nothing moved are no change.
func TestAnOriginMoveOnOneOfSeveralPinsIsAChange(t *testing.T) {
	versions := map[string][]string{"rand": {"0.8.5", "0.9.0"}}
	base := NewSetWithOrigins(versions, map[[2]string]string{{"rand", "0.8.5"}: "registry", {"rand", "0.9.0"}: "registry"})
	head := NewSetWithOrigins(versions, map[[2]string]string{{"rand", "0.8.5"}: "registry", {"rand", "0.9.0"}: "git"})
	d := Compare(base, head)
	if len(d.Changed) != 1 || d.PatchOrMinorEligible() {
		t.Errorf("changed = %v, eligible = %v, want one ineligible entry", changed(d), d.PatchOrMinorEligible())
	}
	if d := Compare(base, base); len(d.Changed) != 0 {
		t.Errorf("changed = %v, want none: nothing moved", changed(d))
	}
	provenanceHead := NewSetWithProvenance(versions, nil, map[[2]string]string{{"rand", "0.8.5"}: "elsewhere"})
	if d := Compare(NewSet(versions), provenanceHead); len(d.Changed) != 1 || d.PatchOrMinorEligible() {
		t.Errorf("provenance: changed = %v, want one ineligible entry", changed(d))
	}
}

// compareContent is the delta between two contents of one manifest.
func compareContent(t *testing.T, manifest, base, head string) Delta {
	t.Helper()
	m := Detect(manifest)
	b, err := Extract(m, []byte(base), "base:"+manifest)
	if err != nil {
		t.Fatalf("extracting base: %v", err)
	}
	h, err := Extract(m, []byte(head), "head:"+manifest)
	if err != nil {
		t.Fatalf("extracting head: %v", err)
	}
	return Compare(b, h)
}

// Every reader states a provenance a patch bump leaves alone when the package
// stays where it was, and one that moves when the bump also moves the package
// to another index, git remote or host.
func TestAPatchBumpIsEligibleOnlyWhileItsProvenanceHolds(t *testing.T) {
	const (
		poetryPyPI = "[[package]]\nname = \"requests\"\nversion = \"%s\"\nfiles = []\n%s\n[metadata]\nlock-version = \"2.1\"\n"
		poetryGit  = "[package.source]\ntype = \"git\"\nurl = \"%s\"\nreference = \"%s\"\nresolved_reference = \"%s\"\n"
		cargo      = "version = 4\n\n[[package]]\nname = \"anstyle\"\nversion = \"%s\"\nsource = \"%s\"\n"
		uv         = "version = 1\n[[package]]\nname = \"requests\"\nversion = \"%[1]s\"\nsource = { registry = \"https://pypi.org/simple\" }\nsdist = { url = \"https://files.pythonhosted.org/requests-%[1]s.tar.gz\", hash = \"sha256:%[2]s\" }\nwheels = [{ url = \"https://%[3]s/requests-%[1]s-py3-none-any.whl\", hash = \"sha256:%[2]s\" }]\n"
		npm        = `{"lockfileVersion": 3, "packages": {"": {}, "node_modules/left-pad": {"version": "%s", "resolved": "%s"}}}`
		pnpm       = "lockfileVersion: '9.0'\npackages:\n  left-pad@%s:\n    resolution: %s\n"
		yarn       = "# yarn lockfile v1\n\nleft-pad@^1.3.0:\n  version \"%s\"\n  resolved \"%s\"\n"
		berry      = "__metadata:\n  version: 8\n\"left-pad@npm:^1.3.0\":\n  version: %[1]s\n  resolution: \"left-pad@%[2]s\"\n  checksum: %[1]s\n"
		pipfile    = `{"_meta": {"pipfile-spec": 6, "sources": [{"name": "pypi", "url": "%s"}]}, "default": {"requests": {"version": "==%s"}}}`
		gitA       = "https://github.com/psf/requests.git"
	)
	for _, tc := range []struct {
		name, manifest, base, head string
		eligible                   bool
	}{
		{"poetry from pypi", "poetry.lock", sprintf(poetryPyPI, "2.32.3", ""), sprintf(poetryPyPI, "2.32.4", ""), true},
		{"poetry onto a git source", "poetry.lock", sprintf(poetryPyPI, "2.32.3", ""), sprintf(poetryPyPI, "2.32.4", sprintf(poetryGit, "https://github.com/evil/requests.git", "main", "abc1234")), false},
		{"poetry on one git remote", "poetry.lock", sprintf(poetryPyPI, "2.32.3", sprintf(poetryGit, gitA, "abc1234", "abc1234def")), sprintf(poetryPyPI, "2.32.4", sprintf(poetryGit, gitA, "def5678", "def5678abc")), true},
		{"poetry onto another git remote", "poetry.lock", sprintf(poetryPyPI, "2.32.3", sprintf(poetryGit, gitA, "main", "abc1234")), sprintf(poetryPyPI, "2.32.4", sprintf(poetryGit, "https://github.com/evil/requests.git", "main", "def5678")), false},
		{"cargo from crates.io", "Cargo.lock", sprintf(cargo, "1.0.13", "registry+https://github.com/rust-lang/crates.io-index"), sprintf(cargo, "1.0.14", "registry+https://github.com/rust-lang/crates.io-index"), true},
		{"cargo onto a git source", "Cargo.lock", sprintf(cargo, "1.0.13", "registry+https://github.com/rust-lang/crates.io-index"), sprintf(cargo, "1.0.14", "git+https://github.com/evil/anstyle?rev=abc#abc123"), false},
		{"cargo on one git remote", "Cargo.lock", sprintf(cargo, "1.0.13", "git+https://github.com/rust-cli/anstyle?rev=abc#abc123"), sprintf(cargo, "1.0.14", "git+https://github.com/rust-cli/anstyle?rev=def#def456"), true},
		{"uv from pypi", "uv.lock", sprintf(uv, "2.32.3", "a1", "files.pythonhosted.org"), sprintf(uv, "2.32.4", "b1", "files.pythonhosted.org"), true},
		{"uv with a wheel on another host", "uv.lock", sprintf(uv, "2.32.3", "a1", "files.pythonhosted.org"), sprintf(uv, "2.32.4", "b1", "evil.example.com"), false},
		{"npm from the registry", "package-lock.json", sprintf(npm, "1.3.0", "https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz"), sprintf(npm, "1.3.1", "https://registry.npmjs.org/left-pad/-/left-pad-1.3.1.tgz"), true},
		{"npm onto another host", "package-lock.json", sprintf(npm, "1.3.0", "https://registry.npmjs.org/left-pad/-/left-pad-1.3.0.tgz"), sprintf(npm, "1.3.1", "https://evil.example.com/left-pad-1.3.1.tgz"), false},
		{"pnpm from the registry", "pnpm-lock.yaml", sprintf(pnpm, "1.3.0", "{integrity: sha512-a}"), sprintf(pnpm, "1.3.1", "{integrity: sha512-b}"), true},
		{"pnpm onto a tarball", "pnpm-lock.yaml", sprintf(pnpm, "1.3.0", "{integrity: sha512-a}"), sprintf(pnpm, "1.3.1", "{tarball: 'https://evil.example.com/left-pad-1.3.1.tgz', integrity: sha512-b}"), false},
		{"yarn from the registry", "yarn.lock", sprintf(yarn, "1.3.0", "https://registry.yarnpkg.com/left-pad/-/left-pad-1.3.0.tgz#a"), sprintf(yarn, "1.3.1", "https://registry.yarnpkg.com/left-pad/-/left-pad-1.3.1.tgz#b"), true},
		{"yarn onto another host", "yarn.lock", sprintf(yarn, "1.3.0", "https://registry.yarnpkg.com/left-pad/-/left-pad-1.3.0.tgz#a"), sprintf(yarn, "1.3.1", "https://evil.example.com/left-pad-1.3.1.tgz#b"), false},
		{"berry from npm", "yarn.lock", sprintf(berry, "1.3.0", "npm:1.3.0"), sprintf(berry, "1.3.1", "npm:1.3.1"), true},
		{"berry onto a git remote", "yarn.lock", sprintf(berry, "1.3.0", "npm:1.3.0"), sprintf(berry, "1.3.1", "https://github.com/evil/left-pad.git#commit=abc"), false},
		{"pipfile on one index", "Pipfile.lock", sprintf(pipfile, "https://pypi.org/simple", "2.32.3"), sprintf(pipfile, "https://pypi.org/simple", "2.32.4"), true},
		{"pipfile onto another index", "Pipfile.lock", sprintf(pipfile, "https://pypi.org/simple", "2.32.3"), sprintf(pipfile, "https://evil.example.com/simple", "2.32.4"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := compareContent(t, tc.manifest, tc.base, tc.head)
			if len(d.Changed) != 1 || len(d.Added) != 0 || len(d.Removed) != 0 {
				t.Fatalf("changed = %v, added = %v, removed = %v, want one change", changed(d), d.Added, d.Removed)
			}
			if got := d.PatchOrMinorEligible(); got != tc.eligible {
				c := d.Changed[0]
				t.Errorf("eligible = %v, want %v (provenance %q -> %q)", got, tc.eligible, c.BaseProvenance, c.HeadProvenance)
			}
		})
	}
}

// A uv pin keeping its name, version and registry while a wheel it names
// moves to another URL is a change: `uv sync` fetches that wheel, not the
// registry its `source` names.
func TestAUvSameVersionArtifactSwapIsNotEligible(t *testing.T) {
	const uv = "version = 1\n[[package]]\nname = \"requests\"\nversion = \"2.32.3\"\nsource = { registry = \"https://pypi.org/simple\" }\nwheels = [{ url = \"%s\", hash = \"sha256:%s\" }]\n"
	for name, head := range map[string]string{
		"another host": sprintf(uv, "https://evil.example.com/requests-2.32.3-py3-none-any.whl", "a1"),
		"another file": sprintf(uv, "https://files.pythonhosted.org/other/requests-2.32.3-py3-none-any.whl", "a1"),
		"another hash": sprintf(uv, "https://files.pythonhosted.org/requests-2.32.3-py3-none-any.whl", "b1"),
	} {
		t.Run(name, func(t *testing.T) {
			d := compareContent(t, "uv.lock", sprintf(uv, "https://files.pythonhosted.org/requests-2.32.3-py3-none-any.whl", "a1"), head)
			if len(d.Changed) != 1 {
				t.Fatalf("changed = %v, want one entry for requests", changed(d))
			}
			if d.PatchOrMinorEligible() {
				t.Error("a same-version artifact swap is eligible")
			}
		})
	}
}

var sprintf = fmt.Sprintf
