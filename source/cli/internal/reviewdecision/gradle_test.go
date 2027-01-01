package reviewdecision

import (
	"testing"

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
