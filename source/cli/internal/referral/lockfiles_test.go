package referral

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lydite/lydite/internal/gitdiff"
)

// Each change is covered by an exemption over every path, so what refers it is
// the lock comparison alone.
func TestAChangeThatLosesAGradleLockIsReferred(t *testing.T) {
	const (
		app      = "app/gradle.lockfile"
		build    = "buildscript-gradle.lockfile"
		settings = "settings-gradle.lockfile"
		locked   = "# header\ng:a:1.0.0=compileClasspath,runtimeClasspath\ng:b:1.0.0=runtimeClasspath\nempty=annotationProcessor,testRuntimeClasspath\n"
		plugin   = "g:p:1.0.0=classpath\nempty=\n"
	)
	type repo struct {
		dir   string
		git   func(...string) string
		write func(name, src string)
	}
	rewrite := func(name, src string) func(*testing.T, repo) {
		return func(_ *testing.T, r repo) { r.write(name, src) }
	}
	remove := func(name string) func(*testing.T, repo) {
		return func(_ *testing.T, r repo) { r.git("rm", "-q", name) }
	}
	move := func(from, to string) func(*testing.T, repo) {
		return func(t *testing.T, r repo) {
			if err := os.MkdirAll(filepath.Join(r.dir, filepath.Dir(to)), 0o750); err != nil {
				t.Fatal(err)
			}
			r.git("mv", from, to)
		}
	}
	// The target reads as a comment, so its text alone would parse as a lockfile.
	link := func(name string) func(*testing.T, repo) {
		return func(t *testing.T, r repo) {
			p := filepath.Join(r.dir, name)
			if err := os.RemoveAll(p); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("#target", p); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, c := range map[string]struct {
		file, base string
		// linked makes the file a symlink at the base.
		linked bool
		change func(*testing.T, repo)
		// want is in the evidence, and empty for a change that is not referred.
		want string
	}{
		"lockfile deleted":                 {file: app, base: locked, change: remove(app), want: "deleted"},
		"buildscript lockfile deleted":     {file: build, base: plugin, change: remove(build), want: "deleted"},
		"settings lockfile deleted":        {file: settings, base: plugin, change: remove(settings), want: "deleted"},
		"lockfile renamed away":            {file: app, base: locked, change: move(app, "app/old.txt"), want: "renamed to app/old.txt"},
		"lockfile moved to another module": {file: app, base: locked, change: move(app, "lib/gradle.lockfile"), want: "renamed to lib/gradle.lockfile"},
		"buildscript lockfile renamed":     {file: build, base: plugin, change: move(build, "old.txt"), want: "renamed to old.txt"},
		"settings lockfile renamed":        {file: settings, base: plugin, change: move(settings, "old.txt"), want: "renamed to old.txt"},
		"lockfile becomes a symlink":       {file: app, base: locked, change: link(app), want: "another type"},
		"buildscript becomes a symlink":    {file: build, base: plugin, change: link(build), want: "another type"},
		"settings becomes a symlink":       {file: settings, base: plugin, change: link(settings), want: "another type"},
		"symlink becomes a lockfile": {file: app, linked: true, change: func(t *testing.T, r repo) {
			if err := os.Remove(filepath.Join(r.dir, app)); err != nil {
				t.Fatal(err)
			}
			r.write(app, locked)
		}, want: "another type"},
		"lockfile added as a symlink": {file: "README.md", base: "x\n", change: func(t *testing.T, r repo) {
			r.write("app/x", "")
			link(app)(t, r)
		}, want: "not a regular file"},
		"unreadable at the base":              {file: app, base: "what\n", change: rewrite(app, locked), want: "at the merge-base: line 1"},
		"unreadable at HEAD":                  {file: app, base: locked, change: rewrite(app, locked+"what\n"), want: "at HEAD: line 5"},
		"buildscript unreadable at HEAD":      {file: build, base: plugin, change: rewrite(build, "what\n"), want: "at HEAD: line 1"},
		"settings unreadable at HEAD":         {file: settings, base: plugin, change: rewrite(settings, "what\n"), want: "at HEAD: line 1"},
		"added unreadable":                    {file: "README.md", base: "x\n", change: rewrite(app, "what\n"), want: "at HEAD: line 1"},
		"pinned configuration dropped":        {file: app, base: locked, change: rewrite(app, "g:a:1.0.0=runtimeClasspath\ng:b:1.0.0=runtimeClasspath\nempty=testRuntimeClasspath\n"), want: "1 checked configuration(s) the merge-base locks: compileClasspath"},
		"empty configuration dropped":         {file: app, base: locked, change: rewrite(app, strings.Replace(locked, ",testRuntimeClasspath", "", 1)), want: "1 checked configuration(s) the merge-base locks: testRuntimeClasspath"},
		"emptied":                             {file: app, base: locked, change: rewrite(app, ""), want: "3 checked configuration(s) the merge-base locks: compileClasspath, runtimeClasspath, testRuntimeClasspath"},
		"configuration left in a comment":     {file: app, base: locked, change: rewrite(app, strings.Replace(locked, "empty=", "empty=\n#", 1)), want: "testRuntimeClasspath"},
		"version bump":                        {file: app, base: locked, change: rewrite(app, strings.Replace(locked, "g:a:1.0.0", "g:a:1.0.1", 1))},
		"pin added":                           {file: app, base: locked, change: rewrite(app, "g:0:1.0.0=runtimeClasspath\n"+locked)},
		"dependency removed":                  {file: app, base: locked, change: rewrite(app, strings.Replace(locked, "g:b:1.0.0=runtimeClasspath\n", "", 1))},
		"last dependency removed":             {file: app, base: locked, change: rewrite(app, "empty=annotationProcessor,compileClasspath,runtimeClasspath,testRuntimeClasspath\n")},
		"empty configuration gains a pin":     {file: app, base: locked, change: rewrite(app, strings.Replace(locked, "empty=annotationProcessor,testRuntimeClasspath", "g:c:1.0.0=testRuntimeClasspath\nempty=annotationProcessor", 1))},
		"unchecked configuration dropped":     {file: app, base: locked, change: rewrite(app, strings.Replace(locked, "annotationProcessor,", "", 1))},
		"buildscript configuration dropped":   {file: build, base: plugin, change: rewrite(build, "empty=\n")},
		"lockfile added":                      {file: "README.md", base: "x\n", change: rewrite(app, locked)},
		"file that is not a lockfile to lose": {file: "app/my-gradle.lockfile", base: locked, change: remove("app/my-gradle.lockfile")},
	} {
		t.Run(name, func(t *testing.T) {
			dir, git, write, commit := kotlinRepo(t)
			r := repo{dir, git, write}
			write(c.file, c.base)
			if c.linked {
				link(c.file)(t, r)
			}
			commit()
			base := git("rev-parse", "HEAD")
			c.change(t, r)
			commit()

			ch, err := Changes(context.Background(), dir, base)
			if err != nil {
				t.Fatal(err)
			}
			d := Decide(ch, File{Exemptions: []Exemption{{Name: "all", Reason: "r", Paths: []string{"**"}}}}, Evidence{})
			if c.want == "" {
				if d.Referred || len(d.Disqualifications) != 0 {
					t.Errorf("referred over %+v, want no referral", d.Disqualifications)
				}
				return
			}
			if !d.Referred || len(d.Disqualifications) != 1 {
				t.Fatalf("Referred = %v over %+v, want one disqualification", d.Referred, d.Disqualifications)
			}
			got, file := d.Disqualifications[0], c.file
			if file == "README.md" {
				file = app
			}
			if got.Kind != "dependency lock lost" || got.Path != file || !strings.Contains(got.Evidence, c.want) {
				t.Errorf("got %+v, want %q on %s", got, c.want, file)
			}
		})
	}
}

// A revision git cannot list may hold any lockfile, so it is an error and never
// a lockfile that lost nothing.
func TestALockfileAtARevisionThatCannotBeListedIsAnError(t *testing.T) {
	const lock = "gradle.lockfile"
	t.Run("either revision", func(t *testing.T) {
		dir, git, write, commit := kotlinRepo(t)
		write("docs/a.md", "")
		write(lock, "empty=runtimeClasspath\n")
		commit()
		base := git("rev-parse", "HEAD")
		write(lock, "g:a:1.0.0=runtimeClasspath\nempty=\n")
		commit()
		// The change leaves this tree alone, so a diff never reads it.
		id := git("rev-parse", "HEAD:docs")
		if err := os.Remove(filepath.Join(dir, ".git", "objects", id[:2], id[2:])); err != nil {
			t.Fatal(err)
		}
		if _, err := Changes(t.Context(), dir, base); err == nil || !strings.Contains(err.Error(), "git ls-tree "+base) {
			t.Errorf("err = %v, want the base's listing refused", err)
		}
	})
	t.Run("HEAD alone", func(t *testing.T) {
		dir, git, write, commit := kotlinRepo(t)
		write(lock, "empty=runtimeClasspath\n")
		commit()
		base := git("rev-parse", "HEAD")
		git("checkout", "-q", "--orphan", "unborn")
		_, err := compareLockfiles(t.Context(), dir, base, gitdiff.Paths{All: []string{lock}})
		if err == nil || !strings.Contains(err.Error(), "git ls-tree HEAD") {
			t.Errorf("err = %v, want HEAD's listing refused", err)
		}
	})
}

// The configurations and the new name of a lockfile are the author's to write.
func TestALostLocksEvidenceDrawsNoLineOfItsOwn(t *testing.T) {
	d := Disqualifications(Change{LostLocks: []LostLock{{Path: "gradle.lockfile", Reason: "renamed to a\nb"}}}, Disqualifiers{})
	if len(d) != 1 || strings.Contains(d[0].Evidence, "\n") {
		t.Errorf("disqualifications = %q, want evidence with no line break", d)
	}
}
