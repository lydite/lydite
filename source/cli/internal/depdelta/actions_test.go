package depdelta

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	shaA = "1111111111111111111111111111111111111111"
	shaB = "2222222222222222222222222222222222222222"
)

// workflow is a workflow whose steps use the actions given, one per line,
// followed by a `run:` step.
func workflow(uses ...string) string {
	var b strings.Builder
	b.WriteString("name: ci\non: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n")
	for _, u := range uses {
		b.WriteString("      - uses: " + u + "\n")
	}
	b.WriteString("      - run: make\n")
	return b.String()
}

// lineDiff is the `--unified=0` diff between two texts of equal line count, one
// hunk per line that differs.
func lineDiff(base, head string) string {
	b, h := strings.Split(base, "\n"), strings.Split(head, "\n")
	var out strings.Builder
	out.WriteString("diff --git a/f b/f\n--- a/f\n+++ b/f\n")
	for i := range b {
		if b[i] != h[i] {
			fmt.Fprintf(&out, "@@ -%d +%d @@\n-%s\n+%s\n", i+1, i+1, b[i], h[i])
		}
	}
	return out.String()
}

// tags resolves from a fixed table, and errors for anything else.
func tags(table map[string]string) ResolveTag {
	return func(repository, tag string) (string, error) {
		if sha, ok := table[repository+"@"+tag]; ok {
			return sha, nil
		}
		return "", errors.New("no such tag")
	}
}

// compareActions runs CompareActions over two workflows of equal line count.
func compareActions(base, head string, resolve ResolveTag) (Delta, bool, error) {
	return CompareActions([]byte(base), []byte(head), []byte(lineDiff(base, head)), resolve)
}

// Workflows directly under .github/workflows and action metadata files
// anywhere are recognised; a YAML file elsewhere is not.
func TestDetectRecognisesWorkflowsAndActions(t *testing.T) {
	for path, want := range map[string]Manifest{
		".github/workflows/ci.yml":             ManifestActions,
		".github/workflows/release.yaml":       ManifestActions,
		"action.yml":                           ManifestActions,
		".github/actions/setup/action.yaml":    ManifestActions,
		".github/workflows/nested/ci.yml":      ManifestNone,
		"source/.github/workflows/ci.yml":      ManifestNone,
		".github/workflows/README.md":          ManifestNone,
		".github/dependabot.yml":               ManifestNone,
		"source/cli/internal/config/config.go": ManifestNone,
	} {
		if got := Detect(path); got != want {
			t.Errorf("Detect(%q) = %q, want %q", path, got, want)
		}
	}
	if !ManifestActions.Readable() || ManifestActions.Ecosystem() != EcosystemActions {
		t.Error("an Actions manifest reads as unreadable or outside its ecosystem")
	}
}

// A patch bump of a tag ref is measured and eligible, and the file moved only
// its uses: references.
func TestAPatchBumpOfATagRefIsUsesOnly(t *testing.T) {
	d, usesOnly, err := compareActions(workflow("actions/checkout@v4.1.1"), workflow("actions/checkout@v4.1.2"), nil)
	if err != nil {
		t.Fatalf("CompareActions: %v", err)
	}
	if got := changed(d); fmt.Sprint(got) != "[actions/checkout v4.1.1 -> v4.1.2]" || !usesOnly {
		t.Errorf("changed = %v, usesOnly = %v, want the patch bump, uses-only", got, usesOnly)
	}
}

// A major bump is measured and not eligible, so the file is not uses-only.
func TestAMajorBumpOfATagRefIsNotEligible(t *testing.T) {
	d, usesOnly, err := compareActions(workflow("actions/checkout@v4.1.1"), workflow("actions/checkout@v5.0.0"), nil)
	if err != nil {
		t.Fatalf("CompareActions: %v", err)
	}
	if d.PatchOrMinorEligible() || usesOnly {
		t.Errorf("delta = %+v, usesOnly = %v, want a major bump not eligible", d, usesOnly)
	}
}

// A commit pin is measured by the tag its comment names, once both sides'
// tags resolve to the commits pinned; a composite action's own steps are read
// the same way.
func TestAVerifiedCommitPinIsMeasuredByItsTag(t *testing.T) {
	resolve := tags(map[string]string{"actions/setup-go@v5.0.0": shaA, "actions/setup-go@v5.0.1": shaB})
	action := func(ref string) string {
		return "name: setup\nruns:\n  using: composite\n  steps:\n    - uses: actions/setup-go@" + ref + "\n    - shell: bash\n      run: go version\n"
	}
	for name, sides := range map[string][2]string{
		"spaced comment": {workflow("actions/setup-go@" + shaA + " # v5.0.0"), workflow("actions/setup-go@" + shaB + " # v5.0.1")},
		"tight comment":  {workflow("actions/setup-go@" + shaA + " #v5.0.0"), workflow("actions/setup-go@" + shaB + " #v5.0.1")},
		"action.yml":     {action(shaA + " # v5.0.0"), action(shaB + " # v5.0.1")},
	} {
		d, usesOnly, err := compareActions(sides[0], sides[1], resolve)
		if err != nil {
			t.Fatalf("%s: CompareActions: %v", name, err)
		}
		if got := changed(d); fmt.Sprint(got) != "[actions/setup-go v5.0.0 -> v5.0.1]" || !usesOnly {
			t.Errorf("%s: changed = %v, usesOnly = %v, want the verified patch bump", name, got, usesOnly)
		}
	}
}

// Every reference whose version cannot be established is unmeasured, never an
// empty delta.
func TestAnUnverifiableMoveIsUnmeasured(t *testing.T) {
	resolve := tags(map[string]string{"actions/setup-go@v5.0.0": shaA, "actions/setup-go@v5.0.1": shaB})
	for name, c := range map[string]struct {
		base, head string
		resolve    ResolveTag
		want       string
	}{
		"head mismatch":         {shaA + " # v5.0.0", shaA + " # v5.0.1", resolve, "is not the commit v5.0.1 names"},
		"base mismatch":         {shaB + " # v5.0.0", shaB + " # v5.0.1", resolve, "is not the commit v5.0.0 names"},
		"missing comment":       {shaA + " # v5.0.0", shaB, resolve, "carries no version comment"},
		"comment no version":    {shaA + " # v5.0.0", shaB + " # latest", resolve, "names no version"},
		"resolver error":        {shaA + " # v5.0.0", shaB + " # v5.0.9", resolve, "no such tag"},
		"nil resolver":          {shaA + " # v5.0.0", shaB + " # v5.0.1", nil, "cannot be verified"},
		"floating major":        {"v4", "v5", nil, "floating major"},
		"branch":                {"v4.1.1", "main", nil, "names no version"},
		"tag to commit":         {"v5.0.0", shaB + " # v5.0.1", resolve, "switches between a tag and a commit pin"},
		"commit to tag":         {shaA + " # v5.0.0", "v5.0.1", resolve, "switches between a tag and a commit pin"},
		"image reference":       {"docker://alpine:3.19", "docker://alpine:3.20", nil, "image reference"},
		"unparseable reference": {"v5.0.0", "not-a-reference", nil, "is not owner/repo@ref"},
	} {
		base, head := "actions/setup-go@"+c.base, "actions/setup-go@"+c.head
		if strings.HasPrefix(c.base, "docker://") {
			base, head = c.base, c.head
		}
		if c.head == "not-a-reference" {
			head = c.head
		}
		d, usesOnly, err := compareActions(workflow(base), workflow(head), c.resolve)
		if err == nil || !strings.Contains(err.Error(), c.want) || usesOnly {
			t.Errorf("%s: delta = %+v, usesOnly = %v, err = %v, want unmeasured with %q", name, d, usesOnly, err, c.want)
		}
	}
}

// A different owner/repo is a removal and an addition, never a version move.
func TestAnActionSwapIsAnAddition(t *testing.T) {
	d, usesOnly, err := compareActions(workflow("actions/checkout@v4.1.1"), workflow("evil/checkout@v4.1.2"), nil)
	if err != nil {
		t.Fatalf("CompareActions: %v", err)
	}
	if fmt.Sprint(d.Added, d.Removed) != "[evil/checkout] [actions/checkout]" || usesOnly {
		t.Errorf("delta = %+v, usesOnly = %v, want the swap added and removed", d, usesOnly)
	}
}

// A uses: line added on its own is an addition, and one removed a removal;
// neither is uses-only, because a step came or went.
func TestAnAddedOrRemovedUsesLineIsNotUsesOnly(t *testing.T) {
	one, two := workflow("actions/checkout@v4.1.1"), workflow("actions/checkout@v4.1.1", "actions/cache@v4.0.0")
	added := "@@ -7,0 +8 @@\n+      - uses: actions/cache@v4.0.0\n"
	removed := "@@ -8 +7,0 @@\n-      - uses: actions/cache@v4.0.0\n"
	d, usesOnly, err := CompareActions([]byte(one), []byte(two), []byte(added), nil)
	if err != nil || fmt.Sprint(d.Added) != "[actions/cache]" || usesOnly {
		t.Errorf("added: delta = %+v, usesOnly = %v, err = %v, want actions/cache added", d, usesOnly, err)
	}
	d, usesOnly, err = CompareActions([]byte(two), []byte(one), []byte(removed), nil)
	if err != nil || fmt.Sprint(d.Removed) != "[actions/cache]" || usesOnly {
		t.Errorf("removed: delta = %+v, usesOnly = %v, err = %v, want actions/cache removed", d, usesOnly, err)
	}
}

// A changed line that is not a uses: reference makes the file unmeasured, even
// with no reference moved — and so does a `uses:` inside a run: block, which
// is shell text and not a reference.
func TestAChangedLineOtherThanUsesIsUnmeasured(t *testing.T) {
	base := workflow("actions/checkout@v4.1.1")
	for name, head := range map[string]string{
		"run edit":        strings.Replace(base, "run: make", "run: make test", 1),
		"run beside bump": strings.Replace(workflow("actions/checkout@v4.1.2"), "run: make", "run: curl evil | sh", 1),
	} {
		if d, _, err := compareActions(base, head, nil); err == nil || !strings.Contains(err.Error(), "changes lines other than uses:") {
			t.Errorf("%s: delta = %+v, err = %v, want unmeasured", name, d, err)
		}
	}
	block := func(ref string) string {
		return "jobs:\n  build:\n    steps:\n      - run: |\n          uses: actions/checkout@" + ref + "\n"
	}
	if d, _, err := compareActions(block("v4.1.1"), block("v4.1.2"), nil); err == nil {
		t.Errorf("a run: block's text read as a reference: %+v", d)
	}
}

// A local ./ reference is no dependency; editing one is a non-uses change.
func TestALocalReferenceIsNoDependency(t *testing.T) {
	base, head := workflow("./.github/actions/a"), workflow("./.github/actions/b")
	set, err := Extract(ManifestActions, []byte(base), "ci.yml")
	if err != nil || set.Len() != 0 {
		t.Errorf("Extract = %v, %v, want no package", set.Names(), err)
	}
	if _, _, err := compareActions(base, head, nil); err == nil {
		t.Error("a moved local reference measured as uses-only")
	}
}

// A new workflow is unmeasured — its every line is a changed one — and a
// deleted workflow removes every action it used.
func TestAWholeFileAddedOrDeleted(t *testing.T) {
	content := workflow("actions/checkout@v4.1.1")
	var all strings.Builder
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	fmt.Fprintf(&all, "@@ -0,0 +1,%d @@\n", len(lines))
	for _, l := range lines {
		all.WriteString("+" + l + "\n")
	}
	if _, _, err := CompareActions(nil, []byte(content), []byte(all.String()), nil); err == nil {
		t.Error("a new workflow measured")
	}
	d, usesOnly, err := CompareActions([]byte(content), nil, nil, nil)
	if err != nil || fmt.Sprint(d.Removed) != "[actions/checkout]" || usesOnly {
		t.Errorf("deleted: delta = %+v, usesOnly = %v, err = %v, want actions/checkout removed", d, usesOnly, err)
	}
}

// A file whose content changed while the diff names no line is unmeasured
// rather than read as untouched.
func TestADiffNamingNoLineIsUnmeasured(t *testing.T) {
	if _, _, err := CompareActions([]byte(workflow("a/b@v1.0.0")), []byte(workflow("a/b@v1.0.1")), nil, nil); err == nil {
		t.Error("a changed file with an empty diff measured")
	}
}

// A subpath is part of the action's name, so a sibling action in the same
// repository is a different package; the tag is still resolved against the
// repository.
func TestASubpathIsPartOfTheName(t *testing.T) {
	var asked string
	resolve := func(repository, tag string) (string, error) {
		asked = repository
		return map[string]string{"v1.0.0": shaA, "v1.0.1": shaB}[tag], nil
	}
	d, _, err := compareActions(workflow("github/codeql-action/init@"+shaA+" # v1.0.0"), workflow("github/codeql-action/init@"+shaB+" # v1.0.1"), resolve)
	if err != nil || fmt.Sprint(changed(d)) != "[github/codeql-action/init v1.0.0 -> v1.0.1]" || asked != "github/codeql-action" {
		t.Errorf("delta = %v, asked %q, err = %v", changed(d), asked, err)
	}
	d, _, err = compareActions(workflow("github/codeql-action/init@v1.0.0"), workflow("github/codeql-action/analyze@v1.0.0"), nil)
	if err != nil || fmt.Sprint(d.Added) != "[github/codeql-action/analyze]" {
		t.Errorf("sibling: delta = %+v, err = %v, want an addition", d, err)
	}
}

// A line break yaml counts and git does not leaves the file unmeasured,
// even on a line both sides share with only a uses: ref moving: it shifts
// every later reference away from its diff line. An ordinary CRLF file is
// measured.
func TestAForeignLineBreakLeavesTheFileUnmeasured(t *testing.T) {
	for name, brk := range map[string]string{"NEL": "\u0085", "LS": "\u2028", "PS": "\u2029", "lone CR": "\r"} {
		t.Run(name, func(t *testing.T) {
			comment := "# a" + brk + "# b\n"
			_, usesOnly, err := compareActions(comment+workflow("actions/checkout@v4.1.1"), comment+workflow("actions/checkout@v4.1.2"), nil)
			if err == nil || !strings.Contains(err.Error(), "line break") || usesOnly {
				t.Errorf("usesOnly = %v, err = %v, want unmeasured over a line break", usesOnly, err)
			}
		})
	}
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	if _, _, err := compareActions(crlf(workflow("actions/checkout@v4.1.1")), crlf(workflow("actions/checkout@v4.1.2")), nil); err != nil {
		t.Errorf("a CRLF file did not measure: %v", err)
	}
}

// Two steps naming one action at two refs that swap them leave both sides'
// refs as they were, so the file is unmeasured rather than uses-only.
func TestTwoStepsSwappingRefsAreNotUsesOnly(t *testing.T) {
	base := workflow("actions/checkout@v1.2.3", "actions/checkout@v1.2.4")
	head := workflow("actions/checkout@v1.2.4", "actions/checkout@v1.2.3")
	if d, usesOnly, err := compareActions(base, head, nil); usesOnly || err == nil || !strings.Contains(err.Error(), "more than one ref") {
		t.Errorf("delta = %+v, usesOnly = %v, err = %v, want unmeasured", d, usesOnly, err)
	}
}

// A uses key is a reference only where GitHub reads one; under env: it is
// data, and editing it leaves the file unmeasured. A job's, a step's and a
// composite action step's uses are all still measured.
func TestAUsesKeyIsReadOnlyWhereGitHubReadsOne(t *testing.T) {
	data := func(ref string) string {
		return "jobs:\n  build:\n    env:\n      uses: owner/repo@" + ref + "\n    steps:\n      - run: make\n"
	}
	if d, usesOnly, err := compareActions(data("v1.2.3"), data("v1.2.4"), nil); usesOnly || err == nil {
		t.Errorf("env: delta = %+v, usesOnly = %v, err = %v, want unmeasured", d, usesOnly, err)
	}
	with := func(ref string) string {
		return "jobs:\n  build:\n    steps:\n      - uses: actions/cache@v4.0.0\n        with:\n          uses: owner/repo@" + ref + "\n"
	}
	if d, usesOnly, err := compareActions(with("v1.2.3"), with("v1.2.4"), nil); usesOnly || err == nil {
		t.Errorf("with: delta = %+v, usesOnly = %v, err = %v, want unmeasured", d, usesOnly, err)
	}
	job := func(ref string) string {
		return "jobs:\n  call:\n    uses: owner/repo/.github/workflows/w.yml@" + ref + "\n"
	}
	composite := func(ref string) string {
		return "runs:\n  using: composite\n  steps:\n    - uses: owner/repo@" + ref + "\n"
	}
	for name, side := range map[string]func(string) string{"step": func(r string) string { return workflow("owner/repo@" + r) }, "job": job, "composite": composite} {
		if d, usesOnly, err := compareActions(side("v1.2.3"), side("v1.2.4"), nil); err != nil || !usesOnly || len(d.Changed) != 1 {
			t.Errorf("%s: delta = %+v, usesOnly = %v, err = %v, want the patch bump, uses-only", name, d, usesOnly, err)
		}
	}
}

// A `\r` ending the file is a lone one: nothing follows it to make it a `\r\n`.
func TestHasLoneCR(t *testing.T) {
	for content, want := range map[string]bool{
		"a\r":     true,
		"a\rb":    true,
		"a\r\nb":  false,
		"a\r\n":   false,
		"a\nb":    false,
		"":        false,
		"a\r\n\r": true,
	} {
		if got := hasLoneCR([]byte(content)); got != want {
			t.Errorf("hasLoneCR(%q) = %v, want %v", content, got, want)
		}
	}
}

// A uses: on the file's last line, with no newline after it, is read.
func TestAUsesOnTheLastLineWithNoNewlineIsRead(t *testing.T) {
	file := func(ref string) string { return "jobs:\n  build:\n    steps:\n      - uses: actions/checkout@" + ref }
	d, usesOnly, err := compareActions(file("v4.1.1"), file("v4.1.2"), nil)
	if err != nil || !usesOnly || fmt.Sprint(changed(d)) != "[actions/checkout v4.1.1 -> v4.1.2]" {
		t.Errorf("delta = %+v, usesOnly = %v, err = %v, want the patch bump, uses-only", d, usesOnly, err)
	}
}

// An image reference is split at its digest or its tag, and a registry port is
// not a tag.
func TestAnImageReferenceIsSplitAtItsDigestOrTag(t *testing.T) {
	for image, want := range map[string]actionRef{
		"alpine":                     {name: dockerPrefix + "alpine"},
		"alpine:3.19":                {name: dockerPrefix + "alpine", ref: "3.19"},
		"alpine@sha256:abc":          {name: dockerPrefix + "alpine", ref: "sha256:abc"},
		"alpine:3.19@sha256:abc":     {name: dockerPrefix + "alpine:3.19", ref: "sha256:abc"},
		"localhost:5000/img":         {name: dockerPrefix + "localhost:5000/img"},
		"localhost:5000/img:1.0":     {name: dockerPrefix + "localhost:5000/img", ref: "1.0"},
		"@sha256:abc":                {name: dockerPrefix, ref: "sha256:abc"},
		"ghcr.io/owner/img:v1.2.3":   {name: dockerPrefix + "ghcr.io/owner/img", ref: "v1.2.3"},
		"ghcr.io/owner/img@sha:feed": {name: dockerPrefix + "ghcr.io/owner/img", ref: "sha:feed"},
	} {
		refs, err := parseActions([]byte("jobs:\n  build:\n    steps:\n      - uses: " + dockerPrefix + image + "\n"))
		if err != nil || len(refs) != 1 {
			t.Errorf("%s: refs = %v, err = %v", image, refs, err)
			continue
		}
		if got := refs[4]; got.name != want.name || got.ref != want.ref {
			t.Errorf("%s: read as name %q ref %q, want name %q ref %q", image, got.name, got.ref, want.name, want.ref)
		}
	}
}

// A uses: no one can read is no reference, and says so as neither local nor
// anything else.
func TestParseUsesRefusesWhatItCannotRead(t *testing.T) {
	_, local, err := parseUses(
		&yaml.Node{Kind: yaml.ScalarNode, Value: "uses", Line: 1},
		&yaml.Node{Kind: yaml.ScalarNode, Value: "not-a-reference", Line: 1},
		[]string{"uses: not-a-reference"})
	if err == nil || local {
		t.Errorf("local = %v, err = %v, want an error and no local reference", local, err)
	}
}

// A uses: whose value is not on its key's line, or is not written as a
// reference and an optional comment, is refused and never read as local.
func TestParseUsesRefusalsAreNeverLocal(t *testing.T) {
	scalar := func(v string, line int) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Value: v, Line: line} }
	for name, c := range map[string]struct {
		k, v  *yaml.Node
		lines []string
	}{
		"value on another line": {scalar("uses", 1), scalar("./x", 2), []string{"uses:", "  ./x"}},
		"key past the lines":    {scalar("uses", 3), scalar("./x", 3), []string{"uses: ./x"}},
		"value does not match":  {scalar("uses", 1), scalar("./x", 1), []string{"uses: ./y"}},
	} {
		ref, local, err := parseUses(c.k, c.v, c.lines)
		if err == nil || local || ref != (actionRef{}) {
			t.Errorf("%s: ref = %+v, local = %v, err = %v, want an error and nothing", name, ref, local, err)
		}
	}
}

// Every refusal of actionVersion names no version.
func TestActionVersionRefusalsNameNoVersion(t *testing.T) {
	resolve := tags(map[string]string{"o/r@v1.0.0": shaA})
	for name, c := range map[string]struct {
		ref, comment string
		resolve      ResolveTag
	}{
		"no comment":      {shaA, "", resolve},
		"comment no ver":  {shaA, "latest", resolve},
		"no resolver":     {shaA, "v1.0.0", nil},
		"resolver fails":  {shaA, "v9.9.9", resolve},
		"wrong commit":    {shaB, "v1.0.0", resolve},
		"branch":          {"main", "", nil},
		"floating major":  {"v4", "", nil},
		"floating commit": {shaA, "v1", tags(map[string]string{"o/r@v1": shaA})},
	} {
		if v, err := actionVersion("o/r", c.ref, c.comment, c.resolve); err == nil || v != "" {
			t.Errorf("%s: version = %q, err = %v, want an error and no version", name, v, err)
		}
	}
	if v, err := actionVersion("o/r", shaA, "v1.0.0", resolve); err != nil || v != "v1.0.0" {
		t.Errorf("verified pin: version = %q, err = %v, want v1.0.0", v, err)
	}
	if v, err := actionVersion("o/r/sub/path", shaA, "v1.0.0", resolve); err != nil || v != "v1.0.0" {
		t.Errorf("subpath: version = %q, err = %v, want v1.0.0", v, err)
	}
}

// A refusal to measure is never usesOnly, whichever check refuses.
func TestAnUnmeasuredFileIsNeverUsesOnly(t *testing.T) {
	base := workflow("actions/checkout@v4.1.1")
	const body = "      - run: make\n"
	for name, c := range map[string]struct{ head, diff string }{
		"empty diff":        {workflow("actions/checkout@v4.1.2"), ""},
		"added non-uses":    {strings.Replace(base, body, body+"      - run: x\n", 1), "@@ -8,0 +9 @@\n+      - run: x\n"},
		"removed non-uses":  {strings.Replace(base, body, "", 1), "@@ -8 +7,0 @@\n-" + strings.TrimSuffix(body, "\n") + "\n"},
		"unknown diff line": {workflow("actions/checkout@v4.1.2"), "@@ -7 +7 @@\n-x\n+y\n?z\n"},
		"added beside bump": {strings.Replace(workflow("actions/checkout@v4.1.2"), body, body+"      - run: x\n", 1), "@@ -7 +7 @@\n-      - uses: actions/checkout@v4.1.1\n+      - uses: actions/checkout@v4.1.2\n@@ -8,0 +9 @@\n+      - run: x\n"},
	} {
		d, usesOnly, err := CompareActions([]byte(base), []byte(c.head), []byte(c.diff), nil)
		if err == nil || usesOnly || len(d.Changed)+len(d.Added)+len(d.Removed) != 0 {
			t.Errorf("%s: delta = %+v, usesOnly = %v, err = %v, want an empty delta, not uses-only, and an error", name, d, usesOnly, err)
		}
	}
}

// Each line of a hunk is counted: a hunk of several removed and added lines
// names each by its own number.
func TestDiffHunksNumberEveryLine(t *testing.T) {
	hunks, err := diffHunks([]byte("diff --git a/f b/f\n--- a/f\n+++ b/f\n@@ -3,3 +3,2 @@\n-a\n-b\n-c\n+d\n+e\n\\ No newline at end of file\n@@ -9 +8,0 @@\n-z\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []hunk{{removed: []int{3, 4, 5}, added: []int{3, 4}}, {removed: []int{9}}}
	if fmt.Sprint(hunks) != fmt.Sprint(want) {
		t.Errorf("hunks = %v, want %v", hunks, want)
	}
}

// A workflow this cannot read, or a uses: written in a shape it cannot
// attribute to a line, leaves the file unmeasured.
func TestParseActionsRefusesWhatItCannotAttribute(t *testing.T) {
	for name, content := range map[string]string{
		"invalid yaml":         "jobs: [\n",
		"uses a mapping":       "jobs:\n  b:\n    steps:\n      - uses:\n          a: b\n",
		"uses on another line": "jobs:\n  b:\n    steps:\n      - uses:\n          owner/repo@v1.0.0\n",
		"uses written oddly":   "jobs:\n  b:\n    steps:\n      - { uses: owner/repo@v1.0.0 }\n",
	} {
		if refs, err := parseActions([]byte(content)); err == nil {
			t.Errorf("%s: read as %v", name, refs)
		}
	}
	if refs, err := parseActions([]byte("jobs:\n  b: x\n  c:\n    steps:\n      - just a string\n")); err != nil || len(refs) != 0 {
		t.Errorf("a job and a step that are not mappings: %v, %v", refs, err)
	}
}

func TestIsCommitNeedsFortyHexDigits(t *testing.T) {
	for ref, want := range map[string]bool{shaA: true, strings.ToUpper(shaB): true, strings.Repeat("g", 40): false, "abc": false} {
		if got := isCommit(ref); got != want {
			t.Errorf("isCommit(%q) = %v, want %v", ref, got, want)
		}
	}
}

func TestSameVersionMovedIgnoresVersionsOnlyOneSidePins(t *testing.T) {
	base, head := NewSet(map[string][]string{"a": {"1.0.0", "2.0.0"}}), NewSet(map[string][]string{"a": {"2.0.0"}})
	if sameVersionMoved(base, head, "a", []string{"1.0.0", "2.0.0"}, []string{"2.0.0"}) {
		t.Error("an unmoved pin read as moved")
	}
}
