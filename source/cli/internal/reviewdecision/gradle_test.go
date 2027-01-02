package reviewdecision

import (
	"path/filepath"
	"strings"
	"testing"

	"lydite/lydite/internal/component"
	"lydite/lydite/internal/depdelta"
	"lydite/lydite/internal/referral"
)

func TestGradleLockfilesAreMeasured(t *testing.T) {
	dir, base := repo(t,
		map[string]string{
			"gradle.lockfile":             "g:a:1.0.0=runtimeClasspath\nempty=\n",
			"buildscript-gradle.lockfile": "g:p:1.0.0=classpath\nempty=\n",
		},
		map[string]string{
			"gradle.lockfile":             "g:a:1.0.1=runtimeClasspath\ng:b:1.0.0=annotationProcessor\nempty=\n",
			"buildscript-gradle.lockfile": "g:p:1.0.1=classpath\nempty=\n",
			"settings-gradle.lockfile":    "not a pin\n",
		})

	deltas := measureDependencies(t.Context(), dir, base,
		[]string{"gradle.lockfile", "buildscript-gradle.lockfile", "settings-gradle.lockfile"}, nil)
	var d referral.Decision
	referDependencies(&d, deltas)

	got := kinds(d)
	if len(got) != 2 || got[0] != referral.DisqualificationDependencyAdded ||
		got[1] != referral.DisqualificationDependencyDeltaUnmeasured {
		t.Errorf("disqualifications = %+v", d.Disqualifications)
	}
	if got := ineligibleVersions(deltas); len(got) != 2 {
		t.Errorf("ineligible = %q, want the buildscript move and the unmeasured lockfile", got)
	}
}

// Only a moved pin is held to an advisory check; a reason on any other lockfile
// makes its whole change ineligible over versions that did not move.
func TestAGradleLockfileWithNoMovedPinIsNotMarkedUnadvised(t *testing.T) {
	deltas := []ManifestDelta{
		{Path: "a/gradle.lockfile", Delta: depdelta.Delta{Added: []string{"g:b"}}},
		{Path: "b/gradle.lockfile", Delta: depdelta.Delta{Changed: []depdelta.Change{{}}}},
	}
	markUnadvised(t.Context(), t.TempDir(), deltas)
	if deltas[0].Unadvised != "" || deltas[1].Unadvised == "" {
		t.Errorf("deltas = %+v, want the moved lockfile alone marked", deltas)
	}
}

// A lockfile below a component is read only through directories its walk
// enters.
func TestAGradleLockfileTheKotlinWalkSkipsIsMarkedUnadvised(t *testing.T) {
	files := map[string]string{
		component.FileName:               "components:\n  - name: app\n    dir: .\n    runner: gradle-kotlin\n",
		"node_modules/x/gradle.lockfile": "",
		"build/gradle.lockfile":          "",
	}
	dir, _ := repo(t, files, map[string]string{"other": ""})
	moved := depdelta.Delta{Changed: []depdelta.Change{{}}}
	deltas := []ManifestDelta{
		{Path: "node_modules/x/gradle.lockfile", Delta: moved},
		{Path: "build/gradle.lockfile", Delta: moved},
	}
	markUnadvised(t.Context(), dir, deltas)
	if deltas[0].Unadvised == "" || deltas[1].Unadvised != "" {
		t.Errorf("deltas = %+v, want the node_modules lockfile alone marked", deltas)
	}
}

// A Gradle pin's patch move meets the versions condition only where a declared
// Kotlin component's advisory check reads the lockfile holding it.
func TestDecideRefersAGradleMoveNoAdvisoryCheckReads(t *testing.T) {
	const lock = "legacy/gradle.lockfile"
	rootKotlin := "components:\n  - name: app\n    dir: .\n    runner: gradle-kotlin\n"
	goOnly := "components:\n  - name: cli\n    dir: .\n    runner: go-test\n"
	kotlin := "components:\n  - name: app\n    dir: legacy\n    runner: gradle-kotlin\n"
	for _, c := range []struct {
		name, root, declaration string
		eligible                bool
	}{
		{"go only", "", goOnly, false},
		{"under a Kotlin component", "", kotlin, true},
		{"under a Kotlin component of a scan root in a subdirectory", "sub/", kotlin, true},
		{"under a Kotlin component at the scan root", "", rootKotlin, true},
		{"under no directory of the only Kotlin component", "", strings.Replace(kotlin, "legacy", "leg", 1), false},
		{"unreadable declaration", "", "components: 3\n", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, base := repo(t,
				map[string]string{
					c.root + referral.FileName:  bumpExemption(c.root + lock),
					c.root + component.FileName: c.declaration,
					c.root + lock:               "g:a:1.0.0=runtimeClasspath\nempty=\n",
				},
				map[string]string{c.root + lock: "g:a:1.0.1=runtimeClasspath\nempty=\n"})
			got, err := Decide(t.Context(), Input{
				Dir: filepath.Join(dir, c.root), Base: base,
				ScanEvidence: func() bool { return true },
			})
			if err != nil {
				t.Fatalf("Decide: %v", err)
			}
			if got.Decision.Referred == c.eligible {
				t.Errorf("decision = %+v, ineligible = %q, want eligible %v",
					got.Decision, ineligibleVersions(got.Dependencies), c.eligible)
			}
		})
	}
}
