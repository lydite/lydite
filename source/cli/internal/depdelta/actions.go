package depdelta

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// ResolveTag is the commit a tag names in a hosted repository ("owner/name").
// A tag that cannot be resolved is an error, never an empty commit.
type ResolveTag func(repository, tag string) (string, error)

// actionRef is one `uses:` reference to a hosted action or a container image.
type actionRef struct {
	// name is the action as the reference spells it, `owner/repo` or
	// `owner/repo/path`, or `docker://image`. A path inside a repository is
	// part of the name, so `owner/repo/setup` and `owner/repo` are two
	// packages: each is its own action, and an action replaced by a sibling
	// in the same repository is not a version move.
	name string
	// ref is what follows the `@`: a tag, a branch or a commit. For an image
	// it is the tag or digest.
	ref string
	// comment is the first token of the line's trailing comment, empty when
	// there is none.
	comment string
	// lead is the line's text up to the `uses:` key: its indentation, and the
	// `- ` opening a sequence item when it has one.
	lead string
}

// dockerPrefix marks a `uses:` reference to a container image rather than an
// action.
const dockerPrefix = "docker://"

// commentSep joins a reference's ref and its trailing comment into the one
// version string a Set holds for it.
const commentSep = " # "

var (
	// usesLine is a line holding a `uses:` key with its value and nothing but
	// an optional trailing comment.
	usesLine = regexp.MustCompile(`^(\s*(?:-\s+)?)uses:\s+(?:"([^"]*)"|'([^']*)'|([^\s"'#]\S*))(?:\s+#(.*))?\s*$`)
	// hostedAction is `owner/repo[/path]@ref`.
	hostedAction = regexp.MustCompile(`^([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+(?:/[^@\s]+)?)@([^@\s]+)$`)
	// hunkHeader is a unified diff's hunk header, read for each side's first
	// line number.
	hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)
)

// parseActions is every `uses:` reference a workflow or action metadata file
// names where GitHub reads one, keyed by the line it sits on. A local `./` reference is no
// dependency and is left out, and nil content is a file that is not there.
//
// The structure comes from a YAML parse, so a `uses:` inside a `run:` block is
// text and not a reference; the comment comes from the line itself. A `uses:`
// key whose line is anything but the key, its value and a trailing comment is
// an error: a reference written some other way is one whose changed lines
// this cannot attribute.
func parseActions(content []byte) (map[int]actionRef, error) {
	// yaml.v3 counts a lone \r, NEL, LS and PS as line breaks and git does not,
	// so one of them shifts every later reference away from its diff line.
	if strings.ContainsAny(string(content), "\u0085\u2028\u2029") || hasLoneCR(content) {
		return nil, errors.New("a line break that yaml and git count differently")
	}
	refs := map[int]actionRef{}
	lines := strings.Split(string(content), "\n")
	dec := yaml.NewDecoder(bytes.NewReader(content))
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return refs, nil
		}
		if err != nil {
			return nil, err
		}
		if err := collectUses(&doc, lines, refs); err != nil {
			return nil, err
		}
	}
}

// hasLoneCR reports a `\r` that does not start a `\r\n`.
func hasLoneCR(content []byte) bool {
	for i, c := range content {
		if c == '\r' && (i+1 == len(content) || content[i+1] != '\n') {
			return true
		}
	}
	return false
}

// collectUses adds every `uses:` reference in one document to refs, read
// only where GitHub reads one: a workflow's `jobs.<id>.uses` and
// `jobs.<id>.steps[*].uses`, and an action metadata file's
// `runs.steps[*].uses`. A `uses` key anywhere else — under `env:` or `with:` —
// is data, so a line holding one is not a reference and an edit to it leaves
// the file unmeasured.
func collectUses(doc *yaml.Node, lines []string, refs map[int]actionRef) error {
	root := doc
	if root.Kind == yaml.DocumentNode && len(root.Content) == 1 {
		root = root.Content[0]
	}
	var owners []*yaml.Node
	if jobs := mappingValue(root, "jobs"); jobs != nil && jobs.Kind == yaml.MappingNode {
		for i := 1; i < len(jobs.Content); i += 2 { // [lydite:exclude_from_mutation][a mapping node holds key/value pairs, so Content is even-length and the odd i never equals len]
			job := jobs.Content[i]
			owners = append(owners, job)
			owners = append(owners, sequenceItems(mappingValue(job, "steps"))...)
		}
	}
	owners = append(owners, sequenceItems(mappingValue(mappingValue(root, "runs"), "steps"))...)
	for _, o := range owners {
		if o.Kind != yaml.MappingNode {
			continue
		}
		for i := 0; i+1 < len(o.Content); i += 2 { // [lydite:exclude_from_mutation][a mapping node holds key/value pairs, so Content is even-length and i+1 never equals len]
			k, v := o.Content[i], o.Content[i+1]
			if k.Kind != yaml.ScalarNode || k.Value != "uses" {
				continue
			}
			ref, local, err := parseUses(k, v, lines)
			if err != nil {
				return err
			}
			if !local {
				refs[k.Line] = ref
			}
		}
	}
	return nil
}

// mappingValue is the value under key in a mapping, nil when n is not a
// mapping or has no such key.
func mappingValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 { // [lydite:exclude_from_mutation][a mapping node holds key/value pairs, so Content is even-length and i+1 never equals len]
		if k := n.Content[i]; k.Kind == yaml.ScalarNode && k.Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// sequenceItems is a sequence's items, nil when n is not a sequence.
func sequenceItems(n *yaml.Node) []*yaml.Node {
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	return n.Content
}

// parseUses reads one `uses:` key and its value, and reports a local `./`
// reference rather than reading it.
func parseUses(k, v *yaml.Node, lines []string) (actionRef, bool, error) {
	if v.Kind != yaml.ScalarNode || v.Line != k.Line || k.Line > len(lines) {
		return actionRef{}, false, fmt.Errorf("line %d: uses: is not a reference on its key's own line", k.Line)
	}
	m := usesLine.FindStringSubmatch(strings.TrimSuffix(lines[k.Line-1], "\r"))
	if m == nil || m[2]+m[3]+m[4] != v.Value {
		return actionRef{}, false, fmt.Errorf("line %d: uses: is not written as a reference and an optional comment", k.Line)
	}
	value := v.Value
	if strings.HasPrefix(value, "./") {
		return actionRef{}, true, nil
	}
	ref := actionRef{lead: m[1]}
	if fields := strings.Fields(m[5]); len(fields) > 0 {
		ref.comment = fields[0]
	}
	if image, ok := strings.CutPrefix(value, dockerPrefix); ok {
		ref.name, ref.ref = dockerPrefix+image, ""
		if i := strings.Index(image, "@"); i >= 0 {
			ref.name, ref.ref = dockerPrefix+image[:i], image[i+1:]
		} else if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
			ref.name, ref.ref = dockerPrefix+image[:i], image[i+1:]
		}
		return ref, false, nil
	}
	a := hostedAction.FindStringSubmatch(value)
	if a == nil {
		return actionRef{}, false, fmt.Errorf("line %d: %q is not owner/repo@ref", k.Line, value)
	}
	ref.name, ref.ref = a[1], a[2]
	return ref, false, nil
}

// actionSet is the references as a Set: each action at every ref it is named
// at, each ref carrying its trailing comment, so one commit named under two
// different version comments is two pins and not one.
func actionSet(refs map[int]actionRef) Set {
	versions := map[string][]string{}
	for _, r := range refs {
		v := r.ref
		if r.comment != "" {
			v += commentSep + r.comment
		}
		versions[r.name] = append(versions[r.name], v)
	}
	return NewSet(versions)
}

// CompareActions is what a change did to the actions one workflow or action
// metadata file uses, and whether it moved versions and nothing else.
//
// base and head are the file at the merge-base and at HEAD, nil for a side
// that does not have it. diff is `git diff --unified=0` between the two, read
// for the lines the change touched.
//
// The file is unmeasured — an error, never an empty delta — when any changed
// line is not a `uses:` reference: a workflow edit beside a version bump is
// not something a dependency comparison can say is routine, and a reference
// this misread would otherwise read as one the change did not touch. A file
// HEAD deletes is measured as removing every action it used, since nothing it
// lost can run.
//
// An action named at both sides at a different ref is measured by its version:
//
//   - a tag ref is its own version, and a branch or a bare major (`v4`) is
//     unmeasured, since neither says which release runs;
//   - a commit pin's version is the tag its trailing comment names, verified
//     by resolving that tag through resolve and requiring the pinned commit;
//     no comment, a comment naming no version, no resolve, a resolution that
//     fails or a commit that differs are all unmeasured;
//   - a switch between a tag and a commit pin, an image reference, and an
//     action named at more than one ref on a side are unmeasured.
//
// An action named at more than one ref on a side is unmeasured whenever a
// changed line names it, whether or not its set of refs moved: two steps
// swapping their refs leave both sets as they were.
//
// An action named only at HEAD is Added and one named only at the merge-base
// Removed, as in every other manifest.
//
// usesOnly is true exactly when the file measured, exists at both sides, adds
// and removes no action, every change replaces `uses:` lines one for one with
// lines naming the same action under the same indentation, and every moved
// version is patch-or-minor eligible.
func CompareActions(base, head, diff []byte, resolve ResolveTag) (d Delta, usesOnly bool, err error) {
	baseRefs, err := parseActions(base)
	if err != nil {
		return Delta{}, false, fmt.Errorf("at the merge-base: %w", err)
	}
	headRefs, err := parseActions(head)
	if err != nil {
		return Delta{}, false, fmt.Errorf("at HEAD: %w", err)
	}
	if head == nil {
		return Compare(actionSet(baseRefs), Set{}), false, nil
	}

	hunks, err := diffHunks(diff)
	if err != nil {
		return Delta{}, false, err
	}
	if len(hunks) == 0 && !bytes.Equal(base, head) {
		return Delta{}, false, errors.New("the diff names no changed line in a file that changed")
	}
	usesOnly = base != nil
	baseSet, headSet := actionSet(baseRefs), actionSet(headRefs)
	for _, h := range hunks {
		for _, l := range h.removed {
			if _, ok := baseRefs[l]; !ok {
				return Delta{}, false, fmt.Errorf("changes lines other than uses: references (line %d at the merge-base)", l)
			}
		}
		for _, l := range h.added {
			if _, ok := headRefs[l]; !ok {
				return Delta{}, false, fmt.Errorf("changes lines other than uses: references (line %d at HEAD)", l)
			}
		}
		// Which of an action's several refs a line moved to which is not
		// something either side's set of refs says: two steps swapping their
		// refs leave both sets as they were.
		for _, r := range touched(h, baseRefs, headRefs) {
			if len(baseSet.Versions(r)) > 1 || len(headSet.Versions(r)) > 1 {
				return Delta{}, false, fmt.Errorf("%s is named at more than one ref on a side", r)
			}
		}
		if len(h.removed) != len(h.added) {
			usesOnly = false
			continue
		}
		for i := range h.removed {
			b, a := baseRefs[h.removed[i]], headRefs[h.added[i]]
			if b.lead != a.lead || b.name != a.name {
				usesOnly = false
			}
		}
	}

	raw := Compare(baseSet, headSet)
	d = Delta{Added: raw.Added, Removed: raw.Removed}
	for _, c := range raw.Changed {
		moved, err := measureAction(c, resolve)
		if err != nil {
			return Delta{}, false, err
		}
		d.Changed = append(d.Changed, moved)
	}
	usesOnly = usesOnly && len(d.Added) == 0 && len(d.Removed) == 0 && d.PatchOrMinorEligible()
	return d, usesOnly, nil
}

// touched is every action a hunk's removed or added lines name.
func touched(h hunk, baseRefs, headRefs map[int]actionRef) []string {
	var names []string
	for _, l := range h.removed {
		names = append(names, baseRefs[l].name)
	}
	for _, l := range h.added {
		names = append(names, headRefs[l].name)
	}
	return names
}

// measureAction is one action's move as the versions it names, its refs kept
// as the origins.
func measureAction(c Change, resolve ResolveTag) (Change, error) {
	if len(c.Base) != 1 || len(c.Head) != 1 {
		return Change{}, fmt.Errorf("%s is named at more than one ref on a side", c.Name)
	}
	if strings.HasPrefix(c.Name, dockerPrefix) {
		return Change{}, fmt.Errorf("%s is an image reference, which names no version to compare", c.Name)
	}
	baseRef, baseComment, _ := strings.Cut(c.Base[0], commentSep)
	headRef, headComment, _ := strings.Cut(c.Head[0], commentSep)
	if isCommit(baseRef) != isCommit(headRef) {
		return Change{}, fmt.Errorf("%s switches between a tag and a commit pin (%s to %s)", c.Name, baseRef, headRef)
	}
	baseVersion, err := actionVersion(c.Name, baseRef, baseComment, resolve)
	if err != nil {
		return Change{}, err
	}
	headVersion, err := actionVersion(c.Name, headRef, headComment, resolve)
	if err != nil {
		return Change{}, err
	}
	return Change{Name: c.Name, Base: []string{baseVersion}, Head: []string{headVersion}, BaseOrigin: baseRef, HeadOrigin: headRef}, nil
}

// actionVersion is the release one reference runs: its own tag, or the tag a
// commit pin's comment names once that tag is verified to resolve to the
// pinned commit.
func actionVersion(name, ref, comment string, resolve ResolveTag) (string, error) {
	tag := ref
	if isCommit(ref) {
		switch {
		case comment == "":
			return "", fmt.Errorf("%s@%s carries no version comment to verify the pin against", name, ref)
		case !versionLike(comment):
			return "", fmt.Errorf("%s@%s's comment %q names no version", name, ref, comment)
		case resolve == nil:
			return "", fmt.Errorf("%s@%s cannot be verified: nothing resolves %s's tags", name, ref, comment)
		}
		repository := strings.Join(strings.SplitN(name, "/", 3)[:2], "/")
		sha, err := resolve(repository, comment)
		if err != nil {
			return "", fmt.Errorf("%s@%s: resolving %s: %w", name, ref, comment, err)
		}
		if !strings.EqualFold(sha, ref) {
			return "", fmt.Errorf("%s@%s is not the commit %s names (%s)", name, ref, comment, sha)
		}
		tag = comment
	}
	v, ok := canonical(tag)
	switch {
	case !ok:
		return "", fmt.Errorf("%s@%s names no version", name, tag)
	case !strings.Contains(v, "."):
		return "", fmt.Errorf("%s@%s is a floating major, which names no one release", name, tag)
	}
	return tag, nil
}

// versionLike reports whether a comment's token reads as a version.
func versionLike(s string) bool {
	_, ok := canonical(s)
	return ok
}

// isCommit reports whether a ref is a full commit SHA.
func isCommit(ref string) bool {
	if len(ref) != 40 {
		return false
	}
	for _, r := range ref {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

// hunk is one hunk of a `--unified=0` diff: the merge-base's lines it removes
// and HEAD's lines it adds, by line number.
type hunk struct{ removed, added []int }

// diffHunks reads a `--unified=0` diff of one file. Anything before the first
// hunk is the diff's header; inside a hunk, a line that is neither removed,
// added nor git's no-newline marker is an error rather than skipped.
func diffHunks(diff []byte) ([]hunk, error) {
	var out []hunk
	var oldLine, newLine int
	for _, line := range strings.Split(string(diff), "\n") {
		if m := hunkHeader.FindStringSubmatch(line); m != nil {
			oldLine, _ = strconv.Atoi(m[1])
			newLine, _ = strconv.Atoi(m[2])
			out = append(out, hunk{})
			continue
		}
		if len(out) == 0 || line == "" {
			continue
		}
		h := &out[len(out)-1]
		switch line[0] {
		case '-':
			h.removed = append(h.removed, oldLine)
			oldLine++
		case '+':
			h.added = append(h.added, newLine)
			newLine++
		case '\\':
		default:
			return nil, fmt.Errorf("unexpected line in the diff: %q", line)
		}
	}
	return out, nil
}
