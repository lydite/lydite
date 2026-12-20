package reportstages

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"time"

	"lydite/lydite/internal/contract"
)

// DataElementID is the id of the element the page reads its data from, the
// SDK's InlineElementId.
const DataElementID = "lydite-data"

// The SDK's failure kinds a branch that was not read is inlined with.
const (
	failureNoHistory   = "no-history"
	failureUnavailable = "unavailable"
)

// RenderIn is everything the page and its description are rendered from.
type RenderIn struct {
	// At is when the report was taken.
	At time.Time
	// Bundle is the page the data is injected into.
	Bundle []byte
	Commit string
	Branch string
	Base   string
	// Repository is owner/name on github.com, and Head the pull request's
	// head commit; either is empty when unknown.
	Repository string
	Head       string

	Documents    []json.RawMessage
	Measurements json.RawMessage
	Mutants      json.RawMessage
	Read         []string
	Missing      []string

	Branches   map[string]Branch
	Comparison contract.BaseComparison
}

// RenderOut is the page with its data injected, and report.json describing it.
type RenderOut struct {
	Page   []byte
	Report []byte
}

// inline is contract.Inline with the run's documents carried as the opaque
// JSON their owners re-encoded.
type inline struct {
	At         time.Time                        `json:"at"`
	Branch     string                           `json:"branch,omitempty"`
	Repository string                           `json:"repository,omitempty"`
	Head       string                           `json:"head,omitempty"`
	Run        inlineRun                        `json:"run"`
	Branches   map[string]contract.InlineBranch `json:"branches,omitempty"`
	Comparison contract.BaseComparison          `json:"comparison"`
}

type inlineRun struct {
	Commit       string            `json:"commit,omitempty"`
	Documents    []json.RawMessage `json:"documents,omitempty"`
	Measurements json.RawMessage   `json:"measurements,omitempty"`
	Mutants      json.RawMessage   `json:"mutants,omitempty"`
}

// Render renders the page and report.json in memory.
//
// The data is encoded by encoding/json with its HTML escaping on, so no
// inlined string can carry <, >, &, U+2028 or U+2029 into the script element:
// a finding message cannot close the element, open a comment, or end a line
// of the script it sits in.
func Render(_ context.Context, in RenderIn) (RenderOut, error) {
	// With no base known, the checked-out branch's is the only history read,
	// so it is the one a widget reads by default.
	base := in.Base
	if base == "" {
		base = in.Branch
	}
	data := inline{
		At:         in.At,
		Branch:     base,
		Repository: in.Repository,
		Head:       in.Head,
		Run: inlineRun{
			Commit:       in.Commit,
			Documents:    in.Documents,
			Measurements: in.Measurements,
			Mutants:      in.Mutants,
		},
		Comparison: in.Comparison,
	}
	report := contract.Report{
		At:         in.At,
		Branch:     in.Branch,
		Base:       in.Base,
		Commit:     in.Commit,
		Bundle:     bundleIdentity(in.Bundle),
		Documents:  contract.ReportDocuments{Read: in.Read, Missing: in.Missing},
		Comparison: in.Comparison,
	}
	for name, b := range in.Branches {
		if data.Branches == nil {
			data.Branches = map[string]contract.InlineBranch{}
			report.History = map[string]contract.ReportBranch{}
		}
		data.Branches[name] = inlineBranch(b)
		report.History[name] = contract.ReportBranch{State: b.State, Detail: b.Detail, Window: b.Window, Skipped: b.Skipped}
	}

	encoded, err := json.Marshal(data)
	if err != nil {
		return RenderOut{}, err
	}
	page, err := Inject(in.Bundle, encoded)
	if err != nil {
		return RenderOut{}, err
	}
	described, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return RenderOut{}, err
	}
	return RenderOut{Page: page, Report: append(described, '\n')}, nil
}

// inlineBranch is b as the SDK reads it: its sections when the history was
// read, and otherwise only the failure that says why there are none, so the
// page never draws an absent history as an empty one.
func inlineBranch(b Branch) contract.InlineBranch {
	switch b.State {
	case contract.HistoryRead:
		ledger := b.Ledger
		if ledger == nil {
			ledger = []contract.Record{}
		}
		return contract.InlineBranch{Ledger: &ledger, Skipped: b.Skipped, Window: b.Window, Findings: b.Findings}
	case contract.HistoryUnavailable:
		return contract.InlineBranch{Failure: &contract.InlineFailure{Kind: failureUnavailable, Detail: b.Detail}}
	default:
		return contract.InlineBranch{Failure: &contract.InlineFailure{Kind: failureNoHistory, Detail: string(b.State)}}
	}
}

func bundleIdentity(bundle []byte) contract.ReportBundle {
	sum := sha256.Sum256(bundle)
	return contract.ReportBundle{SHA256: hex.EncodeToString(sum[:]), Size: int64(len(bundle))}
}

// Inject writes data into doc as a <script type="application/json"> element
// with id DataElementID, immediately before the first script start tag of the
// document's markup.
//
// It refuses a document that already has an element carrying that id, which
// the page would read instead of this one, and a document with no script start
// tag, which has no script to read the data. data must already be JSON encoded
// with HTML escaping, so it holds nothing that could end the element.
func Inject(doc, data []byte) ([]byte, error) {
	at, err := firstScript(doc)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.Write(doc[:at])
	b.WriteString(`<script type="application/json" id="` + DataElementID + `">`)
	b.Write(data)
	b.WriteString(`</script>`)
	b.Write(doc[at:])
	return b.Bytes(), nil
}

// firstScript tokenises doc as an HTML parser does, as far as finding tags
// needs: comments, doctypes and other markup declarations, end tags, start
// tags with their quoted attribute values, and the text of the elements whose
// content is never markup. It answers the offset of the first script start
// tag, and refuses any element whose id is DataElementID.
//
// Content inside <svg> and <math> is tokenised as HTML, so a CDATA section
// there is read as markup up to its first '>'.
func firstScript(doc []byte) (int, error) {
	first := -1
	i := 0
	for {
		lt := bytes.IndexByte(doc[i:], '<')
		if lt < 0 {
			break
		}
		i += lt
		switch {
		case hasPrefix(doc[i:], "<!--"):
			i = commentEnd(doc, i)
		case i+1 < len(doc) && (doc[i+1] == '!' || doc[i+1] == '?'):
			i = bogusEnd(doc, i+2)
		case i+2 < len(doc) && doc[i+1] == '/' && isLetter(doc[i+2]):
			_, _, i, _ = tag(doc, i+2)
		case i+1 < len(doc) && doc[i+1] == '/':
			i = bogusEnd(doc, i+2)
		case i+1 < len(doc) && isLetter(doc[i+1]):
			name, id, end, complete := tag(doc, i+1)
			if !complete {
				// A tag the document ends inside is no tag at all.
				i = len(doc)
				continue
			}
			if id == DataElementID {
				return 0, fmt.Errorf("the page already has an element with id %q at offset %d, which it would read instead of the report's data", DataElementID, i)
			}
			if name == "script" && first < 0 {
				first = i
			}
			i = contentEnd(doc, end, name)
		default:
			i++
		}
	}
	if first < 0 {
		return 0, errors.New("the page has no script start tag to inject the report's data before")
	}
	return first, nil
}

// rawText are the elements whose content is text up to their own end tag.
// noscript is among them because a browser opening the page runs scripts.
var rawText = map[string]bool{
	"style": true, "textarea": true, "title": true, "xmp": true,
	"iframe": true, "noembed": true, "noframes": true, "noscript": true,
}

// contentEnd is where markup resumes after the start tag of name ending at i:
// at the element's own end tag, which is then read as any other end tag is.
func contentEnd(doc []byte, i int, name string) int {
	switch {
	case name == "script":
		return scriptEnd(doc, i)
	case name == "plaintext":
		return len(doc)
	case rawText[name]:
		for {
			lt := bytes.Index(doc[i:], []byte("</"))
			if lt < 0 {
				return len(doc)
			}
			i += lt
			if endTagAt(doc, i, name) {
				return i
			}
			i++
		}
	default:
		return i
	}
}

// scriptEnd is where a script element's text, starting at i, ends: at its end
// tag. Inside "<!--", a "<script" opens a double-escaped section in which
// "</script" does not end the element, as the HTML tokeniser's script data
// states define.
func scriptEnd(doc []byte, i int) int {
	const (
		normal = iota
		escaped
		doubleEscaped
	)
	state := normal
	for {
		n := bytes.IndexAny(doc[i:], "<-")
		if n < 0 {
			return len(doc)
		}
		i += n
		switch {
		case state != normal && hasPrefix(doc[i:], "-->"):
			state = normal
			i += 3
		case state == normal && hasPrefix(doc[i:], "<!--"):
			// Past "<!" only: the dashes it opens with can close it again,
			// as "<!-->" does.
			state = escaped
			i += 2
		case endTagAt(doc, i, "script"):
			if state != doubleEscaped {
				return i
			}
			state = escaped
			i += len("</script")
		case state == escaped && startTagAt(doc, i, "script"):
			state = doubleEscaped
			i += len("<script")
		default:
			i++
		}
	}
}

// commentEnd is the offset past the comment opening at i, which "-->" or
// "--!>" closes, and "<!-->" and "<!--->" close at once.
func commentEnd(doc []byte, i int) int {
	k := i + len("<!--")
	switch {
	case hasPrefix(doc[k:], ">"):
		return k + 1
	case hasPrefix(doc[k:], "->"):
		return k + 2
	}
	end := len(doc)
	for _, closer := range []string{"-->", "--!>"} {
		if j := bytes.Index(doc[k:], []byte(closer)); j >= 0 {
			end = min(end, k+j+len(closer))
		}
	}
	return end
}

// bogusEnd is the offset past the first '>' at or after i.
func bogusEnd(doc []byte, i int) int {
	if j := bytes.IndexByte(doc[i:], '>'); j >= 0 {
		return i + j + 1
	}
	return len(doc)
}

// tag reads a tag whose name starts at i: its lower-cased name, the value of
// its first id attribute with character references decoded, and the offset
// past its '>'. When the document ends inside the tag, complete is false and
// end is len(doc).
func tag(doc []byte, i int) (name, id string, end int, complete bool) {
	name, i = tagName(doc, i)
	seenID := false
	for {
		i = skip(doc, i, func(c byte) bool { return isSpace(c) || c == '/' })
		if i >= len(doc) {
			return name, id, len(doc), false
		}
		if doc[i] == '>' {
			return name, id, i + 1, true
		}
		var attr, value string
		var closed bool
		attr, i = attrName(doc, i)
		value, i, closed = attrValue(doc, i)
		if !closed {
			return name, id, len(doc), false
		}
		if attr == "id" && !seenID {
			seenID = true
			id = html.UnescapeString(value)
		}
	}
}

// tagName is the lower-cased name starting at i and the offset it ends at.
func tagName(doc []byte, i int) (string, int) {
	end := skip(doc, i, func(c byte) bool { return !isSpace(c) && c != '/' && c != '>' })
	return lower(doc[i:end]), end
}

// attrName is the lower-cased attribute name starting at i and the offset it
// ends at. A name may open with '=', and runs to the next space, '/', '>' or
// '='.
func attrName(doc []byte, i int) (string, int) {
	end := skip(doc, i+1, func(c byte) bool { return !isSpace(c) && c != '/' && c != '>' && c != '=' })
	return lower(doc[i:end]), end
}

// attrValue is the value of the attribute whose name ended at i, and the
// offset it ends at; an attribute with no '=' has the empty value. closed is
// false when the document ends inside the value.
func attrValue(doc []byte, i int) (value string, end int, closed bool) {
	i = skip(doc, i, isSpace)
	if i >= len(doc) || doc[i] != '=' {
		return "", i, true
	}
	i = skip(doc, i+1, isSpace)
	switch {
	case i >= len(doc):
		return "", i, false
	case doc[i] == '"' || doc[i] == '\'':
		j := bytes.IndexByte(doc[i+1:], doc[i])
		if j < 0 {
			return "", i, false
		}
		return string(doc[i+1 : i+1+j]), i + j + 2, true
	case doc[i] == '>':
		return "", i, true
	}
	end = skip(doc, i, func(c byte) bool { return !isSpace(c) && c != '>' })
	return string(doc[i:end]), end, true
}

// skip is the first offset at or after i whose byte is not in the set, or
// len(doc).
func skip(doc []byte, i int, in func(byte) bool) int {
	for i < len(doc) && in(doc[i]) {
		i++
	}
	return i
}

// endTagAt reports whether an end tag for name opens at i.
func endTagAt(doc []byte, i int, name string) bool {
	return hasPrefix(doc[i:], "</") && namedAt(doc, i+2, name)
}

// startTagAt reports whether a start tag for name opens at i.
func startTagAt(doc []byte, i int, name string) bool {
	return hasPrefix(doc[i:], "<") && namedAt(doc, i+1, name)
}

// namedAt reports whether name, in any case, sits at i and is followed by
// what ends a tag name.
func namedAt(doc []byte, i int, name string) bool {
	end := i + len(name)
	if end >= len(doc) || lower(doc[i:end]) != name {
		return false
	}
	return isSpace(doc[end]) || doc[end] == '/' || doc[end] == '>'
}

func hasPrefix(b []byte, prefix string) bool { return bytes.HasPrefix(b, []byte(prefix)) }

func isLetter(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' }

func lower(b []byte) string { return string(bytes.ToLower(b)) }
