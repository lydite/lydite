// Package gradle reads the dependency lockfiles Gradle writes:
// `gradle.lockfile`, `buildscript-gradle.lockfile` and
// `settings-gradle.lockfile`.
package gradle

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// The file names Gradle gives its dependency lockfiles.
const (
	LockfileName            = "gradle.lockfile"
	BuildscriptLockfileName = "buildscript-gradle.lockfile"
	SettingsLockfileName    = "settings-gradle.lockfile"
)

// IsLockfile reports whether p is, by its base name, one of the lockfiles.
func IsLockfile(p string) bool {
	switch path.Base(p) {
	case LockfileName, BuildscriptLockfileName, SettingsLockfileName:
		return true
	}
	return false
}

// Pin is one locked module version.
type Pin struct {
	// Module is `group:artifact`.
	Module string
	// Version is the version as Gradle spells it, which need not be semver.
	Version string
	// Configurations is every configuration the pin is locked in.
	Configurations []string
	// Line is the pin's 1-based line in the lockfile.
	Line int
}

// Lockfile is one parsed lockfile.
type Lockfile struct {
	Pins []Pin
	// Empty is every locked configuration that resolves no module.
	Empty []string
	// build marks the buildscript and settings lockfiles, whose
	// configurations resolve the build's own classpath.
	build bool
}

// Parse reads a lockfile's content. name is its path, whose base name says
// which of the three lockfiles it is.
//
// A line that is not a comment, blank, `empty=` or a
// `group:artifact:version=configurations` pin is an error: a pin skipped in
// silence reads as a dependency the change did not add.
func Parse(name string, content []byte) (Lockfile, error) {
	base := path.Base(name)
	l := Lockfile{build: base == BuildscriptLockfileName || base == SettingsLockfileName}
	for i, line := range strings.Split(string(content), "\n") {
		// Java's line readers end a line at a bare \r, so what follows one is a
		// line of Gradle's own, even after a `#`.
		line = strings.TrimSuffix(line, "\r")
		if strings.Contains(line, "\r") {
			return Lockfile{}, fmt.Errorf("line %d holds a carriage return that does not end it", i+1)
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if ok && key == "empty" {
			if value != "" {
				configurations, ok := list(value)
				if !ok {
					return Lockfile{}, fmt.Errorf("line %d names an empty configuration", i+1)
				}
				l.Empty = append(l.Empty, configurations...)
			}
			continue
		}
		coordinates := strings.Split(key, ":")
		configurations, named := list(value)
		if !ok || !named || len(coordinates) != 3 || slices.Contains(coordinates, "") {
			return Lockfile{}, fmt.Errorf("line %d is not a group:artifact:version=configurations pin", i+1)
		}
		l.Pins = append(l.Pins, Pin{
			Module:         coordinates[0] + ":" + coordinates[1],
			Version:        coordinates[2],
			Configurations: configurations,
			Line:           i + 1,
		})
	}
	return l, nil
}

// list splits a comma-separated configuration list, and is false when an entry
// is empty.
func list(value string) ([]string, bool) {
	names := strings.Split(value, ",")
	return names, !slices.Contains(names, "")
}

// Checked reports whether the advisory check and the licence gate read a
// configuration of this lockfile: the compile and runtime classpaths of a source set, and nothing in
// the buildscript or settings lockfile.
func (l Lockfile) Checked(configuration string) bool {
	if l.build {
		return false
	}
	switch configuration {
	case "compileClasspath", "runtimeClasspath":
		return true
	}
	return strings.HasSuffix(configuration, "CompileClasspath") || strings.HasSuffix(configuration, "RuntimeClasspath")
}

// CheckedPin reports whether the pin is in any checked configuration.
func (l Lockfile) CheckedPin(p Pin) bool {
	return slices.ContainsFunc(p.Configurations, l.Checked)
}

// Locks reports whether the lockfile names any checked configuration, in a pin
// or in `empty=`. One that names none says nothing about what the module's
// classpaths resolve.
func (l Lockfile) Locks() bool {
	return slices.ContainsFunc(l.configurations(), l.Checked)
}

// Unlocked is every checked configuration l names, in a pin or in `empty=`, that
// head names nowhere, sorted. Gradle resolves a configuration with no lock state
// freely and reports nothing.
func (l Lockfile) Unlocked(head Lockfile) []string {
	named := map[string]bool{}
	for _, c := range head.configurations() {
		named[c] = true
	}
	var out []string
	for _, c := range l.configurations() {
		if l.Checked(c) && !named[c] {
			out = append(out, c)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// configurations is every configuration the lockfile names, repeats included.
func (l Lockfile) configurations() []string {
	out := slices.Clone(l.Empty)
	for _, p := range l.Pins {
		out = append(out, p.Configurations...)
	}
	return out
}
