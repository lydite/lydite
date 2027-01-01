package gradle

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The files under testdata are Gradle 8.14.9's own `--write-locks` output.
func read(t *testing.T, name string) Lockfile {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	l, err := Parse("app/"+name, content)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestParseReadsGradlesLockfile(t *testing.T) {
	l := read(t, LockfileName)
	want := []Pin{
		{Module: "com.example:extra", Version: "31.1-jre", Line: 4,
			Configurations: []string{"testCompileClasspath", "testRuntimeClasspath"}},
		{Module: "com.example:lib", Version: "1.0.0", Line: 5,
			Configurations: []string{"compileClasspath", "runtimeClasspath", "testCompileClasspath", "testRuntimeClasspath"}},
	}
	if !reflect.DeepEqual(l.Pins, want) {
		t.Errorf("pins = %+v", l.Pins)
	}
	if !reflect.DeepEqual(l.Empty, []string{"annotationProcessor", "testAnnotationProcessor"}) {
		t.Errorf("empty = %v", l.Empty)
	}
}

func TestBuildLockfilesHaveNoCheckedConfiguration(t *testing.T) {
	for _, name := range []string{BuildscriptLockfileName, SettingsLockfileName} {
		l := read(t, name)
		if len(l.Pins) != 1 || l.Pins[0].Module != "com.example:plug" || l.Empty != nil {
			t.Errorf("%s = %+v", name, l)
		}
		if l.CheckedPin(l.Pins[0]) || l.Checked("runtimeClasspath") {
			t.Errorf("%s has a checked configuration", name)
		}
	}
}

func TestChecked(t *testing.T) {
	l := Lockfile{}
	for configuration, want := range map[string]bool{
		"compileClasspath": true, "runtimeClasspath": true,
		"testCompileClasspath": true, "releaseRuntimeClasspath": true,
		"annotationProcessor": false, "classpath": false, "runtimeClasspathCopy": false,
	} {
		if got := l.Checked(configuration); got != want {
			t.Errorf("Checked(%q) = %v", configuration, got)
		}
	}
}

func TestParseRefusesALineItCannotRead(t *testing.T) {
	for _, line := range []string{
		"com.example:lib:1.0.0",
		"com.example:lib=compileClasspath",
		"com.example:lib:1.0.0:jar=compileClasspath",
		"com.example::1.0.0=compileClasspath",
		"com.example:lib:1.0.0=",
		"com.example:lib:1.0.0=compileClasspath,",
		"empty=a,,b",
		"=======",
		"<<<<<<< HEAD",
		"# note\rcom.example:lib:1.0.0=compileClasspath",
		"com.example:lib:1.0.0=compileClasspath,\rcom.example:extra:1.0.0=runtimeClasspath",
	} {
		_, err := Parse(LockfileName, []byte("# header\n"+line+"\n"))
		if err == nil || !strings.Contains(err.Error(), "line 2") {
			t.Errorf("%q: err = %v", line, err)
		}
	}
}

func TestParseReadsCRLFLineEndings(t *testing.T) {
	l, err := Parse(LockfileName, []byte("# header\r\ncom.example:lib:1.0.0=runtimeClasspath\r\nempty=kapt\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Pin{{Module: "com.example:lib", Version: "1.0.0", Line: 2, Configurations: []string{"runtimeClasspath"}}}
	if !reflect.DeepEqual(l.Pins, want) || !reflect.DeepEqual(l.Empty, []string{"kapt"}) {
		t.Errorf("lockfile = %+v", l)
	}
}

func TestUnlockedIsEveryCheckedConfigurationHeadNamesNowhere(t *testing.T) {
	base := Lockfile{
		Pins:  []Pin{{Configurations: []string{"runtimeClasspath", "compileClasspath"}}, {Configurations: []string{"runtimeClasspath", "kapt"}}},
		Empty: []string{"testCompileClasspath"},
	}
	if got, want := base.Unlocked(Lockfile{}), []string{"compileClasspath", "runtimeClasspath", "testCompileClasspath"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Unlocked = %v, want %v", got, want)
	}
	head := Lockfile{
		Pins:  []Pin{{Configurations: []string{"testCompileClasspath", "compileClasspath"}}},
		Empty: []string{"runtimeClasspath"},
	}
	if got := base.Unlocked(head); got != nil {
		t.Errorf("Unlocked = %v, want none", got)
	}
}

func TestLocksNeedsACheckedConfiguration(t *testing.T) {
	for content, want := range map[string]bool{
		"":                                     false,
		"empty=\n":                             false,
		"empty=annotationProcessor\n":          false,
		"com.example:lib:1.0.0=kapt\nempty=\n": false,
		"empty=annotationProcessor,testCompileClasspath\n": true,
		"com.example:lib:1.0.0=kapt,runtimeClasspath\n":    true,
	} {
		l, err := Parse(LockfileName, []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		if got := l.Locks(); got != want {
			t.Errorf("Locks(%q) = %v", content, got)
		}
	}
	l, err := Parse(BuildscriptLockfileName, []byte("empty=runtimeClasspath\n"))
	if err != nil || l.Locks() {
		t.Errorf("a buildscript lockfile locks a checked configuration (err %v)", err)
	}
}
