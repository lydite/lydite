// Package maven reads the licence a Maven artifact's POM declares, from Maven
// Central and Google's Maven repository. No build tool is run.
package maven

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The two repositories a POM is read from.
const (
	DefaultCentralURL = "https://repo1.maven.org/maven2"
	DefaultGoogleURL  = "https://dl.google.com/dl/android/maven2"
)

const (
	// budget is the time every request of one Client gets, together, so a slow
	// repository cannot hold a scan past its job's timeout.
	budget = 5 * time.Minute
	// maxAnswer bounds one POM's size in bytes.
	maxAnswer = 4 << 20
	// maxParents bounds the parents followed from one POM.
	maxParents = 20
	// attempts is how many times a request is sent while it fails in transport,
	// or the repository answers 429 or a server error.
	attempts       = 4
	maxRedirects   = 10
	requestTimeout = 30 * time.Second
)

// Answer is what the repositories say of one artifact's licence: a Declared, an
// Unreadable or a Failed.
type Answer interface{ isAnswer() }

// Declared is the licences a POM names, its own or the nearest parent's that
// names any. There is at least one, each with a name or a URL.
//
// Commented is whether any of them has a `<comments>`. It is free text that can
// add terms to the licence, and Expression does not read it, so a caller says it
// is there.
type Declared struct {
	Licences  []Licence
	Commented bool
}

// Unreadable is an artifact whose licence the repositories do not state: its
// coordinate is refused, no POM is published for it, a POM declares a charset
// that is not decoded, none in its parent chain names a licence, or the one that
// does has an entry with no name or URL, or with one that is repeated or has an
// element inside it. Asking again answers the same.
//
// Reason can quote a coordinate a publisher wrote, so a caller sanitises it
// before displaying it. Commented is as in Declared.
type Unreadable struct {
	Reason    string
	Commented bool
}

// Failed is a fetch that got no usable answer, which says nothing about the
// artifact's licence. Err's text can quote what a publisher or server wrote, so
// a caller sanitises it before displaying it.
type Failed struct{ Err error }

func (Declared) isAnswer()   {}
func (Unreadable) isAnswer() {}
func (Failed) isAnswer()     {}

// Licence is one `<license>` of a POM. Every value is the publisher's own text,
// exactly as decoded, with its whitespace, control characters and any `${…}`. A
// caller sanitises them before displaying them.
type Licence struct{ Name, URL string }

// entry is one `<license>` as decoded: every repeat of each child, with its
// shape. Decoded into a plain string, a child holds only the last repeat's own
// text, and the words dropped can be the ones that restrict the licence.
type entry struct {
	Names    []element `xml:"name"`
	URLs     []element `xml:"url"`
	Comments []element `xml:"comments"`
}

// element is an element's own text and the elements directly inside it.
type element struct {
	Text   string     `xml:",chardata"`
	Nested []struct{} `xml:",any"`
}

// commented reports whether any entry has a comment that is not blank.
func commented(entries []entry) bool {
	return slices.ContainsFunc(entries, func(e entry) bool {
		return slices.ContainsFunc(e.Comments, func(c element) bool {
			return len(c.Nested) > 0 || strings.TrimSpace(c.Text) != ""
		})
	})
}

// licence is what the entry states. An error says why it states no one licence.
func (e entry) licence() (Licence, error) {
	name, err := text("name", e.Names)
	if err != nil {
		return Licence{}, err
	}
	address, err := text("URL", e.URLs)
	if err != nil {
		return Licence{}, err
	}
	if strings.TrimSpace(name+address) == "" {
		return Licence{}, errors.New("declares a licence with no name or URL")
	}
	return Licence{Name: name, URL: address}, nil
}

// text is the text of a child an entry holds at most once, and empty where it is
// absent.
func text(what string, repeats []element) (string, error) {
	switch {
	case len(repeats) == 0:
		return "", nil
	case len(repeats) > 1:
		return "", fmt.Errorf("declares a licence with more than one %s", what)
	case len(repeats[0].Nested) > 0:
		return "", fmt.Errorf("declares a licence with an element inside its %s", what)
	}
	return repeats[0].Text, nil
}

type coordinate struct{ group, artifact, version string }

func (at coordinate) String() string {
	return at.group + ":" + at.artifact + ":" + at.version
}

// Coordinates become request paths, so only these spellings are let into one.
// Neither pattern matches a separator, an empty segment, `..`, a `${…}` or a
// version range.
var (
	idPattern      = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$`)
	versionPattern = regexp.MustCompile(`^[A-Za-z0-9_+-]+(\.[A-Za-z0-9_+-]+)*$`)
)

func (at coordinate) valid() bool {
	return idPattern.MatchString(at.group) && idPattern.MatchString(at.artifact) &&
		versionPattern.MatchString(at.version)
}

// route is the POM's path under a repository's base. at is valid.
func (at coordinate) route() string {
	return "/" + strings.ReplaceAll(at.group, ".", "/") + "/" + at.artifact + "/" + at.version +
		"/" + at.artifact + "-" + at.version + ".pom"
}

// pom is the subset of a POM lydite reads.
type pom struct {
	XMLName  xml.Name `xml:"project"`
	Licences []entry  `xml:"licenses>license"`
	Parent   *struct {
		Group    string `xml:"groupId"`
		Artifact string `xml:"artifactId"`
		Version  string `xml:"version"`
	} `xml:"parent"`
}

// errNotFound is a 404: from one repository, or from both.
var errNotFound = errors.New("not found")

// errRedirect is a redirect that is not followed.
var errRedirect = errors.New("redirect refused")

// errCharset is a POM declaring an encoding that is not decoded.
var errCharset = errors.New("unsupported charset")

// Client reads POMs for one run: it holds the time left for its requests and
// every POM asked for, so none is asked for twice. Requests are sent one after
// another, and it is for callers that run one at a time.
type Client struct {
	central, google string
	http            *http.Client
	// retryDelay is the wait before the second attempt, doubled before each
	// one after it.
	retryDelay   time.Duration
	maxAnswer    int64
	budget, left time.Duration
	poms         map[coordinate]fetched
}

// fetched is one POM, or why it could not be read. The failure is kept too: it
// outlasted the request's own retries, and sending it again would spend the time
// the other artifacts need.
type fetched struct {
	pom pom
	err error
}

// New is a Client with its whole time budget left and nothing read. Neither URL
// is a scanned repository's to choose: a server it named could answer with any
// licence.
func New(centralURL, googleURL string) *Client {
	c := &Client{
		central:    strings.TrimSuffix(centralURL, "/"),
		google:     strings.TrimSuffix(googleURL, "/"),
		retryDelay: time.Second,
		maxAnswer:  maxAnswer,
		budget:     budget,
		left:       budget,
		poms:       map[coordinate]fetched{},
	}
	c.http = &http.Client{Timeout: requestTimeout, CheckRedirect: c.checkRedirect}
	return c
}

// checkRedirect follows a redirect only to one of the two repositories' hosts.
func (c *Client) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("%w: more than %d", errRedirect, maxRedirects)
	}
	for _, base := range []string{c.central, c.google} {
		u, err := url.Parse(base)
		if err == nil && req.URL.Scheme == u.Scheme && req.URL.Host == u.Host {
			return nil
		}
	}
	return fmt.Errorf("%w: it leaves the Maven repositories", errRedirect)
}

// Licence answers the licence declared by module, a `group:artifact`, at version.
// Parents are read only while no POM has declared one.
func (c *Client) Licence(ctx context.Context, module, version string) Answer {
	group, artifact, _ := strings.Cut(module, ":")
	at := coordinate{group, artifact, version}
	seen := map[coordinate]bool{}
	for range maxParents + 1 {
		if !at.valid() {
			return Unreadable{Reason: fmt.Sprintf("%q is not a coordinate a POM can be read by", at)}
		}
		if seen[at] {
			return Unreadable{Reason: fmt.Sprintf("the parent POMs form a cycle at %s", at)}
		}
		seen[at] = true
		p, err := c.pom(ctx, at)
		if errors.Is(err, errNotFound) {
			return Unreadable{Reason: fmt.Sprintf("the POM of %s was not found", at)}
		}
		if errors.Is(err, errCharset) {
			return Unreadable{Reason: fmt.Sprintf("the POM of %s cannot be decoded: %v", at, err)}
		}
		if err != nil {
			return Failed{err}
		}
		if len(p.Licences) > 0 {
			out := Declared{Commented: commented(p.Licences)}
			for _, e := range p.Licences {
				l, err := e.licence()
				if err != nil {
					return Unreadable{Reason: fmt.Sprintf("the POM of %s %v", at, err), Commented: out.Commented}
				}
				out.Licences = append(out.Licences, l)
			}
			return out
		}
		if p.Parent == nil {
			return Unreadable{Reason: fmt.Sprintf("no licence is declared in the POM of %s or a parent of it", module+":"+version)}
		}
		at = coordinate{
			strings.TrimSpace(p.Parent.Group),
			strings.TrimSpace(p.Parent.Artifact),
			strings.TrimSpace(p.Parent.Version),
		}
	}
	return Unreadable{Reason: fmt.Sprintf("no licence is declared within %d parents of %s", maxParents, module+":"+version)}
}

// pom reads one POM, from the repository its group is published to first and
// from the other on a 404. The time it takes comes out of what the client has
// left. A failure is kept unless it is the caller's own cancellation.
func (c *Client) pom(ctx context.Context, at coordinate) (pom, error) {
	if f, ok := c.poms[at]; ok {
		return f.pom, f.err
	}
	bounded, cancel := context.WithTimeout(ctx, c.left)
	defer cancel()
	start := time.Now()

	first, second := c.central, c.google
	if googleFirst(at.group) {
		first, second = second, first
	}
	var f fetched
	f.pom, f.err = c.get(bounded, first+at.route())
	if errors.Is(f.err, errNotFound) {
		f.pom, f.err = c.get(bounded, second+at.route())
	}
	c.left -= time.Since(start)
	if ctx.Err() != nil {
		return f.pom, f.err
	}
	if f.err != nil && !errors.Is(f.err, errNotFound) && bounded.Err() != nil {
		f.err = fmt.Errorf("the Maven time budget of %v was spent: %w", c.budget, f.err)
	}
	c.poms[at] = f
	return f.pom, f.err
}

// googleFirst reports whether a group is one Google's repository publishes.
func googleFirst(group string) bool {
	return strings.HasPrefix(group, "com.android") ||
		strings.HasPrefix(group, "androidx.") ||
		strings.HasPrefix(group, "com.google.android")
}

// get reads the POM at address, asking again after a failure to send the request
// or read its answer, a 429 or a server error, until ctx is done. A refused
// redirect and an answer that is over maxAnswer or does not decode fail at once.
func (c *Client) get(ctx context.Context, address string) (pom, error) {
	delay := c.retryDelay
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return pom{}, err
		}
		status, data, err := c.send(req)
		switch {
		case err != nil:
			if ctx.Err() != nil || errors.Is(err, errRedirect) || attempt == attempts {
				return pom{}, fmt.Errorf("%s: %w (attempt %d)", address, err, attempt)
			}
		case int64(len(data)) > c.maxAnswer:
			return pom{}, fmt.Errorf("%s: the answer is over %d bytes", address, c.maxAnswer)
		case status == http.StatusOK:
			p, err := decode(data)
			if err != nil {
				return pom{}, fmt.Errorf("%s: reading the answer: %w", address, err)
			}
			return p, nil
		case status == http.StatusNotFound:
			return pom{}, errNotFound
		case status != http.StatusTooManyRequests && status < 500 || attempt == attempts:
			return pom{}, fmt.Errorf("%s answered %d (attempt %d)", address, status, attempt)
		}
		select {
		case <-ctx.Done():
			return pom{}, fmt.Errorf("%s: %w (attempt %d)", address, ctx.Err(), attempt)
		case <-time.After(delay):
		}
		delay *= 2
	}
}

// send makes one attempt. data is the body of a 200 alone, cut one byte past
// maxAnswer. An error is one in transport, a refused redirect, or one in reading
// the body.
func (c *Client) send(req *http.Request) (status int, data []byte, err error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusOK {
		data, err = io.ReadAll(io.LimitReader(resp.Body, c.maxAnswer+1))
	}
	return resp.StatusCode, data, err
}

// decode reads a POM. encoding/xml expands no entity a document declares and
// fetches nothing it names. The HTML entities are known because Maven itself
// accepts them in a POM. UTF-16 is told by its first bytes, which encoding/xml
// rejects before it reaches any declared charset.
func decode(data []byte) (pom, error) {
	for _, start := range []string{"\xff\xfe", "\xfe\xff", "<\x00", "\x00<"} {
		if bytes.HasPrefix(data, []byte(start)) {
			return pom{}, fmt.Errorf("%w %q", errCharset, "UTF-16")
		}
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Entity = xml.HTMLEntity
	dec.CharsetReader = func(charset string, in io.Reader) (io.Reader, error) {
		switch strings.ToLower(charset) {
		case "iso-8859-1", "us-ascii":
			return latin1(in)
		}
		return nil, fmt.Errorf("%w %q", errCharset, charset)
	}
	var p pom
	err := dec.Decode(&p)
	return p, err
}

// latin1 is in, whose every byte is the code point of the same number, as UTF-8.
// US-ASCII is its lower half.
func latin1(in io.Reader) (io.Reader, error) {
	data, err := io.ReadAll(in)
	if err != nil {
		return nil, err
	}
	runes := make([]rune, len(data))
	for i, b := range data {
		runes[i] = rune(b)
	}
	return strings.NewReader(string(runes)), nil
}
