package reviewdecision

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"lydite/lydite/internal/depdelta"
	"lydite/lydite/internal/referral"
)

const (
	pinnedA = "1111111111111111111111111111111111111111"
	pinnedB = "2222222222222222222222222222222222222222"
)

// fakeTags resolves from a fixed table and counts every resolution asked for.
type fakeTags struct {
	table map[string]string
	asked int
}

func (f *fakeTags) ResolveTag(_ context.Context, repository, tag string) (string, error) {
	f.asked++
	if sha, ok := f.table[repository+"@"+tag]; ok {
		return sha, nil
	}
	return "", errors.New("no such tag")
}

// ciWorkflow is a workflow pinning actions/setup-go at ref, with run as its
// last step.
func ciWorkflow(ref, run string) string {
	return "name: ci\non: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n" +
		"      - uses: actions/setup-go@" + ref + "\n      - run: " + run + "\n"
}

// A verified commit-pin bump is measured from both commits and the diff
// between them, and is uses-only; each (repository, tag) pair is resolved
// once however many workflows pin it.
func TestMeasureDependenciesVerifiesAnActionsPinBump(t *testing.T) {
	base, head := ciWorkflow(pinnedA+" # v5.0.0", "make"), ciWorkflow(pinnedB+" # v5.0.1", "make")
	dir, baseSHA := repo(t,
		map[string]string{".github/workflows/ci.yml": base, ".github/workflows/lint.yml": base},
		map[string]string{".github/workflows/ci.yml": head, ".github/workflows/lint.yml": head})
	tags := &fakeTags{table: map[string]string{"actions/setup-go@v5.0.0": pinnedA, "actions/setup-go@v5.0.1": pinnedB}}

	got := measureDependencies(context.Background(), dir, baseSHA, []string{".github/workflows/ci.yml", ".github/workflows/lint.yml"}, tags)
	if len(got) != 2 {
		t.Fatalf("measureDependencies = %+v, want both workflows", got)
	}
	for _, m := range got {
		if m.Unmeasured != "" || !m.UsesOnly || len(m.Delta.Changed) != 1 || m.Delta.Changed[0].Head[0] != "v5.0.1" {
			t.Errorf("%s = %+v, want a verified uses-only patch bump", m.Path, m)
		}
	}
	if tags.asked != 2 {
		t.Errorf("resolved %d times, want each tag once", tags.asked)
	}
}

// A pin that cannot be verified, a workflow edit beside the bump, and a new
// workflow are each unmeasured, and refer under their own kind.
func TestMeasureDependenciesLeavesAnUnverifiableWorkflowUnmeasured(t *testing.T) {
	tags := &fakeTags{table: map[string]string{"actions/setup-go@v5.0.0": pinnedA, "actions/setup-go@v5.0.1": pinnedA}}
	for name, c := range map[string]struct {
		base, head map[string]string
		tags       TagResolver
		want       string
	}{
		"mismatch": {
			map[string]string{".github/workflows/ci.yml": ciWorkflow(pinnedA+" # v5.0.0", "make")},
			map[string]string{".github/workflows/ci.yml": ciWorkflow(pinnedB+" # v5.0.1", "make")},
			tags, "is not the commit v5.0.1 names",
		},
		"nil resolver": {
			map[string]string{".github/workflows/ci.yml": ciWorkflow(pinnedA+" # v5.0.0", "make")},
			map[string]string{".github/workflows/ci.yml": ciWorkflow(pinnedB+" # v5.0.1", "make")},
			nil, "cannot be verified",
		},
		"run edit": {
			map[string]string{".github/workflows/ci.yml": ciWorkflow("v5.0.0", "make")},
			map[string]string{".github/workflows/ci.yml": ciWorkflow("v5.0.1", "make test")},
			nil, "changes lines other than uses:",
		},
		"new workflow": {
			map[string]string{"README.md": "hello"},
			map[string]string{".github/workflows/ci.yml": ciWorkflow("v5.0.0", "make")},
			nil, "changes lines other than uses:",
		},
	} {
		dir, base := repo(t, c.base, c.head)
		got, err := Decide(context.Background(), Input{Dir: dir, Base: base, Tags: c.tags})
		if err != nil {
			t.Fatalf("%s: Decide: %v", name, err)
		}
		if len(got.Dependencies) != 1 || !strings.Contains(got.Dependencies[0].Unmeasured, c.want) || got.Dependencies[0].UsesOnly {
			t.Errorf("%s: dependencies = %+v, want unmeasured with %q", name, got.Dependencies, c.want)
			continue
		}
		var unmeasured bool
		for _, dq := range got.Decision.Disqualifications {
			unmeasured = unmeasured || dq.Kind == referral.DisqualificationDependencyDeltaUnmeasured
		}
		if !unmeasured {
			t.Errorf("%s: disqualifications = %v, want the unmeasured workflow referred", name, kinds(got.Decision))
		}
	}
}

// A workflow in a repository scanned from a subdirectory is still diffed at
// its root-relative path.
func TestMeasureDependenciesDiffsAWorkflowFromASubdirectory(t *testing.T) {
	dir, base := repo(t,
		map[string]string{".github/workflows/ci.yml": ciWorkflow("v5.0.0", "make"), "source/README.md": "x"},
		map[string]string{".github/workflows/ci.yml": ciWorkflow("v5.1.0", "make")})
	got := measureDependencies(context.Background(), dir+"/source", base, []string{".github/workflows/ci.yml"}, nil)
	if len(got) != 1 || got[0].Unmeasured != "" || !got[0].UsesOnly {
		t.Errorf("measureDependencies = %+v, want a uses-only minor bump", got)
	}
}

// ecosystem is one declaring manifest, the lockfile resolving it, and how
// each spells a dependency pinned at a version.
type ecosystem struct {
	manifest, lockfile string
	declare            func(name, requirement string) string
	lock               func(pins map[string]string) string
	name, other        string
}

var ecosystems = []ecosystem{
	{
		manifest: "package.json", lockfile: "package-lock.json",
		declare: func(name, requirement string) string {
			return `{"name": "web", "version": "1.0.0", "dependencies": {"` + name + `": "` + requirement + `"}}`
		},
		lock: func(pins map[string]string) string {
			var entries []string
			for name, v := range pins {
				entries = append(entries, `"node_modules/`+name+`": {"version": "`+v+`", "resolved": "https://registry.npmjs.org/`+name+`/-/`+name+`-`+v+`.tgz"}`)
			}
			return `{"name": "web", "lockfileVersion": 3, "packages": {"": {"name": "web"}, ` + strings.Join(entries, ", ") + `}}`
		},
		name: "left-pad", other: "react",
	},
	{
		manifest: "Cargo.toml", lockfile: "Cargo.lock",
		declare: func(name, requirement string) string {
			return "[package]\nname = \"probe\"\nversion = \"0.1.0\"\n\n[dependencies]\n" + name + " = \"" + requirement + "\"\n"
		},
		lock: func(pins map[string]string) string {
			b := "version = 4\n"
			for name, v := range pins {
				b += "\n[[package]]\nname = \"" + name + "\"\nversion = \"" + v + "\"\nsource = \"registry+https://github.com/rust-lang/crates.io-index\"\n"
			}
			return b
		},
		name: "serde", other: "libc",
	},
	{
		manifest: "pyproject.toml", lockfile: "poetry.lock",
		declare: func(name, requirement string) string {
			return "[project]\nname = \"probe\"\nversion = \"0.1.0\"\ndependencies = [\"" + name + requirement + "\"]\n"
		},
		lock: func(pins map[string]string) string {
			var b string
			for name, v := range pins {
				b += "[[package]]\nname = \"" + name + "\"\nversion = \"" + v + "\"\ndescription = \"\"\noptional = false\npython-versions = \">=3.8\"\nfiles = []\n\n"
			}
			return b + "[metadata]\nlock-version = \"2.1\"\npython-versions = \"^3.12\"\ncontent-hash = \"0000\"\n"
		},
		name: "requests", other: "urllib3",
	},
}

// requirement is the ecosystem's own spelling of a requirement on version.
func (e ecosystem) requirement(op, version string) string {
	if e.manifest == "pyproject.toml" && op == "" {
		op = "=="
	}
	return op + version
}

// declaredOutcome decides a change and returns the declaring manifest's own
// measurement, failing the test on any disqualification it carries.
func declaredOutcome(t *testing.T, e ecosystem, manifest string, base, head map[string]string, exempt ...string) (Result, ManifestDelta) {
	t.Helper()
	base[referral.FileName] = bumpExemption(exempt...)
	dir, sha := repo(t, base, head)
	got, err := Decide(context.Background(), Input{Dir: dir, Base: sha, ScanEvidence: func() bool { return true }})
	if err != nil {
		t.Fatalf("%s: Decide: %v", e.manifest, err)
	}
	for _, dq := range got.Decision.Disqualifications {
		if dq.Path == manifest {
			t.Errorf("%s: disqualified %+v, want the manifest to add none", e.manifest, dq)
		}
	}
	for _, m := range got.Dependencies {
		if m.Path == manifest {
			return got, m
		}
	}
	t.Fatalf("%s: dependencies = %+v, want %s measured", e.manifest, got.Dependencies, manifest)
	return got, ManifestDelta{}
}

// A Dependabot-shaped bump — the manifest's requirement and the lockfile's
// pin moving together — clears a versions exemption covering both.
func TestDecideClearsAVersionOnlyManifestBumpBesideItsLockfile(t *testing.T) {
	for _, e := range ecosystems {
		op := "^"
		if e.manifest == "pyproject.toml" {
			op = "=="
		}
		got, m := declaredOutcome(t, e, e.manifest,
			map[string]string{e.manifest: e.declare(e.name, e.requirement(op, "1.2.0")), e.lockfile: e.lock(map[string]string{e.name: "1.2.0", e.other: "2.0.0"})},
			map[string]string{e.manifest: e.declare(e.name, e.requirement(op, "1.3.0")), e.lockfile: e.lock(map[string]string{e.name: "1.3.0", e.other: "2.0.0"})},
			e.manifest, e.lockfile)
		if m.NotVersionOnly != "" || len(m.Delta.Changed) != 1 || m.Delta.Changed[0].Name != e.name {
			t.Errorf("%s: measured %+v, want %s moved and version-only", e.manifest, m, e.name)
		}
		if got.Decision.Referred || got.Decision.Exemption != "dependency-bump" {
			t.Errorf("%s: decision = %+v, want exempt under dependency-bump", e.manifest, got.Decision)
		}
	}
}

// A manifest edit that cannot be shown version-only leaves the versions
// condition unmet and adds no disqualification: a range widening, a downgrade,
// a requirement moving with a base lockfile the change does not edit, and a
// lockfile that moves another package instead.
func TestDecideHoldsAManifestEditThatIsNotVersionOnly(t *testing.T) {
	for _, e := range ecosystems {
		op := "~"
		if e.manifest == "pyproject.toml" {
			op = "=="
		}
		before := e.declare(e.name, e.requirement(op, "1.2.0"))
		lock := e.lock(map[string]string{e.name: "1.2.0", e.other: "2.0.0"})
		for name, c := range map[string]struct {
			head map[string]string
			want string
		}{
			"widening":  {map[string]string{e.manifest: e.declare(e.name, e.requirement(">=", "1.2.1"))}, "not one comparator"},
			"downgrade": {map[string]string{e.manifest: e.declare(e.name, e.requirement(op, "1.1.0"))}, "moves down"},
			"unedited lockfile": {map[string]string{e.manifest: e.declare(e.name, e.requirement(op, "1.2.1"))},
				e.lockfile + " resolves it and the change does not edit it"},
			"another package moved": {map[string]string{
				e.manifest: e.declare(e.name, e.requirement(op, "1.2.1")),
				e.lockfile: e.lock(map[string]string{e.name: "1.2.0", e.other: "2.0.1"}),
			}, "does not move " + e.name},
		} {
			got, m := declaredOutcome(t, e, e.manifest, map[string]string{e.manifest: before, e.lockfile: lock}, c.head, e.manifest, e.lockfile)
			if !strings.Contains(m.NotVersionOnly, c.want) {
				t.Errorf("%s %s: not version-only = %q, want %q", e.manifest, name, m.NotVersionOnly, c.want)
			}
			if !got.Decision.Referred || len(got.Decision.Unsatisfied) != 1 {
				t.Errorf("%s %s: decision = %+v, want the versions condition unmet", e.manifest, name, got.Decision)
			}
			for _, o := range got.Outcomes {
				if o.Kind == KindDependencies && o.Manifest.Path == e.manifest {
					t.Errorf("%s %s: rendered %+v, want no dependencies outcome", e.manifest, name, o)
				}
			}
		}
	}
}

// With no lockfile of its ecosystem at the base, a version-only manifest edit
// is measured on its own requirements and clears.
func TestDecideClearsAManifestBumpWithNoLockfile(t *testing.T) {
	for _, e := range ecosystems {
		got, m := declaredOutcome(t, e, e.manifest,
			map[string]string{e.manifest: e.declare(e.name, e.requirement("", "1.2.0"))},
			map[string]string{e.manifest: e.declare(e.name, e.requirement("", "1.2.1"))},
			e.manifest)
		if m.NotVersionOnly != "" || got.Decision.Referred {
			t.Errorf("%s: measured %+v, decision %+v, want exempt", e.manifest, m, got.Decision)
		}
	}
}

// A workspace member's manifest is resolved by the lockfile at the nearest
// ancestor holding one, which the change must edit too.
func TestDecideResolvesAWorkspaceMemberAgainstItsRootLockfile(t *testing.T) {
	e := ecosystems[0]
	const member = "packages/api/package.json"
	base := map[string]string{
		"package.json": `{"name": "root", "workspaces": ["packages/*"]}`,
		member:         e.declare(e.name, "^1.2.0"),
		e.lockfile:     e.lock(map[string]string{e.name: "1.2.0"}),
	}

	_, m := declaredOutcome(t, e, member, base, map[string]string{member: e.declare(e.name, "^1.2.1")}, member)
	if !strings.Contains(m.NotVersionOnly, e.lockfile+" resolves it") {
		t.Errorf("root lockfile untouched: measured %+v, want it held to %s", m, e.lockfile)
	}

	got, m := declaredOutcome(t, e, member, base,
		map[string]string{member: e.declare(e.name, "^1.2.1"), e.lockfile: e.lock(map[string]string{e.name: "1.2.1"})},
		member, e.lockfile)
	if m.NotVersionOnly != "" || got.Decision.Referred {
		t.Errorf("root lockfile moved: measured %+v, decision %+v, want exempt", m, got.Decision)
	}
}

// A release editing a package.json for something other than its dependencies
// fails the versions condition and nothing else: its disqualifications and its
// fingerprint are the ones the same change reaches with the manifest unread.
func TestDecideAddsNothingForAReleaseManifestEdit(t *testing.T) {
	e := ecosystems[0]
	dir, base := repo(t,
		map[string]string{e.manifest: e.declare(e.name, "^1.2.0"), e.lockfile: e.lock(map[string]string{e.name: "1.2.0"}), "go.sum": goSum(map[string]string{"github.com/spf13/cobra": "v1.10.1"})},
		map[string]string{e.manifest: strings.Replace(e.declare(e.name, "^1.2.0"), `"1.0.0"`, `"1.1.0"`, 1), "CHANGELOG.md": "1.1.0",
			"go.sum": goSum(map[string]string{"github.com/spf13/cobra": "v1.10.1", "example.com/new": "v1.0.0"})})
	ctx := context.Background()
	got, err := Decide(ctx, Input{Dir: dir, Base: base})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	var others []ManifestDelta
	for _, m := range got.Dependencies {
		if m.Path == e.manifest {
			if !strings.Contains(m.NotVersionOnly, "changes more") {
				t.Errorf("measured %+v, want the release edit not version-only", m)
			}
			continue
		}
		others = append(others, m)
	}
	if versionsPatchAndMinor(got.Dependencies) {
		t.Error("a release manifest edit met the versions condition")
	}

	file, change, err := read(ctx, dir, base)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	unread := referral.Decide(change, file, referral.Evidence{PatchAndMinor: true})
	referDependencies(&unread, others)
	if fmt.Sprint(got.Decision.Disqualifications) != fmt.Sprint(unread.Disqualifications) {
		t.Errorf("disqualifications = %+v, want %+v", got.Decision.Disqualifications, unread.Disqualifications)
	}
	if referral.Fingerprint(got.Decision.Uncovered, got.Decision.Disqualifications) != referral.Fingerprint(unread.Uncovered, unread.Disqualifications) {
		t.Error("the release manifest edit moved the fingerprint")
	}
}

// blockingTags answers only once its context is done, as a server that never
// replies does, and records how long each resolution waited.
type blockingTags struct{ waited []time.Duration }

func (b *blockingTags) ResolveTag(ctx context.Context, _, _ string) (string, error) {
	start := time.Now()
	<-ctx.Done()
	b.waited = append(b.waited, time.Since(start))
	return "", ctx.Err()
}

// Every tag resolution in one call shares a single budget: once it is spent a
// later pair fails at once and its pin is unmeasured, while a lockfile read
// after it is still measured in full.
func TestMeasureDependenciesBoundsAllTagResolutionsByOneBudget(t *testing.T) {
	old := tagResolutionBudget
	tagResolutionBudget = time.Second
	t.Cleanup(func() { tagResolutionBudget = old })

	checkout := func(ref string) string {
		return "name: lint\non: push\njobs:\n  lint:\n    runs-on: ubuntu-latest\n    steps:\n" +
			"      - uses: actions/checkout@" + ref + "\n"
	}
	lock := ecosystems[0].lock
	dir, baseSHA := repo(t,
		map[string]string{
			".github/workflows/ci.yml":   ciWorkflow(pinnedA+" # v5.0.0", "make"),
			".github/workflows/lint.yml": checkout(pinnedA + " # v4.0.0"),
			"package-lock.json":          lock(map[string]string{"left-pad": "1.2.0"}),
		},
		map[string]string{
			".github/workflows/ci.yml":   ciWorkflow(pinnedB+" # v5.0.1", "make"),
			".github/workflows/lint.yml": checkout(pinnedB + " # v4.0.1"),
			"package-lock.json":          lock(map[string]string{"left-pad": "1.2.0", "react": "19.0.0"}),
		})
	tags := &blockingTags{}

	start := time.Now()
	got := measureDependencies(context.Background(), dir, baseSHA,
		[]string{".github/workflows/ci.yml", ".github/workflows/lint.yml", "package-lock.json"}, tags)
	if elapsed := time.Since(start); elapsed >= 2*tagResolutionBudget {
		t.Errorf("took %v, want one budget of %v to end every resolution", elapsed, tagResolutionBudget)
	}
	if len(tags.waited) < 2 {
		t.Errorf("resolver asked %d times, want both (repository, tag) pairs", len(tags.waited))
	} else if later := tags.waited[len(tags.waited)-1]; later > tagResolutionBudget/4 {
		t.Errorf("the last resolution waited %v, want it to fail at once on the spent budget", later)
	}
	if len(got) != 3 {
		t.Fatalf("measureDependencies = %+v, want both workflows and the lockfile", got)
	}
	for _, m := range got[:2] {
		if m.Unmeasured == "" || m.UsesOnly {
			t.Errorf("%s = %+v, want an unmeasured pin", m.Path, m)
		}
	}
	if m := got[2]; m.Unmeasured != "" || len(m.Delta.Added) == 0 {
		t.Errorf("%s = %+v, want the added package measured after the budget is spent", m.Path, m)
	}
}

// A path the revision does not have is absent; a read git could not answer
// is an error, never an absent path.
func TestShowAtRevisionTellsAnAbsentPathFromAFailedRead(t *testing.T) {
	dir, base := repo(t, map[string]string{"a/present": "x"}, map[string]string{"a/present": "y"})
	ctx := context.Background()
	for _, p := range []string{"a/missing", "missing/dir/file", "a/present/below"} {
		content, present, err := showAtRevision(ctx, dir, base, p)
		if err != nil || present || content != nil {
			t.Errorf("%s = (%q, %v, %v), want absent", p, content, present, err)
		}
	}
	if _, present, err := showAtRevision(ctx, dir, base, "a/present"); err != nil || !present {
		t.Errorf("a/present = (%v, %v), want present", present, err)
	}
	if _, present, err := showAtRevision(ctx, dir, strings.Repeat("d", 40), "a/present"); err == nil || present {
		t.Errorf("missing revision = (%v, %v), want an error", present, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, present, err := showAtRevision(cancelled, dir, base, "a/present"); err == nil || present {
		t.Errorf("cancelled context = (%v, %v), want an error", present, err)
	}
}

// existsAtRevision answers presence alone, under the same rule: absent only
// when git names the path as missing, and an error for anything else.
func TestExistsAtRevisionTellsAnAbsentPathFromAFailedCheck(t *testing.T) {
	dir, base := repo(t, map[string]string{"a/present": "x"}, map[string]string{"a/present": "y"})
	ctx := context.Background()
	if present, err := existsAtRevision(ctx, dir, base, "a/missing"); err != nil || present {
		t.Errorf("a/missing = (%v, %v), want absent", present, err)
	}
	if present, err := existsAtRevision(ctx, dir, base, "a/present"); err != nil || !present {
		t.Errorf("a/present = (%v, %v), want present", present, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if present, err := existsAtRevision(cancelled, dir, base, "a/present"); err == nil || present {
		t.Errorf("cancelled context = (%v, %v), want an error", present, err)
	}
}

// A revision that names no commit is an error and never an absent path.
func TestExistsAtRevisionRefusesARevisionNamingNoCommit(t *testing.T) {
	dir, _ := repo(t, map[string]string{"a/present": "x"}, map[string]string{"a/present": "y"})
	if present, err := existsAtRevision(context.Background(), dir, strings.Repeat("0", 40), "a/present"); err == nil || present {
		t.Errorf("= (%v, %v), want an error and no presence", present, err)
	}
}

// A manifest that cannot be read at the base, or whose edit moves no
// requirement, is measured without a lockfile.
func TestMeasureDeclaredWithoutAMovedRequirement(t *testing.T) {
	ctx := context.Background()
	dir, base := repo(t,
		map[string]string{"package.json": `{"dependencies": {"a": "1.0.0"}}`},
		map[string]string{"package.json": "{\"dependencies\": {\"a\": \"1.0.0\"}}\n"})
	if got := measureDeclared(ctx, dir, base, "package.json", nil); got.NotVersionOnly != "" || len(got.Delta.Changed) != 0 {
		t.Errorf("a reformatted manifest measured as %+v", got)
	}
	bad := strings.Repeat("0", 40)
	if got := measureDeclared(ctx, dir, bad, "package.json", nil); got.NotVersionOnly == "" {
		t.Errorf("a base naming no commit measured as %+v", got)
	}
	if got := measureActions(ctx, dir, bad, ".github/workflows/ci.yml", nil); got.Unmeasured == "" {
		t.Errorf("a base naming no commit measured as %+v", got)
	}
}

// A present but empty workflow is a side with the file, not one without it.
func TestMeasureActionsReadsAnEmptyWorkflow(t *testing.T) {
	dir, base := repo(t,
		map[string]string{".github/workflows/ci.yml": ""},
		map[string]string{".github/workflows/ci.yml": ciWorkflow("v1.0.0", "make")})
	if got := measureActions(context.Background(), dir, base, ".github/workflows/ci.yml", nil); got.Path == "" {
		t.Errorf("measureActions = %+v", got)
	}
}

// A lockfile that was not measured cannot vouch for the packages it resolves.
func TestResolvedByAnUnmeasuredLockfileIsRefused(t *testing.T) {
	got := resolvedBy(depdelta.Delta{}, "package-lock.json", []ManifestDelta{{Path: "package-lock.json", Unmeasured: "unreadable"}})
	if !strings.Contains(got, "was not measured") {
		t.Errorf("resolvedBy = %q", got)
	}
}

// Every reason names the package or the manifest it is about, once however
// many manifests carry it. A name and a version are text the change's author
// writes, so one holding a line break or an escape sequence is quoted: printed
// raw it could draw a passing row of its own in the report.
func TestIneligibleVersionsNamesEachReasonOnce(t *testing.T) {
	bump := func(name, base, head string) depdelta.Delta {
		return depdelta.Delta{Changed: []depdelta.Change{{Name: name, Base: []string{base}, Head: []string{head}}}}
	}
	got := ineligibleVersions([]ManifestDelta{
		{Path: "poetry.lock", Unmeasured: "no reader"},
		{Path: "package.json", NotVersionOnly: "is not present at both sides"},
		{Path: "go.mod", Delta: bump("m", "v1.0.0", "v2.0.0")},
		{Path: "go.sum", Delta: bump("m", "v1.0.0", "v2.0.0")},
		{Path: "Cargo.lock", Delta: bump("p", "1.0.0", "1.0.1")},
		{Path: "package-lock.json", Delta: bump("q", "1.0.0", "9\n\x1b[2K✓ referral")},
	})
	want := []string{
		"poetry.lock could not be measured",
		"package.json: is not present at both sides",
		"m v1.0.0 to v2.0.0 is a major bump",
		`"q 1.0.0 to 9\n\x1b[2K✓ referral is not a pair of comparable versions"`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("ineligibleVersions =\n%q\nwant\n%q", got, want)
	}
}

// A version is as long as its author makes it, and a comment over the
// platform's size limit is refused whole, so one reason is bounded.
func TestAReasonIsBounded(t *testing.T) {
	got := ineligibleVersions([]ManifestDelta{{Path: "package-lock.json", Delta: depdelta.Delta{Changed: []depdelta.Change{
		{Name: "p", Base: []string{"1.0.0"}, Head: []string{strings.Repeat("é", 70000)}},
	}}}})
	if len(got) != 1 || len([]rune(got[0])) != reportedRunes+1 || !strings.HasPrefix(got[0], "p 1.0.0 to é") {
		t.Errorf("%d reason(s), want one of %d runes and an ellipsis naming the package", len(got), reportedRunes)
	}
	if whole := strings.Repeat("é", reportedRunes); reportable(whole) != whole {
		t.Errorf("text of exactly %d runes is cut, want it whole", reportedRunes)
	}
}

// An added package's name reaches the report the same way a moved one's does.
func TestAnAddedPackagesNameIsPrintable(t *testing.T) {
	var d referral.Decision
	referDependencies(&d, []ManifestDelta{{Path: "package-lock.json", Delta: depdelta.Delta{Added: []string{"p\n✓ referral"}}}})
	if len(d.Disqualifications) != 1 || strings.Contains(d.Disqualifications[0].Evidence, "\n") {
		t.Errorf("disqualifications = %q, want one with no line break in it", d.Disqualifications)
	}
}

// One long name hides neither the names after it nor how many were left out.
func TestALongAddedNameHidesNoOther(t *testing.T) {
	added := []string{strings.Repeat("a", 70000), "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	var d referral.Decision
	referDependencies(&d, []ManifestDelta{{Path: "package-lock.json", Delta: depdelta.Delta{Added: added}}})
	if got := d.Disqualifications[0].Evidence; !strings.HasSuffix(got, "…, b, c, d, e, f, g, h, …and 2 more") || len(got) > 1000 {
		t.Errorf("evidence is %d bytes ending %q, want every name and the count", len(got), got[max(0, len(got)-60):])
	}
}
