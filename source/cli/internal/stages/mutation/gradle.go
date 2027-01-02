package mutationstages

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"lydite/lydite/internal/executil"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/junit"
	"lydite/lydite/internal/mutation"
	"lydite/lydite/internal/runner"
)

// localProperties is where an Android project names the machine's SDK, which
// git ignores and the build cannot run without.
const localProperties = "local.properties"

var (
	// jvmFailure is what a JVM, Gradle or the Kotlin compiler prints when a
	// process could not start or could not have the memory it asked for.
	jvmFailure = regexp.MustCompile(`Error occurred during initialization of VM|Could not create the Java Virtual Machine|` +
		`insufficient memory for the Java Runtime Environment|java\.lang\.OutOfMemoryError|Not enough memory to run compilation|` +
		`Unable to start the daemon process|daemon disappeared unexpectedly`)
	// kotlinError is a diagnostic of the Kotlin compiler that the source
	// caused: one naming a source location, or -Werror refusing a warning. An
	// `e: ` line with neither also reports a full disk or a compiler crash.
	kotlinError = regexp.MustCompile(`(?m)^e: (?:(?:file://)?(?:/|[A-Za-z]:[\\/])[^\n]*?\.kts?:.*|warnings found and -Werror specified.*)`)
	// executorExit is a test JVM that ended itself, as exitProcess does. A
	// status from 129 to 159 is a signal's, which the code under test does not
	// send, and any other is the code's own: exitProcess(-1) ends with 255.
	executorExit = regexp.MustCompile(`Process 'Gradle Test Executor \d+' finished with non-zero exit value (?:\d\d?|1[01]\d|12[0-8]|1[6-9]\d|2\d\d)\b`)
	// wentWrong is the first line Gradle gives as the cause of a failed build.
	wentWrong = regexp.MustCompile(`\* What went wrong:\n(.+)`)
	// jvmVersion is a line of `gradlew --version` naming a JVM the build uses.
	jvmVersion = regexp.MustCompile(`(?m)^(?:Launcher |Daemon )?JVM:.*$`)
)

// gradleInconclusive answers why a failed Gradle command says nothing about the
// mutant, or nil where the mutant is what failed it.
//
// Gradle exits 1 for a failed test, a compiler error, a JVM that would not
// start and a dependency it could not fetch alike, so the failure has to be
// shown to be the mutant's: by a failed test in a suite's reports or a test JVM
// that exited, and by a compiler diagnostic in a build's output.
func gradleInconclusive(dir string, inv runner.Invocation, res executil.Result) error {
	suite := len(inv.JUnitReports) > 0
	if suite {
		reports, err := runner.MatchReports(dir, inv.JUnitReports)
		if err != nil {
			return fmt.Errorf("finding the test reports: %s", gitdiff.Reportable(err.Error()))
		}
		counts, err := junit.ReadFiles(dir, reports)
		if err != nil {
			return fmt.Errorf("reading the test reports: %s", gitdiff.Reportable(err.Error()))
		}
		if counts.Failed > 0 {
			return nil
		}
	}
	if said := jvmFailure.FindString(res.Output); said != "" {
		return fmt.Errorf("a JVM could not run: %s", said)
	}
	if suite && executorExit.MatchString(res.Output) || !suite && kotlinError.MatchString(res.Output) {
		return nil
	}
	why := fmt.Sprint(res.Err)
	if m := wentWrong.FindStringSubmatch(res.Output); m != nil {
		why = m[1]
	}
	if suite {
		return fmt.Errorf("gradle failed with no failed test: %s", gitdiff.Reportable(why))
	}
	return fmt.Errorf("gradle failed with no compiler error: %s", gitdiff.Reportable(why))
}

// warmGradle builds the unmutated tree in a fresh worker at dir, under one of
// the run's slots.
//
// A worker holds no build output, so its first build compiles everything. Left
// to a mutant, that build runs under a budget derived from a suite whose tree
// was already built, and one that outruns it is recorded as a mutant that does
// not compile. Only the run's own context bounds this one.
func warmGradle(ctx context.Context, dir string, env []string, build runner.Invocation, slots *mutation.Slots, log io.Writer) error {
	var res executil.Result
	if !slots.Run(ctx, func() { res = build.Run(ctx, dir, env, log) }) {
		return ctx.Err()
	}
	if res.Ok() {
		return nil
	}
	err := gradleInconclusive(dir, build, res)
	if err == nil {
		err = errors.New(gitdiff.Reportable(kotlinError.FindString(res.Output)))
	}
	return fmt.Errorf("building the unmutated source: %w", err)
}

// gradleVersionTimeout bounds asking the wrapper which JVM it runs.
const gradleVersionTimeout = time.Minute

// gradleMachine is what a Gradle component's verdicts depend on that is the
// machine's rather than the tree's: the JVMs the wrapper runs the build on, and
// local.properties, as a digest because a repository may keep a key there.
//
// The wrapper is asked, because JAVA_HOME, PATH and org.gradle.java.home each
// choose the JDK, and one upgraded in place keeps its path. A JDK that only a
// build script's toolchain selects is not seen.
func gradleMachine(ctx context.Context, dir string, env []string, inv runner.Invocation) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gradleVersionTimeout)
	defer cancel()
	// Ahead of the component's own arguments, since one of them can name the JDK.
	args := append([]string{"--version"}, inv.Args...)
	res := executil.RunOutputBounded(ctx, dir, env, io.Discard, 0, inv.Name, args...)
	jvms := jvmVersion.FindAllString(res.Output, -1)
	if !res.Ok() || len(jvms) == 0 {
		return "", fmt.Errorf("the Gradle wrapper named no JVM: %v", res.Err)
	}
	local, err := os.ReadFile(filepath.Join(dir, localProperties)) // #nosec G304 -- a fixed name in a declared component's directory
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return fmt.Sprintf("%s\n%x", strings.Join(jvms, "\n"), sha256.Sum256(local)), nil
}
