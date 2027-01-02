package maven

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

const mit = `<licenses><license><name>MIT</name><url>https://mit.example</url></license></licenses>`

var declaredMIT = Declared{Licences: []Licence{{Name: "MIT", URL: "https://mit.example"}}}

func project(body string) string { return "<project>" + body + "</project>" }

func parent(group, artifact, version string) string {
	return fmt.Sprintf("<parent><groupId>%s</groupId><artifactId>%s</artifactId><version>%s</version></parent>",
		group, artifact, version)
}

// repos serves both repositories from one server, Central under /central and
// Google under /google, and records the path of every request.
type repos struct {
	files    map[string]string
	override http.HandlerFunc
	asked    []string
}

func (r *repos) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.asked = append(r.asked, req.URL.Path)
	if r.override != nil {
		r.override(w, req)
		return
	}
	body, ok := r.files[req.URL.Path]
	if !ok {
		http.NotFound(w, req)
		return
	}
	_, _ = io.WriteString(w, body)
}

func serve(t *testing.T, r *repos) *Client {
	t.Helper()
	server := httptest.NewServer(r)
	t.Cleanup(server.Close)
	c := New(server.URL+"/central", server.URL+"/google/")
	c.retryDelay = time.Millisecond
	return c
}

func wantAnswer(t *testing.T, got, want Answer) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("answer = %#v, want %#v", got, want)
	}
}

func wantUnreadable(t *testing.T, got Answer, reason string) {
	t.Helper()
	if u, ok := got.(Unreadable); !ok || !strings.Contains(u.Reason, reason) {
		t.Errorf("answer = %#v, want an Unreadable saying %q", got, reason)
	}
}

func wantFailed(t *testing.T, got Answer, text string) {
	t.Helper()
	if f, ok := got.(Failed); !ok || !strings.Contains(f.Err.Error(), text) {
		t.Errorf("answer = %#v, want a Failed saying %q", got, text)
	}
}

func TestEveryDeclaredLicenceIsAnsweredAsWritten(t *testing.T) {
	r := &repos{files: map[string]string{"/central/org/x/lib/1.0+b_2/lib-1.0+b_2.pom": `<?xml version="1.0"?>
<project xmlns="http://maven.apache.org/POM/4.0.0">` + parent("org.x", "unread", "1") + `
<build><plugins><plugin><licenses><license><name>Other</name></license></licenses></plugin></plugins></build>
<licenses><license><name> A &copy;
 ${x}</name></license><license><url>https://b</url><comments> Not for
 resale </comments></license></licenses></project>`}}
	wantAnswer(t, serve(t, r).Licence(t.Context(), "org.x:lib", "1.0+b_2"),
		Declared{Licences: []Licence{{Name: " A ©\n ${x}"}, {URL: "https://b"}}, Commented: true})
	if len(r.asked) != 1 {
		t.Errorf("asked %q, want the artifact's own POM alone", r.asked)
	}
}

// The text of one element, or of one repeat, can leave out the part that
// restricts a licence.
func TestALicenceWithNestedOrRepeatedTextIsUnreadable(t *testing.T) {
	for body, reason := range map[string]string{
		"<name>Apache License 2.0<b> with Commons Clause</b></name>": "an element inside its name",
		"<name>MIT<b/></name>":                                                              "an element inside its name",
		"<name>Proprietary</name><name>MIT</name>":                                          "more than one name",
		"<name>Commons Clause</name><url>https://a</url><name>MIT</name>":                   "more than one name",
		"<name/><name>MIT</name>":                                                           "more than one name",
		"<name>MIT</name><url>https://a<b>/terms</b></url>":                                 "an element inside its URL",
		"<name>MIT</name><url>https://a</url><url>https://b</url>":                          "more than one URL",
		"<name>MIT</name></license><license><name>MIT<i>!</i></name><comments>c</comments>": "an element inside its name",
		"<name>MIT<i>!</i></name></license><license><name>MIT</name><comments>c</comments>": "an element inside its name",
		"<name> </name><comments>c</comments></license><license><name>MIT</name>":           "no name or URL",
	} {
		r := &repos{files: map[string]string{
			"/central/g/a/1/a-1.pom": project("<licenses><license>" + body + "</license></licenses>"),
		}}
		got := serve(t, r).Licence(t.Context(), "g:a", "1")
		wantUnreadable(t, got, reason)
		if u, _ := got.(Unreadable); u.Commented != strings.Contains(body, "<comments>") {
			t.Errorf("%s: answer = %#v, want it to say whether there is a comment", body, got)
		}
	}
}

func TestAnyCommentThatIsNotBlankIsReported(t *testing.T) {
	for comments, want := range map[string]bool{
		"": false, "<comments/>": false, "<comments> \n </comments>": false,
		"<comments>may not be sold</comments>":               true,
		"<comments><p>may not be sold</p></comments>":        true,
		"<comments><p><b>may not</b> be sold</p></comments>": true,
		"<comments><![CDATA[may not be sold]]></comments>":   true,
		"<comments>may not be sold</comments><comments/>":    true,
		"<comments/><comments>may not be sold</comments>":    true,
	} {
		r := &repos{files: map[string]string{"/central/g/a/1/a-1.pom": project(
			"<licenses><license><name>MIT</name>" + comments + "</license><license><name>ISC</name></license></licenses>")}}
		wantAnswer(t, serve(t, r).Licence(t.Context(), "g:a", "1"),
			Declared{Licences: []Licence{{Name: "MIT"}, {Name: "ISC"}}, Commented: want})
	}
}

func TestTheRepositoryAskedFirstFollowsTheGroup(t *testing.T) {
	for group, first := range map[string]string{
		"com.android.tools":       "google",
		"androidx.core":           "google",
		"com.google.android.gms":  "google",
		"com.google.guava":        "central",
		"org.androidx.core":       "central",
		"androidxtras":            "central",
		"io.github.com.android.x": "central",
	} {
		r := &repos{}
		wantUnreadable(t, serve(t, r).Licence(t.Context(), group+":a", "1"), "not found")
		second := map[string]string{"google": "central", "central": "google"}[first]
		route := "/" + strings.ReplaceAll(group, ".", "/") + "/a/1/a-1.pom"
		if want := []string{"/" + first + route, "/" + second + route}; !slices.Equal(r.asked, want) {
			t.Errorf("%s: asked %q, want %q", group, r.asked, want)
		}
	}
}

func TestAPOMOnlyTheSecondRepositoryHasIsRead(t *testing.T) {
	r := &repos{files: map[string]string{
		"/google/g/a/1/a-1.pom":           project(mit),
		"/central/androidx/b/b/1/b-1.pom": project(mit),
	}}
	c := serve(t, r)
	wantAnswer(t, c.Licence(t.Context(), "g:a", "1"), declaredMIT)
	wantAnswer(t, c.Licence(t.Context(), "androidx.b:b", "1"), declaredMIT)
}

func TestARefusedCoordinateIsUnreadableAndNeverSent(t *testing.T) {
	for _, at := range [][2]string{
		{"g", "1"}, {":a", "1"}, {"g:", "1"}, {"g:a", ""}, {"g:a:b", "1"},
		{"g/h:a", "1"}, {"..:a", "1"}, {"g..h:a", "1"}, {".g:a", "1"}, {`g\h:a`, "1"},
		{"g:..", "1"}, {"g:.", "1"}, {"g:a/b", "1"}, {"g:a%2f", "1"}, {"g:a?b", "1"}, {"g:a#b", "1"},
		{"g:a", ".."}, {"g:a", "1/../2"}, {"g:a", "1..2"}, {"g:a", "1\n"},
		{"${g}:a", "1"}, {"g:${a}", "1"}, {"g:a", "${v}"},
		{"g:a", "[1,2)"}, {"g:a", "(,1]"}, {"g:a", "[1]"},
	} {
		r := &repos{}
		c := serve(t, r)
		wantUnreadable(t, c.Licence(t.Context(), at[0], at[1]), "not a coordinate")
		if len(r.asked) != 0 {
			t.Errorf("%q asked %q, want nothing sent", at, r.asked)
		}

		group, artifact, _ := strings.Cut(at[0], ":")
		if at[1] == "1\n" {
			continue // whitespace around a parent's values is XML layout, and trimmed
		}
		r = &repos{files: map[string]string{"/central/c/c/1/c-1.pom": project(parent(group, artifact, at[1]))}}
		wantUnreadable(t, serve(t, r).Licence(t.Context(), "c:c", "1"), "not a coordinate")
		if len(r.asked) != 1 {
			t.Errorf("parent %q asked %q, want the child alone", at, r.asked)
		}
	}
}

func TestTheNearestParentDeclaringALicenceAnswers(t *testing.T) {
	r := &repos{files: map[string]string{
		"/central/g/a/1/a-1.pom":         project(parent("\n g ", " p\n", " 2 ") + "<licenses/>"),
		"/central/g/p/2/p-2.pom":         project(parent("androidx.q", "q", "3")),
		"/google/androidx/q/q/3/q-3.pom": project(parent("g", "unread", "1") + mit),
	}}
	wantAnswer(t, serve(t, r).Licence(t.Context(), "g:a", "1"), declaredMIT)
	if len(r.asked) != 3 {
		t.Errorf("asked %q, want nothing past the POM that declares one", r.asked)
	}
}

func TestAChainThatDeclaresNoLicenceIsUnreadable(t *testing.T) {
	r := &repos{files: map[string]string{
		"/central/g/none/1/none-1.pom":     project(""),
		"/central/g/child/1/child-1.pom":   project(parent("g", "none", "1")),
		"/central/g/orphan/1/orphan-1.pom": project(parent("g", "gone", "1")),
		"/central/g/blank/1/blank-1.pom":   project(parent("g", "mit", "1") + "<licenses><license><name> </name></license></licenses>"),
		"/central/g/x/1/x-1.pom":           project(parent("g", "y", "1")),
		"/central/g/y/1/y-1.pom":           project(parent("g", "x", "1")),
	}}
	c := serve(t, r)
	wantUnreadable(t, c.Licence(t.Context(), "g:none", "1"), "no licence is declared")
	wantUnreadable(t, c.Licence(t.Context(), "g:child", "1"), "no licence is declared")
	wantUnreadable(t, c.Licence(t.Context(), "g:orphan", "1"), "g:gone:1 was not found")
	wantUnreadable(t, c.Licence(t.Context(), "g:blank", "1"), "no name or URL")
	wantUnreadable(t, c.Licence(t.Context(), "g:x", "1"), "cycle")
}

func TestTheParentChainIsBounded(t *testing.T) {
	chain := func(parents int) *repos {
		r := &repos{files: map[string]string{}}
		for i := range parents {
			r.files[fmt.Sprintf("/central/g/a/%d/a-%d.pom", i, i)] = project(parent("g", "a", fmt.Sprint(i+1)))
		}
		r.files[fmt.Sprintf("/central/g/a/%d/a-%d.pom", parents, parents)] = project(mit)
		return r
	}
	wantAnswer(t, serve(t, chain(maxParents)).Licence(t.Context(), "g:a", "0"), declaredMIT)
	wantUnreadable(t, serve(t, chain(maxParents+1)).Licence(t.Context(), "g:a", "0"), "within 20 parents")
}

func TestAnswersAndFailuresAreAskedForOnce(t *testing.T) {
	r := &repos{files: map[string]string{
		"/central/g/a/1/a-1.pom":     project(parent("g", "p", "1")),
		"/central/g/b/1/b-1.pom":     project(parent("g", "p", "1")),
		"/central/g/p/1/p-1.pom":     project(mit),
		"/central/g/bad/1/bad-1.pom": "not a POM",
	}}
	c := serve(t, r)
	for range 2 {
		wantAnswer(t, c.Licence(t.Context(), "g:a", "1"), declaredMIT)
		wantAnswer(t, c.Licence(t.Context(), "g:b", "1"), declaredMIT)
		wantFailed(t, c.Licence(t.Context(), "g:bad", "1"), "reading the answer")
		wantUnreadable(t, c.Licence(t.Context(), "g:gone", "1"), "not found")
	}
	if len(r.asked) != 6 {
		t.Errorf("asked %q, want each POM once and the missing one of both repositories", r.asked)
	}
}

func TestTheDeclaredEncodingIsDecoded(t *testing.T) {
	for charset, ok := range map[string]bool{
		"ISO-8859-1": true, "iso-8859-1": true, "US-ASCII": true, "UTF-16": false, "windows-1252": false,
	} {
		r := &repos{files: map[string]string{"/central/g/a/1/a-1.pom": `<?xml version="1.0" encoding="` + charset + `"?>` +
			project("<licenses><license><name>Libert\xe9</name></license></licenses>")}}
		got := serve(t, r).Licence(t.Context(), "g:a", "1")
		if ok {
			wantAnswer(t, got, Declared{Licences: []Licence{{Name: "Liberté"}}})
		} else {
			wantUnreadable(t, got, `the POM of g:a:1 cannot be decoded`)
			wantUnreadable(t, got, `unsupported charset "`+charset+`"`)
		}
	}
}

func TestAPOMEncodedInUTF16IsUnreadable(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-16"?>` + project(mit)
	for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		for _, bom := range []string{"", "\ufeff"} {
			var body []byte
			for _, unit := range utf16.Encode([]rune(bom + doc)) {
				body = order.AppendUint16(body, unit)
			}
			r := &repos{files: map[string]string{"/central/g/a/1/a-1.pom": string(body)}}
			wantUnreadable(t, serve(t, r).Licence(t.Context(), "g:a", "1"), `unsupported charset "UTF-16"`)
		}
	}
}

func TestAnAnswerThatIsNotAWholePOMFails(t *testing.T) {
	for _, body := range []string{"", "<html></html>", "<project>" + mit, "<project>\xff</project>"} {
		r := &repos{files: map[string]string{"/central/g/a/1/a-1.pom": body}}
		wantFailed(t, serve(t, r).Licence(t.Context(), "g:a", "1"), "reading the answer")
		if len(r.asked) != 1 {
			t.Errorf("%q: asked %q, want no retry and no second repository", body, r.asked)
		}
	}
}

func TestAnAnswerOverTheBoundFails(t *testing.T) {
	r := &repos{files: map[string]string{
		"/central/g/a/1/a-1.pom": project(mit),
		"/central/g/b/1/b-1.pom": project(mit) + " ",
	}}
	c := serve(t, r)
	c.maxAnswer = int64(len(project(mit)))
	wantAnswer(t, c.Licence(t.Context(), "g:a", "1"), declaredMIT)
	wantFailed(t, c.Licence(t.Context(), "g:b", "1"), "is over")
}

func TestOnlyAPassingFailureIsRetried(t *testing.T) {
	for status, asked := range map[int]int{429: attempts, 500: attempts, 503: attempts, 403: 1} {
		r := &repos{override: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }}
		wantFailed(t, serve(t, r).Licence(t.Context(), "g:a", "1"), fmt.Sprintf("answered %d", status))
		if len(r.asked) != asked {
			t.Errorf("%d: asked %d times, want %d", status, len(r.asked), asked)
		}
	}

	r := &repos{}
	r.override = func(w http.ResponseWriter, _ *http.Request) {
		if len(r.asked) < attempts {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = io.WriteString(w, project(mit))
	}
	wantAnswer(t, serve(t, r).Licence(t.Context(), "g:a", "1"), declaredMIT)
}

func TestAFailureOfTheSecondRepositoryIsNotAMissingPOM(t *testing.T) {
	r := &repos{override: func(w http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, "/central/") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}}
	wantFailed(t, serve(t, r).Licence(t.Context(), "g:a", "1"), "answered 502")
}

func TestARedirectIsFollowedOnlyToTheRepositoriesHosts(t *testing.T) {
	elsewhere := &repos{files: map[string]string{"/a.pom": project(mit)}}
	other := httptest.NewServer(elsewhere)
	defer other.Close()

	r := &repos{}
	r.override = func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/central/g/off/1/off-1.pom":
			http.Redirect(w, req, other.URL+"/a.pom", http.StatusFound)
		case "/central/g/on/1/on-1.pom":
			http.Redirect(w, req, "/google/moved.pom", http.StatusFound)
		case "/google/moved.pom":
			_, _ = io.WriteString(w, project(mit))
		default:
			http.Redirect(w, req, req.URL.Path, http.StatusFound)
		}
	}
	c := serve(t, r)
	wantAnswer(t, c.Licence(t.Context(), "g:on", "1"), declaredMIT)
	r.asked = nil
	wantFailed(t, c.Licence(t.Context(), "g:off", "1"), "leaves the Maven repositories")
	if len(r.asked) != 1 || len(elsewhere.asked) != 0 {
		t.Errorf("asked %q and %q elsewhere, want one request and none elsewhere", r.asked, elsewhere.asked)
	}
	r.asked = nil
	wantFailed(t, c.Licence(t.Context(), "g:loop", "1"), "redirect refused")
	if len(r.asked) != maxRedirects {
		t.Errorf("a redirect loop was asked %d times, want %d", len(r.asked), maxRedirects)
	}
}

func TestARequestThatTimesOutFails(t *testing.T) {
	r := &repos{override: func(_ http.ResponseWriter, req *http.Request) { <-req.Context().Done() }}
	c := serve(t, r)
	c.http.Timeout = 10 * time.Millisecond
	got := c.Licence(t.Context(), "g:a", "1")
	wantFailed(t, got, fmt.Sprintf("(attempt %d)", attempts))
	if strings.Contains(got.(Failed).Err.Error(), "budget") {
		t.Errorf("answer = %#v, want the request's own timeout", got)
	}
}

func TestASpentBudgetFailsWhatIsNotAlreadyRead(t *testing.T) {
	r := &repos{files: map[string]string{"/central/g/a/1/a-1.pom": project(mit)}}
	c := serve(t, r)
	wantAnswer(t, c.Licence(t.Context(), "g:a", "1"), declaredMIT)
	if c.left >= c.budget {
		t.Errorf("%v of %v is left after a request", c.left, c.budget)
	}
	r.override = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }
	c.left, c.retryDelay = 50*time.Millisecond, time.Hour
	wantFailed(t, c.Licence(t.Context(), "g:b", "1"), "time budget of 5m0s was spent")
	asked := len(r.asked)
	wantFailed(t, c.Licence(t.Context(), "g:c", "1"), "time budget of 5m0s was spent")
	if len(r.asked) != asked {
		t.Error("a request was sent after the budget was spent")
	}
	wantAnswer(t, c.Licence(t.Context(), "g:a", "1"), declaredMIT)
}

func TestTheCallersCancellationIsNotKept(t *testing.T) {
	c := serve(t, &repos{files: map[string]string{"/central/g/a/1/a-1.pom": project(mit)}})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, ok := c.Licence(ctx, "g:a", "1").(Failed)
	if !ok || !errors.Is(got.Err, context.Canceled) {
		t.Errorf("answer = %#v, want the cancellation", got)
	}
	wantAnswer(t, c.Licence(t.Context(), "g:a", "1"), declaredMIT)
}

func TestTheDefaultRepositoriesAreTheTwoFixedHosts(t *testing.T) {
	if DefaultCentralURL != "https://repo1.maven.org/maven2" || DefaultGoogleURL != "https://dl.google.com/dl/android/maven2" {
		t.Errorf("the defaults are %s and %s", DefaultCentralURL, DefaultGoogleURL)
	}
}

func TestAnAttemptThatReachesNoServerAnswersNoStatus(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	req, err := http.NewRequest(http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	status, data, err := New(server.URL, server.URL).send(req)
	if err == nil || status != 0 || data != nil {
		t.Errorf("send = %d, %q, %v, want an error and nothing else", status, data, err)
	}
}

// A value beside an error would be read as the entry's own, so a child that
// cannot be read answers none.
func TestAChildThatCannotBeReadHasNoText(t *testing.T) {
	for name, repeats := range map[string][]element{
		"repeated": {{Text: "a"}, {Text: "b"}},
		"nested":   {{Text: "a", Nested: make([]struct{}, 1)}},
	} {
		got, err := text("name", repeats)
		if err == nil || got != "" {
			t.Errorf("%s: text = %q, %v, want an error and no text", name, got, err)
		}
	}
}
