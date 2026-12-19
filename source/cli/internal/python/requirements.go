package python

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const requirementsFile = "requirements.txt"

// comment is pip's own comment rule: a `#` at the start of a line or after
// whitespace, to the end of the line.
var comment = regexp.MustCompile(`(^|\s+)#.*$`)

// requirement is one PEP 508 name, its optional extras, and what follows them.
var requirement = regexp.MustCompile(`^([A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?)\s*(?:\[[^\]]*\])?\s*(.*)$`)

// exactPin is a specifier pinning exactly one version, and nothing else.
var exactPin = regexp.MustCompile(`^==\s*([^=\s,*]+)$`)

// benignOptions are the option lines that change which artifact of a pinned
// version is installed and never which version or from where.
var benignOptions = []string{"--require-hashes", "--prefer-binary", "--pre", "--no-binary", "--only-binary"}

// RequirementsDependencies is every package a `requirements.txt`'s content
// pins, mapped to the versions pinned for it, and the origin of each pin: its
// `--hash` values, sorted, as `hashes=<hash> <hash>`, since those name the
// artifacts pip accepts at that version. A pin with no hash has no origin. A
// source is never part of one: it is spelled as an index option or a URL, VCS
// or path requirement, and every one of those is an error rather than a pin.
//
// Only an exact `==` pin is read. Comments, environment markers and extras
// are dropped; an include (`-r`, `-c`), an index or
// find-links option, an editable, URL, VCS or path requirement, an
// environment-variable reference, and any other specifier are errors, because
// none of them states a version this can prove from the file alone.
func RequirementsDependencies(content []byte) (map[string][]string, map[[2]string]string, error) {
	if err := foreignEncoding(content); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", requirementsFile, err)
	}
	if foreignLineBreak(string(content)) {
		return nil, nil, fmt.Errorf("%s: a line break that pip and this reader count differently", requirementsFile)
	}
	p := newPins()
	for _, l := range logicalLines(string(content)) {
		text := strings.TrimSpace(comment.ReplaceAllString(l.text, ""))
		if text == "" {
			continue
		}
		if err := requirementLine(p, text); err != nil {
			return nil, nil, fmt.Errorf("%s: line %d: %w", requirementsFile, l.number, err)
		}
	}
	versions, origins := p.result()
	return versions, origins, nil
}

// codingDeclaration is pip's own encoding declaration pattern, searched for in
// either of a file's first two lines when that line starts with `#`.
var codingDeclaration = regexp.MustCompile(`coding[:=]\s*([-\w.]+)`)

// utf8Codings are the declared encodings whose decoding of a valid UTF-8 file
// is the bytes this reader splits, lower-cased with `_` read as `-`.
var utf8Codings = []string{"utf-8", "utf8", "ascii", "us-ascii"}

// utf8BOM is the byte-order mark pip reads as a UTF-8 declaration.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// foreignEncoding refuses content pip would decode as something other than
// UTF-8. pip decodes a requirements file before it splits it into lines,
// honouring a byte-order mark and a `coding[:=]` declaration in either of its
// first two `#` lines, and decoding with the installer's locale encoding when
// it finds neither, so a line break or a `#` in another encoding's bytes is
// one this reader's UTF-8 view of the file never sees — latin-1's 0x85 is NEL
// to pip and an invalid byte here, and the UTF-8 bytes C5 85 are `Ņ` here and
// `Å` followed by NEL under a latin-1 locale. Content is read only behind a
// UTF-8 byte-order mark or declaration, or when every byte is ASCII, which
// every locale encoding pip could fall back to decodes alike.
func foreignEncoding(content []byte) error {
	for _, bom := range [][]byte{{0x00, 0x00, 0xFE, 0xFF}, {0xFF, 0xFE}, {0xFE, 0xFF}} {
		if bytes.HasPrefix(content, bom) {
			return fmt.Errorf("a UTF-16 or UTF-32 byte-order mark: pip decodes the file before reading it")
		}
	}
	if !utf8.Valid(content) {
		return fmt.Errorf("content that is not valid UTF-8")
	}
	if bytes.HasPrefix(content, utf8BOM) {
		return nil
	}
	lines := strings.SplitN(string(content), "\n", 3)
	for _, line := range lines[:min(len(lines), 2)] {
		if !strings.HasPrefix(line, "#") {
			continue
		}
		m := codingDeclaration.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if name := strings.ReplaceAll(strings.ToLower(m[1]), "_", "-"); !slices.Contains(utf8Codings, name) {
			return fmt.Errorf("a declared %s encoding: pip decodes the file before reading it", m[1])
		}
		return nil
	}
	if slices.ContainsFunc(content, func(b byte) bool { return b >= 0x80 }) { // [lydite:exclude_from_mutation][valid UTF-8 has no byte below 0xC2 at or above 0x80, so the boundary at 0x80 is unreachable]
		return fmt.Errorf("non-ASCII content with no UTF-8 declaration: pip decodes it with the installer's locale")
	}
	return nil
}

// foreignLineBreak reports whether content holds a line boundary pip's
// str.splitlines ends a line at and logicalLines does not: a lone `\r`, `\v`,
// `\f`, `\x1c`-`\x1e`, NEL, LS or PS. The comment pattern's `.` runs across
// every one of them, so a comment ahead of one would erase the option line pip
// reads after it.
func foreignLineBreak(content string) bool {
	return strings.ContainsAny(content, "\v\f\x1c\x1d\x1e\u0085  ") ||
		strings.Contains(strings.ReplaceAll(content, "\r\n", ""), "\r")
}

type logicalLine struct {
	number int
	text   string
}

// logicalLines is content with every `\`-continued line joined onto the one
// it continues, each numbered by the physical line it starts on. A line whose
// first non-blank character is `#` is a comment pip never continues, so it
// ends the logical line whether or not it ends in `\`.
func logicalLines(content string) []logicalLine {
	var out []logicalLine
	var cur strings.Builder
	start := 0
	for i, line := range strings.Split(content, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if cur.Len() == 0 {
			start = i + 1
		}
		if strings.HasSuffix(line, `\`) && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			cur.WriteString(strings.TrimSuffix(line, `\`) + " ")
			continue
		}
		cur.WriteString(line)
		out = append(out, logicalLine{number: start, text: cur.String()})
		cur.Reset()
	}
	if cur.Len() > 0 {
		out = append(out, logicalLine{number: start, text: cur.String()})
	}
	return out
}

// requirementLine reads one logical line into p. pip splits a line at its
// first token starting with `-`: what precedes it is the requirement, and the
// rest is that requirement's own options.
func requirementLine(p *pins, text string) error {
	if strings.Contains(text, "${") {
		return fmt.Errorf("an environment variable reference cannot be resolved here")
	}
	tokens := strings.Fields(text)
	split := slices.IndexFunc(tokens, func(t string) bool { return strings.HasPrefix(t, "-") })
	if split == 0 {
		return benignOptionLine(tokens)
	}
	if split < 0 { // [lydite:exclude_from_mutation][a split of 0 has already returned above, so the boundary at 0 is unreachable]
		split = len(tokens)
	}
	hashes, err := requirementOptions(tokens[split:])
	if err != nil {
		return err
	}
	spec, _, _ := strings.Cut(strings.Join(tokens[:split], " "), ";")
	spec = strings.TrimSpace(spec)
	if strings.ContainsAny(spec, "@/:") || strings.HasPrefix(spec, ".") {
		return fmt.Errorf("%q is a URL, VCS or path requirement", spec)
	}
	m := requirement.FindStringSubmatch(spec)
	if m == nil {
		return fmt.Errorf("%q names no package", spec)
	}
	pin := exactPin.FindStringSubmatch(strings.TrimSpace(m[2]))
	if pin == nil {
		return fmt.Errorf("%q is not an exact == pin", spec)
	}
	if err := checkVersion(pin[1]); err != nil {
		return fmt.Errorf("%s %w", m[1], err)
	}
	origin := ""
	if len(hashes) > 0 {
		slices.Sort(hashes)
		origin = "hashes=" + strings.Join(hashes, " ")
	}
	p.add(m[1], pin[1], origin)
	return nil
}

// benignOptionLine accepts a line made only of benign options. pip hands every
// token from the first `-` to its option parser, so one benign option ahead of
// an index option does not make the line harmless: every token is checked.
// `--no-binary` and `--only-binary` written without `=` take the next token as
// their argument.
func benignOptionLine(tokens []string) error {
	for i := 0; i < len(tokens); i++ {
		flag, _, hasValue := strings.Cut(tokens[i], "=")
		if !slices.Contains(benignOptions, flag) {
			return fmt.Errorf("option %s pins nothing this can prove", flag)
		}
		if hasValue || (flag != "--no-binary" && flag != "--only-binary") {
			continue
		}
		if i+1 >= len(tokens) || strings.HasPrefix(tokens[i+1], "-") {
			return fmt.Errorf("option %s has no argument", flag)
		}
		i++
	}
	return nil
}

// requirementOptions is the values of a requirement's own `--hash` options,
// written `--hash=<value>` or `--hash <value>`, and refuses every other
// per-requirement option.
func requirementOptions(opts []string) ([]string, error) {
	var hashes []string
	for i := 0; i < len(opts); i++ {
		switch {
		case strings.HasPrefix(opts[i], "--hash="):
			hashes = append(hashes, strings.TrimPrefix(opts[i], "--hash="))
		case opts[i] == "--hash" && i+1 < len(opts):
			i++
			hashes = append(hashes, opts[i])
		default:
			return nil, fmt.Errorf("option %s pins nothing this can prove", opts[i])
		}
	}
	return hashes, nil
}
