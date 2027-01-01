package affected

import "testing"

func TestGradleLockfilesInvalidate(t *testing.T) {
	for _, p := range []string{"gradle.lockfile", "app/buildscript-gradle.lockfile", "app/settings-gradle.lockfile"} {
		if !matchesAny(invalidators, p) {
			t.Errorf("%s is not an invalidator", p)
		}
	}
}
