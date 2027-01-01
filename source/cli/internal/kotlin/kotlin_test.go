package kotlin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"lydite/lydite/internal/config"
	"lydite/lydite/internal/executil"
)

// fakeOSV answers as the OSV API does, one advisory id per page.
type fakeOSV struct {
	// vulns is the advisory ids against each "group:artifact version".
	vulns map[string][]string
	// records is each advisory's document, by id.
	records map[string]string
	// intercept answers a request itself when it returns true.
	intercept func(w http.ResponseWriter, r *http.Request) bool

	mu      sync.Mutex
	batches []int
	asked   []string
}

func (f *fakeOSV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.intercept != nil && f.intercept(w, r) {
		return
	}
	if id, ok := strings.CutPrefix(r.URL.Path, "/v1/vulns/"); ok && r.Method == http.MethodGet {
		f.asked = append(f.asked, id)
		record, ok := f.records[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, record)
		return
	}
	if r.URL.Path != "/v1/querybatch" || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	var in struct{ Queries []osvQuery }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.batches = append(f.batches, len(in.Queries))
	results := []map[string]any{}
	for _, q := range in.Queries {
		result := map[string]any{}
		ids := f.vulns[q.Package.Name+" "+q.Version]
		page, _ := strconv.Atoi(q.PageToken)
		if q.Package.Ecosystem == "Maven" && page < len(ids) {
			result["vulns"] = []map[string]string{{"id": ids[page]}}
			if page+1 < len(ids) {
				result["next_page_token"] = strconv.Itoa(page + 1)
			}
		}
		results = append(results, result)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
}

// run checks dir against the fake, with a client whose bounds tune may lower.
func run(t *testing.T, f *fakeOSV, dir string, ignore []config.IgnoredAdvisory, tune ...func(*client)) executil.Result {
	t.Helper()
	server := httptest.NewServer(f)
	defer server.Close()
	c := newClient(server.URL + "/")
	c.retryDelay = time.Millisecond
	for _, fn := range tune {
		fn(&c)
	}
	return check(t.Context(), NewSession(), c, dir, ignore)
}

func record(id, more string) string {
	return fmt.Sprintf(`{"id":%q,"summary":"Bad %s"%s}`, id, id, more)
}

func rules(r executil.Result) []string {
	var out []string
	for _, f := range r.Findings {
		out = append(out, fmt.Sprintf("%s:%d %s", f.Path, f.Line, f.Rule))
	}
	return out
}

func TestAnAdvisoryIsAFindingOnItsLockfileLine(t *testing.T) {
	f := &fakeOSV{
		vulns: map[string][]string{"com.example:lib 1.0": {"GHSA-1"}},
		records: map[string]string{"GHSA-1": record("GHSA-1", `,"aliases":["CVE-1"],"database_specific":{"severity":"HIGH"},"affected":[
			{"package":{"ecosystem":"Maven","name":"com.example:other"},"ranges":[{"type":"ECOSYSTEM","events":[{"introduced":"0"},{"fixed":"9.9"}]}]},
			{"package":{"ecosystem":"Maven","name":"com.example:lib"},"ranges":[
				{"type":"GIT","events":[{"fixed":"abcdef"}]},
				{"type":"ECOSYSTEM","events":[{"introduced":"0"},{"fixed":"1.1"}]},
				{"type":"ECOSYSTEM","events":[{"introduced":"2.0"},{"fixed":"2.1"}]}]}]`)},
	}
	dir := tree(t, map[string]string{"app/build.gradle": "", "app/gradle.lockfile": "# header\n" + locked})
	r := run(t, f, dir, nil)
	if r.Ok() || r.Crashed || r.Unmeasured != "" || r.Name != GateOSV || len(r.Findings) != 1 {
		t.Fatalf("result = %+v", r)
	}
	got := r.Findings[0]
	if got.Gate != "osv" || got.Path != "app/gradle.lockfile" || got.Line != 2 || got.Rule != "GHSA-1" || got.Severity != "HIGH" ||
		got.Site != "GHSA-1\x1fcom.example:lib 1.0" ||
		got.Message != "Bad GHSA-1 in com.example:lib 1.0 (fixed in 1.1, 2.1)" ||
		got.Fix != "Upgrade com.example:lib to a fixed version: 1.1 or 2.1." {
		t.Errorf("finding = %+v", got)
	}
	if !strings.Contains(r.Detail, "app/gradle.lockfile:2  GHSA-1  Bad GHSA-1") || !strings.Contains(r.Detail, "https://osv.dev/vulnerability/GHSA-1") {
		t.Errorf("detail = %q", r.Detail)
	}
	if !slices.Contains(r.Notes, scopeNote) || !slices.Contains(r.Notes, linterNote) || !slices.Contains(r.Notes, sentNote) {
		t.Errorf("notes = %q", r.Notes)
	}
}

func TestAnAdvisoryWithNoFixStillFails(t *testing.T) {
	f := &fakeOSV{
		vulns:   map[string][]string{"com.example:lib 1.0": {"GHSA-1"}},
		records: map[string]string{"GHSA-1": `{"id":"GHSA-1"}`},
	}
	r := run(t, f, tree(t, map[string]string{"build.gradle": "", "gradle.lockfile": locked}), nil)
	if r.Ok() || len(r.Findings) != 1 || r.Findings[0].Fix != "" || r.Findings[0].Message != "GHSA-1 in com.example:lib 1.0" {
		t.Errorf("result = %+v", r)
	}
}

func TestEveryModuleBatchAndPageIsRead(t *testing.T) {
	f := &fakeOSV{vulns: map[string][]string{}, records: map[string]string{}}
	files := map[string]string{}
	var want []string
	for _, module := range []string{"a", "b"} {
		var lock strings.Builder
		for i := range 5 {
			name := fmt.Sprintf("com.%s:lib%d", module, i)
			fmt.Fprintf(&lock, "%s:1.0=runtimeClasspath\n", name)
			for page := range i {
				id := fmt.Sprintf("GHSA-%s-%d-%d", module, i, page)
				f.vulns[name+" 1.0"] = append(f.vulns[name+" 1.0"], id)
				f.records[id] = record(id, "")
				want = append(want, fmt.Sprintf("%s/gradle.lockfile:%d %s", module, i+1, id))
			}
		}
		// Neither pin is in a checked configuration.
		lock.WriteString("com.example:kapt:1.0=kapt\n")
		files[module+"/build.gradle"], files[module+"/gradle.lockfile"] = "", lock.String()
		files[module+"/buildscript-gradle.lockfile"] = "com.example:kapt:1.0=classpath\n"
	}
	f.vulns["com.example:kapt 1.0"] = []string{"GHSA-unchecked"}
	r := run(t, f, tree(t, files), nil, func(c *client) { c.batchSize = 4 })
	if got := rules(r); r.Crashed || !reflect.DeepEqual(got, want) {
		t.Errorf("findings = %q\nwant %q\nresult %+v", got, want, r)
	}
	for _, n := range f.batches {
		if n > 4 {
			t.Errorf("a batch held %d queries, want at most 4", n)
		}
	}
}

func TestAPinInALockfileWithNoBuildScriptBesideItIsChecked(t *testing.T) {
	f := &fakeOSV{
		vulns:   map[string][]string{"com.example:old 1.0": {"GHSA-1"}},
		records: map[string]string{"GHSA-1": record("GHSA-1", "")},
	}
	r := run(t, f, tree(t, map[string]string{
		"build.gradle": "", "gradle.lockfile": locked,
		"dist/dist.gradle.kts": "", "dist/gradle.lockfile": "com.example:old:1.0=runtimeClasspath\n",
	}), nil)
	if got, want := rules(r), []string{"dist/gradle.lockfile:1 GHSA-1"}; r.Ok() || !reflect.DeepEqual(got, want) {
		t.Errorf("findings = %q, want %q, result %+v", got, want, r)
	}
}

func TestAPinSharedByModulesIsAFindingInEach(t *testing.T) {
	f := &fakeOSV{
		vulns:   map[string][]string{"com.example:lib 1.0": {"GHSA-1"}},
		records: map[string]string{"GHSA-1": record("GHSA-1", "")},
	}
	r := run(t, f, tree(t, map[string]string{
		"a/build.gradle": "", "a/gradle.lockfile": locked, "b/build.gradle": "", "b/gradle.lockfile": "\n" + locked,
	}), nil)
	if got, want := rules(r), []string{"a/gradle.lockfile:1 GHSA-1", "b/gradle.lockfile:2 GHSA-1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("findings = %q, want %q", got, want)
	}
	if !reflect.DeepEqual(f.batches, []int{1}) || !reflect.DeepEqual(f.asked, []string{"GHSA-1"}) {
		t.Errorf("queried %v and read %v, want the shared pin asked about once", f.batches, f.asked)
	}
}

func TestWithdrawnAndIgnoredAdvisories(t *testing.T) {
	f := &fakeOSV{
		vulns: map[string][]string{
			"com.example:lib 1.0": {"GHSA-id", "GHSA-alias", "GHSA-gone"},
			"com.example:lib 2.0": {"GHSA-id"},
			"com.example:two 1.0": {"GHSA-id"},
		},
		records: map[string]string{
			"GHSA-id":    record("GHSA-id", ""),
			"GHSA-alias": record("GHSA-alias", `,"aliases":["CVE-9"]`),
			"GHSA-gone":  record("GHSA-gone", `,"withdrawn":"2024-01-01T00:00:00Z"`),
		},
	}
	dir := tree(t, map[string]string{
		"a/build.gradle": "", "a/gradle.lockfile": locked,
		"b/build.gradle": "", "b/gradle.lockfile": "com.example:lib:2.0=runtimeClasspath\ncom.example:two:1.0=runtimeClasspath\n",
	})
	ignore := []config.IgnoredAdvisory{
		{ID: "GHSA-id", Package: "com.example:lib", Reason: "not reachable"},
		{ID: "CVE-9", Package: "com.example:lib", Reason: "behind a\nproxy"},
		{ID: "GHSA-gone", Package: "com.example:lib", Reason: "x"},
		{ID: "GHSA-id", Package: "com.example:absent", Reason: "x"},
	}
	r := run(t, f, dir, ignore)
	if got, want := rules(r), []string{"b/gradle.lockfile:2 GHSA-id"}; !reflect.DeepEqual(got, want) {
		t.Errorf("findings = %q, want %q", got, want)
	}
	want := []string{
		scopeNote, linterNote, sentNote,
		"accepted GHSA-alias in com.example:lib 1.0: \"behind a\\nproxy\"",
		"accepted GHSA-id in com.example:lib 1.0: not reachable",
		"accepted GHSA-id in com.example:lib 2.0: not reachable",
		"kotlin.advisories.ignore entry GHSA-gone for com.example:lib matched no advisory",
		"kotlin.advisories.ignore entry GHSA-id for com.example:absent matched no advisory",
	}
	if !reflect.DeepEqual(r.Notes, want) {
		t.Errorf("notes = %q\nwant %q", r.Notes, want)
	}

	delete(f.vulns, "com.example:two 1.0")
	if r := run(t, f, dir, ignore); !r.Ok() || r.Crashed || r.Unmeasured != "" {
		t.Errorf("accepted and withdrawn advisories alone fail the check: %+v", r)
	}
}

func TestPartialLockingIsUnmeasuredAndStillFailsOnAFinding(t *testing.T) {
	f := &fakeOSV{records: map[string]string{"GHSA-1": record("GHSA-1", "")}}
	dir := tree(t, map[string]string{
		"a/build.gradle": "", "a/gradle.lockfile": locked, "b/build.gradle": "", "c\n/src/main/kotlin/A.kt": "",
	})
	r := run(t, f, dir, nil)
	if !r.Ok() || r.Crashed || !strings.HasSuffix(r.Unmeasured, `: b, "c\n"`) {
		t.Errorf("result = %+v, want it unmeasured naming b and c", r)
	}
	f.vulns = map[string][]string{"com.example:lib 1.0": {"GHSA-1"}}
	r = run(t, f, dir, nil)
	if r.Ok() || len(r.Findings) != 1 || r.Unmeasured == "" || !strings.Contains(r.Detail, r.Unmeasured) {
		t.Errorf("result = %+v, want a failure whose detail names b and c", r)
	}
}

// Which module compiles a file outside src, and whether a root has dependencies,
// is Gradle's to say, whatever a script or the files suggest. Each directory in
// doubt is named until a lockfile there answers for it.
func TestWhatOnlyGradleKnowsIsUnmeasuredUntilALockfileStatesIt(t *testing.T) {
	for name, tc := range map[string]struct {
		files map[string]string
		gap   []string
	}{
		"a root with no source": {map[string]string{"build.gradle": ""}, []string{"."}},
		"a custom source directory": {
			map[string]string{"build.gradle.kts": `kotlin.sourceSets.main { kotlin.srcDir("kotlin") }`, "kotlin/A.kt": ""},
			[]string{".", "kotlin"},
		},
		"a sample": {map[string]string{"build.gradle": "", "docs/samples/Hello.kt": ""}, []string{".", "docs"}},
		"a source directory an applied script sets": {
			map[string]string{
				"build.gradle": "apply from: 'gradle/sources.gradle'", "gradle/sources.gradle": "sourceSets.main.java.srcDirs = ['code']", "code/A.java": "",
			},
			[]string{".", "code"},
		},
		"a comment opener in a multi-line string": {
			map[string]string{
				"build.gradle.kts": "val a = \"\"\"\n/*\n\"\"\"\nsourceSets.main { java.srcDir(\"code\") }\n/* */", "code/A.java": "",
			},
			[]string{".", "code"},
		},
		"a script that reads sourceSets, and a sample": {
			map[string]string{
				"build.gradle": "jacocoTestReport { sourceSets project(':app').sourceSets.main }", "docs/samples/Hello.kt": "",
			},
			[]string{".", "docs"},
		},
		"a renamed script and a custom source directory": {
			map[string]string{"settings.gradle.kts": "", "lib/lib.gradle.kts": "", "lib/kotlin/Main.kt": ""}, []string{"lib"},
		},
		"a subproject a locked root configures": {
			map[string]string{
				"build.gradle":    "project(':tool') { apply plugin: 'java'; sourceSets.main.java.srcDirs = ['.'] }",
				"gradle.lockfile": locked, "tool/C.java": "",
			},
			[]string{"tool"},
		},
		"a subproject a root stated to have no dependencies configures": {
			map[string]string{
				"build.gradle":    "project(':tool') { apply plugin: 'java'; sourceSets.main.java.srcDirs = ['.'] }",
				"gradle.lockfile": none, "tool/C.java": "",
			},
			[]string{"tool"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			tc.files["app/build.gradle"], tc.files["app/gradle.lockfile"] = "", locked
			dir := tree(t, tc.files)
			r := run(t, &fakeOSV{}, dir, nil)
			if r.Crashed || !strings.HasSuffix(r.Unmeasured, "): "+strings.Join(tc.gap, ", ")) {
				t.Errorf("result = %+v, want it unmeasured naming %q", r, tc.gap)
			}
			if full, err := FullyLocked(t.Context(), dir); err != nil || full {
				t.Errorf("FullyLocked = %v, %v, want false", full, err)
			}

			for _, d := range tc.gap {
				put(t, dir, d+"/gradle.lockfile", none)
			}
			if r := run(t, &fakeOSV{}, dir, nil); !r.Ok() || r.Unmeasured != "" {
				t.Errorf("result = %+v, want a measured pass once each is stated", r)
			}
			if full, err := FullyLocked(t.Context(), dir); err != nil || !full {
				t.Errorf("FullyLocked = %v, %v, want true", full, err)
			}
		})
	}
}

func TestNoLockfileIsUnmeasuredAndQueriesNothing(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"no module":  {"README.md": ""},
		"no lock":    {"build.gradle": ""},
		"build only": {"build.gradle": "", "buildscript-gradle.lockfile": "com.example:lib:1.0=classpath\n"},
	} {
		f := &fakeOSV{}
		r := run(t, f, tree(t, files), []config.IgnoredAdvisory{{ID: "x", Package: "g:a", Reason: "r"}})
		if r.Unmeasured == "" || r.Crashed || !r.Ok() || f.batches != nil || len(r.Notes) != 2 {
			t.Errorf("%s: result = %+v after %v", name, r, f.batches)
		}
	}
}

func TestAQueryThatNeverConnectsClaimsNothingWasSent(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	c := newClient(server.URL)
	c.retryDelay = time.Millisecond
	r := check(t.Context(), NewSession(), c, tree(t, map[string]string{"build.gradle": "", "gradle.lockfile": locked}), nil)
	if !r.Crashed || slices.Contains(r.Notes, sentNote) {
		t.Errorf("result = %+v", r)
	}
}

func TestAnUnreadableLockfileCrashes(t *testing.T) {
	r := run(t, &fakeOSV{}, tree(t, map[string]string{"build.gradle": "", "gradle.lockfile": "nonsense\n"}), nil)
	if r.Ok() || !r.Crashed || !strings.Contains(r.Detail, "gradle.lockfile: line 1") {
		t.Errorf("result = %+v", r)
	}
}

func TestARetriedAnswerIsUsed(t *testing.T) {
	refusals := []int{http.StatusTooManyRequests, http.StatusServiceUnavailable}
	f := &fakeOSV{
		vulns:   map[string][]string{"com.example:lib 1.0": {"GHSA-1"}},
		records: map[string]string{"GHSA-1": record("GHSA-1", "")},
		intercept: func(w http.ResponseWriter, _ *http.Request) bool {
			if len(refusals) == 0 {
				return false
			}
			w.WriteHeader(refusals[0])
			refusals = refusals[1:]
			return true
		},
	}
	r := run(t, f, tree(t, map[string]string{"build.gradle": "", "gradle.lockfile": locked}), nil)
	if r.Crashed || len(r.Findings) != 1 {
		t.Errorf("result = %+v", r)
	}
}

func TestACutConnectionIsSentAgain(t *testing.T) {
	for name, before := range map[string]func(http.ResponseWriter){
		"before the answer": func(http.ResponseWriter) {},
		"within the answer": func(w http.ResponseWriter) {
			_, _ = fmt.Fprint(w, `{"results":[`)
			_ = http.NewResponseController(w).Flush()
		},
	} {
		t.Run(name, func(t *testing.T) {
			cut := false
			f := &fakeOSV{
				vulns:   map[string][]string{"com.example:lib 1.0": {"GHSA-1"}},
				records: map[string]string{"GHSA-1": record("GHSA-1", "")},
				intercept: func(w http.ResponseWriter, _ *http.Request) bool {
					if !cut {
						cut = true
						before(w)
						panic(http.ErrAbortHandler)
					}
					return false
				},
			}
			r := run(t, f, tree(t, map[string]string{"build.gradle": "", "gradle.lockfile": locked}), nil)
			if r.Crashed || len(r.Findings) != 1 {
				t.Errorf("result = %+v", r)
			}
		})
	}
}

func TestOnlyARequestWithABodyStatesItsContentType(t *testing.T) {
	got := map[string][]string{}
	f := &fakeOSV{
		vulns:   map[string][]string{"com.example:lib 1.0": {"GHSA-1"}},
		records: map[string]string{"GHSA-1": record("GHSA-1", "")},
		intercept: func(_ http.ResponseWriter, r *http.Request) bool {
			got[r.Method] = r.Header.Values("Content-Type")
			return false
		},
	}
	run(t, f, tree(t, map[string]string{"build.gradle": "", "gradle.lockfile": locked}), nil)
	if want := map[string][]string{http.MethodPost: {"application/json"}, http.MethodGet: nil}; !reflect.DeepEqual(got, want) {
		t.Errorf("content types = %q, want %q", got, want)
	}
}

func TestAnAnswerOfExactlyTheBoundIsRead(t *testing.T) {
	const body = `{"id":"GHSA-1"}`
	server := httptest.NewServer(&fakeOSV{records: map[string]string{"GHSA-1": body}})
	defer server.Close()
	c := newClient(server.URL)
	c.maxAnswer = int64(len(body))
	if a, err := c.advisory(t.Context(), "GHSA-1"); err != nil || a.ID != "GHSA-1" {
		t.Errorf("advisory = %+v, %v", a, err)
	}
	c.maxAnswer--
	if _, err := c.advisory(t.Context(), "GHSA-1"); err == nil || !strings.Contains(err.Error(), "over 14 bytes") {
		t.Errorf("err = %v, want the answer refused for its size", err)
	}
}

func TestARequestThatCannotBeBuiltIsNotRetried(t *testing.T) {
	_, err := newClient("http://bad host").advisory(t.Context(), "GHSA-1")
	if err == nil || !strings.Contains(err.Error(), "(attempt 1)") {
		t.Errorf("err = %v, want a failure on the first attempt", err)
	}
}

func TestCancellationEndsTheWaitBetweenAttempts(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		// The answer reaches the client well inside this delay, so the cancel
		// lands in the client's wait.
		time.AfterFunc(200*time.Millisecond, cancel)
	}))
	defer server.Close()
	c := newClient(server.URL)
	c.retryDelay = time.Minute
	start := time.Now()
	if _, err := c.advisory(ctx, "GHSA-1"); !errors.Is(err, context.Canceled) || time.Since(start) > 30*time.Second {
		t.Errorf("err = %v after %v, want the cancellation at once", err, time.Since(start))
	}
}

func TestAFailedOrIncompleteAnswerCrashes(t *testing.T) {
	answer := func(body string) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, body) }
	}
	status := func(code int) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
	}
	for name, tc := range map[string]struct {
		route    string
		answer   func(http.ResponseWriter, *http.Request)
		requests int
	}{
		"batch: server error":      {"/v1/querybatch", status(500), attempts},
		"batch: rate limited":      {"/v1/querybatch", status(429), attempts},
		"batch: refused":           {"/v1/querybatch", status(400), 1},
		"batch: undecodable":       {"/v1/querybatch", answer(`{"results":[{},`), 1},
		"batch: no results":        {"/v1/querybatch", answer(`{}`), 1},
		"batch: a short answer":    {"/v1/querybatch", answer(`{"results":[{}]}`), 1},
		"batch: a null result":     {"/v1/querybatch", answer(`{"results":[{},null]}`), 1},
		"batch: a vuln with no id": {"/v1/querybatch", answer(`{"results":[{"vulns":[{}]},{}]}`), 1},
		"batch: over the bound":    {"/v1/querybatch", answer(`{"results":[{},{}]}` + strings.Repeat(" ", 4096)), 1},
		"batch: a timeout": {"/v1/querybatch", func(_ http.ResponseWriter, r *http.Request) {
			// The server sees a client hang up only once the body is read.
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}, attempts},
		"batch: a cut connection": {"/v1/querybatch", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, attempts},
		"batch: endless pages": {"/v1/querybatch", func(w http.ResponseWriter, r *http.Request) {
			var in struct{ Queries []osvQuery }
			_ = json.NewDecoder(r.Body).Decode(&in)
			_, _ = fmt.Fprintf(w, `{"results":[%s]}`, strings.TrimSuffix(strings.Repeat(`{"next_page_token":"x"},`, len(in.Queries)), ","))
		}, maxPages},
		"advisory: missing":       {"/v1/vulns/GHSA-1", status(404), 1},
		"advisory: server error":  {"/v1/vulns/GHSA-1", status(503), attempts},
		"advisory: undecodable":   {"/v1/vulns/GHSA-1", answer(`<html>`), 1},
		"advisory: another's":     {"/v1/vulns/GHSA-1", answer(`{"id":"GHSA-2","withdrawn":"x"}`), 1},
		"advisory: an empty body": {"/v1/vulns/GHSA-1", answer(`{}`), 1},
	} {
		t.Run(name, func(t *testing.T) {
			requests := 0
			f := &fakeOSV{
				vulns:   map[string][]string{"com.example:lib 1.0": {"GHSA-1"}},
				records: map[string]string{"GHSA-1": record("GHSA-1", "")},
			}
			f.intercept = func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != tc.route {
					return false
				}
				requests++
				tc.answer(w, r)
				return true
			}
			dir := tree(t, map[string]string{
				"a/build.gradle": "", "a/gradle.lockfile": locked + "com.example:two:1.0=runtimeClasspath\n", "b/build.gradle": "",
			})
			r := run(t, f, dir, []config.IgnoredAdvisory{{ID: "x", Package: "g:a", Reason: "r"}}, func(c *client) {
				c.maxAnswer = 2048
				c.http.Timeout = 2 * time.Second
				if strings.Contains(name, "timeout") {
					c.http.Timeout = 50 * time.Millisecond
				}
			})
			if r.Ok() || !r.Crashed {
				t.Errorf("result = %+v, want it crashed", r)
			}
			if !strings.Contains(r.Detail, r.Unmeasured) || !strings.HasSuffix(r.Unmeasured, ": b") {
				t.Errorf("detail = %q, want it to name the unlocked module", r.Detail)
			}
			if !slices.Equal(r.Notes, []string{scopeNote, linterNote, sentNote}) {
				t.Errorf("notes = %q, want no claim about the ignore list", r.Notes)
			}
			if requests != tc.requests {
				t.Errorf("sent %d requests, want %d", requests, tc.requests)
			}
		})
	}
}

func TestAdvisoryTextIsReportable(t *testing.T) {
	f := &fakeOSV{
		vulns: map[string][]string{"com.example:lib 1\x1b[2J": {"GHSA-1"}},
		records: map[string]string{"GHSA-1": `{"id":"GHSA-1","summary":"a\nPASS b","database_specific":{"severity":"x\ny"},
			"affected":[{"package":{"name":"com.example:lib"},"ranges":[{"type":"ECOSYSTEM","events":[{"fixed":"2\n3"}]}]}]}`},
	}
	r := run(t, f, tree(t, map[string]string{"build.gradle": "", "gradle.lockfile": "com.example:lib:1\x1b[2J=runtimeClasspath\n"}), nil)
	if len(r.Findings) != 1 {
		t.Fatalf("result = %+v", r)
	}
	got := r.Findings[0]
	for _, text := range []string{got.Message, got.Fix, got.Severity, got.Rule} {
		if strings.ContainsAny(text, "\n\x1b") {
			t.Errorf("%q carries a control character", text)
		}
	}
	if strings.Contains(r.Detail, "\nPASS") || strings.Contains(r.Detail, "\x1b") {
		t.Errorf("detail = %q", r.Detail)
	}
}

func TestTheDefaultAPIIsOSV(t *testing.T) {
	// A tree with no lockfile sends nothing, so this reaches no network.
	r := Advisories(t.Context(), NewSession(), DefaultBaseURL, tree(t, map[string]string{"build.gradle": ""}), nil)
	if DefaultBaseURL != "https://api.osv.dev" || r.Unmeasured == "" {
		t.Errorf("result = %+v", r)
	}
}

func TestAnAdvisoryThatCannotBeReadCrashesEveryCheckOfTheSession(t *testing.T) {
	f := &fakeOSV{vulns: map[string][]string{"com.example:lib 1.0": {"GHSA-1"}}}
	server := httptest.NewServer(f)
	defer server.Close()
	dir := tree(t, map[string]string{"build.gradle": "", "gradle.lockfile": locked})
	session := NewSession()
	for range 2 {
		r := check(t.Context(), session, newClient(server.URL), dir, nil)
		if r.Ok() || !r.Crashed || !strings.Contains(r.Detail, "GHSA-1 answered 404") {
			t.Errorf("result = %+v, want it crashed on the unread advisory", r)
		}
	}
	if !slices.Equal(f.asked, []string{"GHSA-1"}) {
		t.Errorf("read %q, want the advisory asked for once", f.asked)
	}
}

func TestASpentTimeBudgetCrashesTheCheck(t *testing.T) {
	old := OSVBudget
	OSVBudget = 200 * time.Millisecond
	t.Cleanup(func() { OSVBudget = old })

	f := &fakeOSV{
		vulns: map[string][]string{"com.example:lib 1.0": {"GHSA-1"}},
		intercept: func(_ http.ResponseWriter, r *http.Request) bool {
			if r.Method != http.MethodGet {
				return false
			}
			<-r.Context().Done()
			return true
		},
	}
	dir := tree(t, map[string]string{"app/build.gradle": "", "app/gradle.lockfile": locked})
	r := run(t, f, dir, nil)
	if !r.Crashed || r.Ok() || !strings.Contains(r.Detail, "OSV time budget of 200ms was spent") {
		t.Errorf("result = %+v", r)
	}
}
