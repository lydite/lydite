package depdelta

import (
	"reflect"
	"strings"
	"testing"
)

func gradleDelta(t *testing.T, path, base, head string) Delta {
	t.Helper()
	var sets [2]Set
	for i, content := range []string{base, head} {
		s, err := Extract(Detect(path), []byte(content), path)
		if err != nil {
			t.Fatal(err)
		}
		sets[i] = s
	}
	return Compare(sets[0], sets[1])
}

func TestGradleLockfilesAreDetectedAndReadable(t *testing.T) {
	for _, p := range []string{"gradle.lockfile", "app/buildscript-gradle.lockfile", "settings-gradle.lockfile"} {
		m := Detect(p)
		if m.Ecosystem() != EcosystemGradle || !m.Readable() || m.Declares() {
			t.Errorf("%s detects as %q", p, m)
		}
	}
}

func TestGradleAdditionsAreReadFromEveryConfiguration(t *testing.T) {
	for _, p := range []string{"gradle.lockfile", "buildscript-gradle.lockfile", "settings-gradle.lockfile"} {
		d := gradleDelta(t, p, "empty=\n", "g:a:1.0.0=annotationProcessor\nempty=\n")
		if !reflect.DeepEqual(d.Added, []string{"g:a"}) {
			t.Errorf("%s added = %v", p, d.Added)
		}
	}
}

func TestGradleAnUnreadableLockfileIsAnError(t *testing.T) {
	_, err := Extract(ManifestGradleLock, []byte("what\n"), "gradle.lockfile at HEAD")
	if err == nil || !strings.Contains(err.Error(), "gradle.lockfile at HEAD: line 1") {
		t.Errorf("err = %v", err)
	}
}

func TestGradleVersionMoveEligibility(t *testing.T) {
	for _, c := range []struct {
		name, path, configuration, base, head, reason string
	}{
		{"checked patch", "gradle.lockfile", "runtimeClasspath", "1.2.3", "1.2.4", ""},
		{"unchecked configuration", "gradle.lockfile", "annotationProcessor", "1.2.3", "1.2.4", "no configuration an advisory check reads"},
		{"buildscript lockfile", "buildscript-gradle.lockfile", "classpath", "1.2.3", "1.2.4", "no configuration an advisory check reads"},
		{"settings lockfile", "settings-gradle.lockfile", "runtimeClasspath", "1.2.3", "1.2.4", "no configuration an advisory check reads"},
		{"Final qualifier", "gradle.lockfile", "runtimeClasspath", "1.0.0.Final", "1.0.1.Final", "plain semver"},
		{"jre qualifier", "gradle.lockfile", "runtimeClasspath", "31.1-jre", "31.2-jre", "plain semver"},
		{"semver-shaped qualifier", "gradle.lockfile", "runtimeClasspath", "32.1.2-jre", "32.1.3-jre", "plain semver"},
		{"four positions", "gradle.lockfile", "runtimeClasspath", "2.13.4.2", "2.13.4.3", "plain semver"},
		{"qualifier on one side", "gradle.lockfile", "runtimeClasspath", "1.0.0", "1.0.1.Final", "plain semver"},
		{"major", "gradle.lockfile", "runtimeClasspath", "1.2.3", "2.0.0", "major bump"},
	} {
		lock := func(v string) string { return "g:a:" + v + "=" + c.configuration + "\nempty=\n" }
		d := gradleDelta(t, c.path, lock(c.base), lock(c.head))
		if len(d.Changed) != 1 {
			t.Fatalf("%s: changed = %+v", c.name, d.Changed)
		}
		got := d.Changed[0].Ineligible()
		if (c.reason == "") != (got == "") || !strings.Contains(got, c.reason) {
			t.Errorf("%s: Ineligible() = %q", c.name, got)
		}
	}
}
