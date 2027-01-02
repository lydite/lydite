package kotlin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"lydite/lydite/internal/config"
	"lydite/lydite/internal/licence"
	"lydite/lydite/internal/maven"
)

// fakeMaven answers every POM request by `artifact-version`: a licence name, ""
// for a POM that names none, and "failed" for an answer that is no answer. One
// it does not hold is a 404.
type fakeMaven struct {
	licences map[string]string
	asked    []string
}

func (f *fakeMaven) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(r.URL.Path, "/")
	name := strings.TrimSuffix(parts[len(parts)-1], ".pom")
	f.asked = append(f.asked, name)
	l, ok := f.licences[name]
	switch {
	case !ok:
		http.NotFound(w, r)
	case l == "failed":
		w.WriteHeader(http.StatusForbidden)
	case l == "":
		_, _ = fmt.Fprint(w, "<project/>")
	default:
		_, _ = fmt.Fprintf(w, "<project><licenses><license><name>%s</name></license></licenses></project>", l)
	}
}

func (f *fakeMaven) session(t *testing.T) *LicenceSession {
	t.Helper()
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	return NewLicenceSession(maven.New(server.URL, server.URL))
}

// poms is what every test's repositories publish.
func poms() map[string]string {
	return map[string]string{
		"mit-1": "MIT", "mit-2": "MIT", "gpl-1": "GPL-3.0-only", "gpl-2": "GPL-3.0-only",
		"none-1": "", "none-2": "", "odd-1": "Our &#x202e; Terms", "down-1": "failed", "down-2": "GPL-3.0-only",
		"down-3": "MIT", "turned-1": "MIT", "turned-2": "GPL-3.0-only", "test-1": "GPL-3.0-only",
	}
}

// pins is a lockfile pinning each `artifact:version` in the runtime classpath.
func pins(coordinates ...string) string {
	out := "# header\n"
	for _, c := range coordinates {
		out += "g:" + c + "=runtimeClasspath\n"
	}
	return out + "empty=\n"
}

// noDiffBase is the base of a run that was given none.
func noDiffBase(func(string) (licence.Set, error)) licence.Base { return licence.NoDiffBase() }

// baseAt reads the merge-base from dir as the scan does.
func baseAt(dir string) func(func(string) (licence.Set, error)) licence.Base {
	return func(read func(string) (licence.Set, error)) licence.Base {
		set, err := read(dir)
		if err != nil {
			return licence.UnmeasuredBase("reading the base tree's dependencies: " + err.Error())
		}
		return licence.MeasuredBase(set)
	}
}

func mitPolicy() licence.Policy { return licence.NewPolicy([]string{"MIT"}) }

func pairsOf(c licence.Comparison) []string {
	var out []string
	for _, d := range c.Pairs {
		out = append(out, d.Package+" "+d.Version+" "+d.Licence)
	}
	return out
}

// Every verdict, and for each everything it must say it did not decide.
func TestTheKotlinLicenceVerdict(t *testing.T) {
	for name, tc := range map[string]struct {
		// head and base are the lockfile at each end, and base "none" a run with
		// no diff base. extra is added to the head.
		head, base string
		extra      map[string]string
		verdict    licence.Verdict
		pairs      []string
		// reasons is what Reason names, and empty when it is.
		reasons []string
	}{
		"a disallowed licence is introduced": {
			head: pins("mit:1", "gpl:1"), base: pins("mit:1"),
			verdict: licence.VerdictFail, pairs: []string{"g:gpl 1 GPL-3.0-only"},
		},
		"a bump to a disallowed licence introduces it": {
			head: pins("turned:2"), base: pins("turned:1"),
			verdict: licence.VerdictFail, pairs: []string{"g:turned 2 GPL-3.0-only"},
		},
		"an unreadable licence is introduced": {
			head: pins("none:1"), base: pins(),
			verdict: licence.VerdictFail, pairs: []string{"g:none 1 unknown"},
		},
		"a POM on neither repository is unreadable": {
			head: pins("absent:1"), base: pins(),
			verdict: licence.VerdictFail, pairs: []string{"g:absent 1 unknown"},
		},
		"an unrecognised licence is unreadable": {
			head: pins("odd:1"), base: pins(),
			verdict: licence.VerdictFail, pairs: []string{"g:odd 1 unknown"},
		},
		"a refused coordinate is unreadable": {
			head: pins("mit:[1,2)"), base: pins(),
			verdict: licence.VerdictFail, pairs: []string{"g:mit [1,2) unknown"},
		},
		"a coordinate holding an escape sequence is quoted": {
			head: pins("mit:\x1b[31m"), base: pins(),
			verdict: licence.VerdictFail, pairs: []string{`g:mit "\x1b[31m" unknown`},
		},
		"a test classpath is checked and a build tool is not": {
			head:    "g:test:1=testRuntimeClasspath\ng:gpl:1=kotlinCompilerClasspath\n",
			base:    pins(),
			verdict: licence.VerdictFail, pairs: []string{"g:test 1 GPL-3.0-only"},
		},
		"a buildscript lockfile is not checked": {
			head: pins("mit:1"), base: pins(),
			extra:   map[string]string{"buildscript-gradle.lockfile": "g:gpl:1=classpath\n", "settings-gradle.lockfile": "g:gpl:1=classpath\n"},
			verdict: licence.VerdictPass,
		},
		"a failing gate names everything it did not decide": {
			head: pins("gpl:1", "down:1", "none:2"), base: pins("none:1"),
			extra:   map[string]string{"lib/build.gradle": ""},
			verdict: licence.VerdictFail, pairs: []string{"g:gpl 1 GPL-3.0-only"},
			reasons: []string{"lib", "could not be fetched — g:down 1", "as at the merge-base — g:none 2"},
		},
		"a licence could not be fetched": {
			head: pins("mit:1", "down:1"), base: pins("mit:1"),
			verdict: licence.VerdictUnmeasured, reasons: []string{"could not be fetched — g:down 1", "403"},
		},
		"an unreadable licence stays unreadable over a bump": {
			head: pins("none:2"), base: pins("none:1"),
			verdict: licence.VerdictUnmeasured, pairs: []string{"g:none 2 unknown"}, reasons: []string{"g:none 2"},
		},
		"a module has no lock state": {
			head: pins("mit:1"), base: pins("mit:1"), extra: map[string]string{"lib/build.gradle": ""},
			verdict: licence.VerdictUnmeasured, reasons: []string{"gradle.lockfile", "lib"},
		},
		"no module has lock state": {
			extra: map[string]string{"build.gradle": ""}, base: pins("mit:1"),
			verdict: licence.VerdictUnmeasured, reasons: []string{"gradle.lockfile"},
		},
		"the base lockfile cannot be read": {
			head: pins("mit:1"), base: "<<<<<<< HEAD\n",
			verdict: licence.VerdictUnmeasured, reasons: []string{"reading the base tree's dependencies: gradle.lockfile: line 1"},
		},
		"a base fetch failed for a disallowed dependency": {
			head: pins("down:2"), base: pins("down:1"),
			verdict: licence.VerdictUnmeasured, pairs: []string{"g:down 2 GPL-3.0-only"},
			reasons: []string{"at the merge-base — g:down 1"},
		},
		"no diff base and a failed fetch": {
			head: pins("gpl:1", "down:1"), base: "none",
			verdict: licence.VerdictUnmeasured, pairs: []string{"g:gpl 1 GPL-3.0-only"}, reasons: []string{"g:down 1"},
		},
		"no diff base": {
			head: pins("mit:1", "gpl:1", "none:1"), base: "none",
			verdict: licence.VerdictContext, pairs: []string{"g:gpl 1 GPL-3.0-only", "g:none 1 unknown"},
		},
		"a base fetch failed for an allowed dependency": {
			head: pins("down:3"), base: pins("down:1"),
			verdict: licence.VerdictPass,
		},
		"a disallowed licence was there already": {
			head: pins("gpl:2"), base: pins("gpl:1"),
			verdict: licence.VerdictPass,
		},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{}
			for name, content := range tc.extra {
				files[name] = content
			}
			if tc.head != "" {
				files["gradle.lockfile"] = tc.head
			}
			base := noDiffBase
			if tc.base != "none" {
				base = baseAt(tree(t, map[string]string{"gradle.lockfile": tc.base}))
			}
			f := &fakeMaven{licences: poms()}
			c, found, err := f.session(t).LicenceCheck(t.Context(), tree(t, files), nil, mitPolicy(), base)
			if err != nil {
				t.Fatal(err)
			}
			if c.Verdict != tc.verdict || !reflect.DeepEqual(pairsOf(c), tc.pairs) {
				t.Errorf("verdict = %q over %q, want %q over %q", c.Verdict, pairsOf(c), tc.verdict, tc.pairs)
			}
			if (c.Reason == "") != (len(tc.reasons) == 0) {
				t.Errorf("reason = %q, want it to name %q", c.Reason, tc.reasons)
			}
			for _, want := range tc.reasons {
				if !strings.Contains(c.Reason, want) {
					t.Errorf("reason = %q, want %q in it", c.Reason, want)
				}
			}
			if wantFindings := tc.verdict == licence.VerdictFail; (len(found) > 0) != wantFindings {
				t.Errorf("findings = %+v under %q", found, c.Verdict)
			}
			if strings.ContainsAny(c.Reason+strings.Join(c.Notes, "")+strings.Join(pairsOf(c), "")+fmt.Sprint(found), "\x1b\u202e") {
				t.Errorf("a control character reaches the report: %q %q", c.Reason, c.Notes)
			}
		})
	}
}

// The merge-base checkout holds a submodule's directory and none of its files.
func TestALicencePinnedOnlyInANestedRepositoryIsNotIntroduced(t *testing.T) {
	for name, tc := range map[string]struct {
		outer   string
		verdict licence.Verdict
	}{
		"only the nested repository pins it":     {outer: pins("mit:1"), verdict: licence.VerdictUnmeasured},
		"the component's own module pins it too": {outer: pins("gpl:2"), verdict: licence.VerdictFail},
	} {
		t.Run(name, func(t *testing.T) {
			head := tree(t, map[string]string{"gradle.lockfile": tc.outer, "libs/core/app/gradle.lockfile": pins("gpl:1")})
			gitInit(t, filepath.Join(head, "libs", "core"))
			base := tree(t, map[string]string{"gradle.lockfile": pins("mit:1")})
			if err := os.MkdirAll(filepath.Join(base, "libs", "core"), 0o750); err != nil {
				t.Fatal(err)
			}
			f := &fakeMaven{licences: poms()}
			c, found, err := f.session(t).LicenceCheck(t.Context(), head, nil, mitPolicy(), baseAt(base))
			if err != nil || c.Verdict != tc.verdict || len(c.Pairs) != 1 {
				t.Fatalf("comparison = %+v, %v, want %q over one pair", c, err, tc.verdict)
			}
			if tc.verdict == licence.VerdictFail {
				if c.Reason != "" || len(found) != 2 {
					t.Errorf("reason = %q, findings = %+v, want one in each lockfile", c.Reason, found)
				}
				return
			}
			if want := "a nested repository's lockfiles are not in the merge-base checkout — g:gpl 1: GPL-3.0-only"; c.Reason != want {
				t.Errorf("reason = %q, want %q", c.Reason, want)
			}
			if len(found) != 0 {
				t.Errorf("findings = %+v, want none", found)
			}
		})
	}
}

// A base version is asked for only where the head has a pair it could
// grandfather.
func TestAnAllowedDependencysBaseVersionIsNotAskedFor(t *testing.T) {
	f := &fakeMaven{licences: poms()}
	base := baseAt(tree(t, map[string]string{"gradle.lockfile": pins("mit:1", "gpl:1")}))
	head := tree(t, map[string]string{"gradle.lockfile": pins("mit:2", "gpl:2")})
	if _, _, err := f.session(t).LicenceCheck(t.Context(), head, nil, mitPolicy(), base); err != nil {
		t.Fatal(err)
	}
	if want := []string{"mit-2", "gpl-2", "gpl-1"}; !slices.Equal(f.asked, want) {
		t.Errorf("asked for %q, want %q", f.asked, want)
	}
}

func TestAnIntroducedLicenceIsAFindingInEachLockfilePinningIt(t *testing.T) {
	f := &fakeMaven{licences: poms()}
	head := tree(t, map[string]string{
		"a/gradle.lockfile": pins("gpl:1", "gpl:2"),
		"b/gradle.lockfile": pins("mit:1", "gpl:2", "odd:1"),
	})
	c, found, err := f.session(t).LicenceCheck(t.Context(), head, nil, mitPolicy(), baseAt(tree(t, nil)))
	if err != nil || c.Verdict != licence.VerdictFail {
		t.Fatalf("comparison = %+v, %v", c, err)
	}
	var got []string
	for _, f := range found {
		if f.Gate != licence.Gate || f.Severity != "licence" {
			t.Errorf("finding = %+v", f)
		}
		got = append(got, fmt.Sprintf("%s:%d %s %q", f.Path, f.Line, f.Rule, f.Site))
	}
	want := []string{
		`a/gradle.lockfile:2 GPL-3.0-only "licence\x1fg:gpl GPL-3.0-only"`,
		`b/gradle.lockfile:3 GPL-3.0-only "licence\x1fg:gpl GPL-3.0-only"`,
		`b/gradle.lockfile:4 unknown "licence\x1fg:odd unknown"`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("findings = %q, want %q", got, want)
	}
	if odd := found[2]; !strings.Contains(odd.Message, "could not be read: ") || strings.Contains(odd.Message, "\u202e") ||
		!strings.Contains(odd.Fix, "kotlin.licences.declared") {
		t.Errorf("finding = %+v, want the reason escaped and the key that answers it", odd)
	}
	if got, want := found[0].Message, "g:gpl 1 is GPL-3.0-only, which the licence policy does not allow"; got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
}

// An entry speaks only for a licence that cannot be read, and the allow-list
// still judges what it says.
func TestADeclaredLicence(t *testing.T) {
	entry := func(pkg, id, reason string) config.DeclaredLicence {
		return config.DeclaredLicence{Package: pkg, Licence: id, Reason: reason}
	}
	for name, tc := range map[string]struct {
		head     string
		declared []config.DeclaredLicence
		verdict  licence.Verdict
		notes    []string
	}{
		"allowed, for every version": {
			head: pins("none:1", "none:2"), declared: []config.DeclaredLicence{entry("g:none", "MIT", "it says so")},
			verdict: licence.VerdictPass,
			notes:   []string{"kotlin.licences.declared entry MIT for g:none was used: it says so"},
		},
		"disallowed": {
			head: pins("none:1"), declared: []config.DeclaredLicence{entry("g:none", "GPL-3.0-only", "r")},
			verdict: licence.VerdictFail,
			notes:   []string{"kotlin.licences.declared entry GPL-3.0-only for g:none was used: r"},
		},
		"over a licence that was read": {
			head: pins("gpl:1"), declared: []config.DeclaredLicence{entry("g:gpl", "MIT", "r")},
			verdict: licence.VerdictFail,
			notes:   []string{"kotlin.licences.declared entry MIT for g:gpl was not used"},
		},
		"over a fetch that failed": {
			head: pins("down:1"), declared: []config.DeclaredLicence{entry("g:down", "MIT", "r")},
			verdict: licence.VerdictUnmeasured,
			notes:   []string{"kotlin.licences.declared entry MIT for g:down was not used"},
		},
		"for a package nothing pins": {
			head: pins("mit:1"), declared: []config.DeclaredLicence{entry("g:other", "MIT", "r")},
			verdict: licence.VerdictPass,
			notes:   []string{"kotlin.licences.declared entry MIT for g:other was not used"},
		},
		"twice, where the first decides": {
			head: pins("none:1"), declared: []config.DeclaredLicence{entry("g:none", "GPL-3.0-only", "first"), entry("g:none", "MIT", "second")},
			verdict: licence.VerdictFail,
			notes: []string{
				"kotlin.licences.declared entry GPL-3.0-only for g:none was used: first",
				"kotlin.licences.declared entry MIT for g:none was not used",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeMaven{licences: poms()}
			c, _, err := f.session(t).LicenceCheck(t.Context(), tree(t, map[string]string{"gradle.lockfile": tc.head}),
				tc.declared, mitPolicy(), baseAt(tree(t, nil)))
			if err != nil {
				t.Fatal(err)
			}
			if c.Verdict != tc.verdict {
				t.Errorf("verdict = %q (%s), want %q", c.Verdict, c.Reason, tc.verdict)
			}
			var notes []string
			for _, n := range c.Notes {
				if strings.HasPrefix(n, "kotlin.licences.declared") {
					notes = append(notes, n)
				}
			}
			if !slices.Equal(notes, tc.notes) {
				t.Errorf("notes = %q, want %q", notes, tc.notes)
			}
		})
	}
}

func TestWithoutAPolicyNoLicenceIsAskedFor(t *testing.T) {
	f := &fakeMaven{}
	base := func(func(string) (licence.Set, error)) licence.Base {
		t.Error("the merge-base was read")
		return licence.NoDiffBase()
	}
	c, found, err := f.session(t).LicenceCheck(t.Context(), tree(t, map[string]string{"gradle.lockfile": pins("gpl:1")}), nil, licence.NewPolicy(nil), base)
	if err != nil || found != nil || !reflect.DeepEqual(c, licence.Comparison{}) {
		t.Errorf("comparison = %+v, %+v, %v, want not configured", c, found, err)
	}
	if len(f.asked) != 0 {
		t.Errorf("asked for %q, want nothing sent", f.asked)
	}
}

// The note says what left the machine, so it is absent when nothing did and
// stays for a second component whose answers the first already had.
func TestTheLicenceNoteSaysWhenNamesWereSent(t *testing.T) {
	check := func(s *LicenceSession, lock string) bool {
		t.Helper()
		c, _, err := s.LicenceCheck(t.Context(), tree(t, map[string]string{"gradle.lockfile": lock}), nil, mitPolicy(), noDiffBase)
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(c.Notes, licenceSentNote)
	}
	f := &fakeMaven{licences: poms()}
	s := f.session(t)
	for range 2 {
		if !check(s, pins("mit:1")) {
			t.Error("a check whose dependencies were sent does not say so")
		}
	}
	if len(f.asked) != 1 {
		t.Errorf("asked for %q, want one request for both", f.asked)
	}
	if check(s, pins("mit:[1,2)")) {
		t.Error("a check that sent nothing says it did")
	}
}

func TestAnUnreadableLockfileIsTheLicenceChecksError(t *testing.T) {
	f := &fakeMaven{}
	_, _, err := f.session(t).LicenceCheck(t.Context(), tree(t, map[string]string{"gradle.lockfile": "nonsense\n"}), nil, mitPolicy(), noDiffBase)
	if err == nil || !strings.Contains(err.Error(), "gradle.lockfile: line 1") {
		t.Errorf("err = %v, want it to name the line", err)
	}
}

func TestNoCommentedLicenceMakesNoNote(t *testing.T) {
	at := coordinate{"g:a", "1"}
	if note := commentNote([]coordinate{at}, map[coordinate]stated{at: {}}); note != "" {
		t.Errorf("commentNote = %q, want none", note)
	}
}

func TestOnlyAnUnreadableLicenceIsNotedAsOne(t *testing.T) {
	f := &fakeMaven{licences: poms()}
	c, _, err := f.session(t).LicenceCheck(t.Context(), tree(t, map[string]string{"gradle.lockfile": pins("mit:1", "none:1")}), nil, mitPolicy(), noDiffBase)
	if err != nil {
		t.Fatal(err)
	}
	var noted []string
	for _, n := range c.Notes {
		if about, ok := strings.CutPrefix(n, "unreadable licence: "); ok {
			noted = append(noted, about)
		}
	}
	if len(noted) != 1 || !strings.HasPrefix(noted[0], "g:none 1") {
		t.Errorf("noted unreadable = %q, want g:none 1 alone", noted)
	}
}
