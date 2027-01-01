package depdelta

import (
	"path"

	"lydite/lydite/internal/gradle"
)

// Ecosystem is the package manager a manifest belongs to.
type Ecosystem string

const (
	// EcosystemNone is a path that is no dependency manifest. It is the zero
	// value, so a Manifest nobody detected names no ecosystem rather than
	// Go's.
	EcosystemNone Ecosystem = ""
	// EcosystemGo is `go.mod` and `go.sum`.
	EcosystemGo Ecosystem = "go"
	// EcosystemCargo is `Cargo.lock` and `Cargo.toml`.
	EcosystemCargo Ecosystem = "cargo"
	// EcosystemNPM is `package-lock.json` and `package.json`, whose
	// requirements any of the npm, pnpm and yarn lockfiles may resolve.
	EcosystemNPM Ecosystem = "npm"
	// EcosystemYarn is `yarn.lock`, in either of its two incompatible
	// formats: yarn 1's own line format and berry's YAML.
	EcosystemYarn Ecosystem = "yarn"
	// EcosystemPnpm is `pnpm-lock.yaml`, read at lockfile version 9.
	EcosystemPnpm Ecosystem = "pnpm"
	// EcosystemPip is Python's: `requirements.txt` read for its exact `==`
	// pins, the `poetry.lock`, `uv.lock` and `Pipfile.lock` lockfiles, and
	// the requirements `pyproject.toml` declares.
	EcosystemPip Ecosystem = "pip"
	// EcosystemGradle is Gradle's `gradle.lockfile`,
	// `buildscript-gradle.lockfile` and `settings-gradle.lockfile`, whose pins
	// are Maven modules.
	EcosystemGradle Ecosystem = "gradle"
	// EcosystemActions is GitHub Actions: the `uses:` references a workflow
	// or an action's own metadata file names.
	EcosystemActions Ecosystem = "github-actions"
)

// Manifest is the kind of dependency manifest a path names.
//
// Detection and reading are separate questions, answered by Detect and
// Readable. A kind detected with no reader of its own is a gap a caller
// reports by name: a reader written by guessing at a format fails in the one
// direction that matters — it reports no additions from a file it
// half-understood — so a format is named before it is read.
type Manifest string

const (
	// ManifestNone is a path naming no dependency manifest at all.
	ManifestNone                  Manifest = ""
	ManifestGoMod                 Manifest = "go.mod"
	ManifestGoSum                 Manifest = "go.sum"
	ManifestCargoLock             Manifest = "Cargo.lock"
	ManifestNPMLock               Manifest = "package-lock.json"
	ManifestYarnLock              Manifest = "yarn.lock"
	ManifestPnpmLock              Manifest = "pnpm-lock.yaml"
	ManifestRequirements          Manifest = "requirements.txt"
	ManifestPoetryLock            Manifest = "poetry.lock"
	ManifestUvLock                Manifest = "uv.lock"
	ManifestPipfileLock           Manifest = "Pipfile.lock"
	ManifestGradleLock            Manifest = gradle.LockfileName
	ManifestGradleBuildscriptLock Manifest = gradle.BuildscriptLockfileName
	ManifestGradleSettingsLock    Manifest = gradle.SettingsLockfileName
	// ManifestPackageJSON, ManifestCargoToml and ManifestPyproject declare
	// requirements rather than pin versions, and are compared by
	// CompareDeclared (see Declares).
	ManifestPackageJSON Manifest = "package.json"
	ManifestCargoToml   Manifest = "Cargo.toml"
	ManifestPyproject   Manifest = "pyproject.toml"
	// ManifestActions is a workflow directly under `.github/workflows/`, or an
	// `action.yml`/`action.yaml` anywhere in the tree. It is the one kind
	// recognised by more than its base name, because a workflow's file name
	// is the author's own choice.
	ManifestActions Manifest = "github-actions"
)

// manifests is every manifest recognised by its file name alone, keyed by it
// wherever in the tree it sits.
//
// A manifest is recognised by its path alone, because that is what a changed
// path answers completely. Reading a component's declared
// lockfile instead would make a question about paths depend on component
// loading, and would go wrong by missing a manifest no component declared.
var manifests = map[string]Manifest{
	string(ManifestGradleLock):            ManifestGradleLock,
	string(ManifestGradleBuildscriptLock): ManifestGradleBuildscriptLock,
	string(ManifestGradleSettingsLock):    ManifestGradleSettingsLock,
	string(ManifestGoMod):                 ManifestGoMod,
	string(ManifestGoSum):                 ManifestGoSum,
	string(ManifestCargoLock):             ManifestCargoLock,
	string(ManifestNPMLock):               ManifestNPMLock,
	string(ManifestYarnLock):              ManifestYarnLock,
	string(ManifestPnpmLock):              ManifestPnpmLock,
	string(ManifestRequirements):          ManifestRequirements,
	string(ManifestPoetryLock):            ManifestPoetryLock,
	string(ManifestUvLock):                ManifestUvLock,
	string(ManifestPipfileLock):           ManifestPipfileLock,
	string(ManifestPackageJSON):           ManifestPackageJSON,
	string(ManifestCargoToml):             ManifestCargoToml,
	string(ManifestPyproject):             ManifestPyproject,
}

// Detect is the manifest a repository-root-relative path names, and
// ManifestNone when it names none.
//
// A workflow is recognised only directly under the repository root's
// `.github/workflows/`, the one directory GitHub runs workflows from.
func Detect(p string) Manifest {
	if m, ok := manifests[path.Base(p)]; ok {
		return m
	}
	switch {
	case path.Base(p) == "action.yml", path.Base(p) == "action.yaml":
		return ManifestActions
	case path.Dir(p) == ".github/workflows" && (path.Ext(p) == ".yml" || path.Ext(p) == ".yaml"):
		return ManifestActions
	}
	return ManifestNone
}

// Ecosystem is the package manager this manifest belongs to.
func (m Manifest) Ecosystem() Ecosystem {
	switch m {
	case ManifestGoMod, ManifestGoSum:
		return EcosystemGo
	case ManifestCargoLock, ManifestCargoToml:
		return EcosystemCargo
	case ManifestNPMLock, ManifestPackageJSON:
		return EcosystemNPM
	case ManifestYarnLock:
		return EcosystemYarn
	case ManifestPnpmLock:
		return EcosystemPnpm
	case ManifestRequirements, ManifestPoetryLock, ManifestUvLock, ManifestPipfileLock, ManifestPyproject:
		return EcosystemPip
	case ManifestGradleLock, ManifestGradleBuildscriptLock, ManifestGradleSettingsLock:
		return EcosystemGradle
	case ManifestActions:
		return EcosystemActions
	}
	return EcosystemNone
}

// Readable reports whether Extract can build a set from this manifest's
// content. A manifest that is not readable is one a comparison cannot be made
// over, never one with nothing to say.
//
// ManifestActions is compared by CompareActions rather than by Compare over two
// extracted sets: a reference's version is not readable off its own text alone
// when it is a commit pin, and the lines the change touches decide whether the
// file moved versions only.
//
// A manifest that Declares is not readable either: a requirement is not a
// pinned version, so it has no set to extract.
func (m Manifest) Readable() bool {
	switch m {
	case ManifestGoMod, ManifestGoSum, ManifestCargoLock, ManifestNPMLock, ManifestYarnLock, ManifestPnpmLock,
		ManifestRequirements, ManifestPoetryLock, ManifestUvLock, ManifestPipfileLock, ManifestActions,
		ManifestGradleLock, ManifestGradleBuildscriptLock, ManifestGradleSettingsLock:
		return true
	}
	return false
}

// Declares reports whether this manifest states the requirements its
// dependencies must meet rather than the versions they resolved to. Such a
// manifest is compared by CompareDeclared, never by Extract.
func (m Manifest) Declares() bool {
	switch m {
	case ManifestPackageJSON, ManifestCargoToml, ManifestPyproject:
		return true
	}
	return false
}
