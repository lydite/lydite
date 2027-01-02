// Package junit reads the test counts a runner's JUnit XML report holds.
//
// It exists for the quality-history ledger, which records how many tests a
// component ran and how many of them did not pass — numbers no coverage report
// carries, and numbers nothing can recompute once the commit they describe has
// been squashed away.
//
// One reader for every runner, because JUnit is the one report format all of
// them can be made to write: `go test` through the pinned gotestsum, cargo
// nextest through a tool config layered under the repository's own, and vitest
// through its junit reporter. A count parsed from each runner's own human
// output instead would be four parsers of four formats that are each the
// runner's to change without notice.
//
// The same elements answer a second question, for a second reader: what became
// of one named test. The flaky gate asks whether a test the change introduced
// agrees with itself across two runs, which is a comparison of two reports test
// by test rather than of two totals — so ReadOutcomes keeps the names Read has
// no use for, off the same document and by the same rule.
//
// Counts come from the <testcase> elements and never from the summary
// attributes on <testsuites>. Producers disagree about those: nextest omits
// ignored tests from its `tests` attribute while gotestsum includes them, and
// neither records a top-level skipped count at all. An element is a test the
// producer decided to report, and its children say what became of it, which is
// the one part of the format every producer spells the same way.
package junit

import (
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"lydite/lydite/internal/contract"
)

// ReadFile reads the counts one JUnit report holds.
func ReadFile(path string) (contract.Counts, error) {
	f, err := os.Open(path) // #nosec G304 -- the path is one a runner declared it writes to
	if err != nil {
		return contract.Counts{}, err
	}
	defer func() { _ = f.Close() }()
	c, err := Read(f)
	if err != nil {
		return contract.Counts{}, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// ReadFiles sums the counts of the reports at the given slash-separated paths
// under dir. One that cannot be read fails the whole, since the rest would
// count fewer tests than ran.
func ReadFiles(dir string, reports []string) (contract.Counts, error) {
	var sum contract.Counts
	for _, report := range reports {
		c, err := ReadFile(filepath.Join(dir, filepath.FromSlash(report)))
		if err != nil {
			return contract.Counts{}, err
		}
		sum.Total += c.Total
		sum.Failed += c.Failed
		sum.Skipped += c.Skipped
	}
	return sum, nil
}

// Outcome is what a report records became of one test.
//
// Three values and not four: a pass is the absence of a child element saying
// otherwise, which is the one part of the format every producer spells the
// same way, and a test the report does not hold at all is absence from the map
// rather than a value in it. A gate that reads "did this test agree with
// itself" has to tell "it passed" from "nothing ran it", and an Outcome that
// could mean either is what would let it report the second as the first.
type Outcome int

const (
	// Pass is a testcase the producer recorded nothing against.
	Pass Outcome = iota
	// Fail is a failure or an error, which are one outcome here for the
	// reason Counts.Failed folds them: both are a test that did not pass.
	Fail
	// Skip is a test reported without being run.
	Skip
)

// String names the outcome as a report's reader would say it.
func (o Outcome) String() string {
	switch o {
	case Fail:
		return "failed"
	case Skip:
		return "skipped"
	default:
		return "passed"
	}
}

// ReadOutcomesFile reads one JUnit report's per-test outcomes.
func ReadOutcomesFile(path string) (map[string]Outcome, error) {
	f, err := os.Open(path) // #nosec G304 -- the path is one a runner declared it writes to
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	out, err := ReadOutcomes(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

// ReadOutcomes maps each test the report holds to what became of it, by the
// name the producer recorded.
//
// The name alone and not the class beside it, because the caller asking this
// question knows a test by the name `go test -run` matches — the classname is
// the producer's own idea of a suite, an import path for gotestsum and a binary
// for nextest, and a caller holding a package directory cannot derive either.
// A report recording one name twice keeps the worse outcome, Fail over Skip
// over Pass: the two records are a real ambiguity, and resolving it towards the
// outcome that reports rather than the one that stays quiet leaves a caller
// with noise instead of a silence it cannot see.
//
// Subtests are in the map under their own full names — `TestParent/child`
// beside `TestParent` — because they are testcases of their own and dropping
// them would make this reader disagree with Read about what the report holds.
// A parent's own record already aggregates its children, so a caller keyed on
// top-level names reads the aggregate and never has to roll one up.
func ReadOutcomes(r io.Reader) (map[string]Outcome, error) {
	out, _, err := readOutcomes(r, func(_, name string) string { return name })
	return out, err
}

// ClassKey is the key ReadOutcomesByClass records a test under: the classname
// and the name with a NUL between them, which no producer can write into
// either half, so no pair of parts can spell another pair's key.
func ClassKey(classname, name string) string { return classname + "\x00" + name }

// ReadOutcomesByClassFile reads one JUnit report's per-test outcomes, keyed by
// classname and name together.
func ReadOutcomesByClassFile(path string) (map[string]Outcome, error) {
	out, _, err := ReadMixedByClassFile(path)
	return out, err
}

// ReadMixedByClassFile is ReadOutcomesByClassFile, and beside it, for each key
// the report records more than once with differing outcomes, the set of those
// outcomes. The outcome under such a key is the worst of several testcases, so a
// caller that cannot tell them apart does not know whose it is.
func ReadMixedByClassFile(path string) (outcomes map[string]Outcome, mixed map[string]map[Outcome]bool, err error) {
	f, err := os.Open(path) // #nosec G304 -- the path is one a runner declared it writes to
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	outcomes, mixed, err = readOutcomes(f, classKeyOf)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return outcomes, mixed, nil
}

// ReadOutcomesByClass maps each test the report holds to what became of it,
// under ClassKey of the classname and name the producer recorded.
//
// A caller reaches for this rather than ReadOutcomes when a name alone is not
// an identity in the language the report came from. One `go test` process is
// scoped to one package where the compiler forbids two functions with a name,
// so ReadOutcomes cannot collide there; cargo nextest runs every binary in a
// crate in one invocation and vitest every file in a component, and both write
// one report over the lot. nextest-suite.xml records `shared_name` under both
// `nextestprobe::a` and `nextestprobe::b` — two tests in two binaries, which a
// name-keyed map merges into one entry holding the worse of the two. For the
// ledger's totals that merge is harmless, but a gate comparing two runs of a
// named test reads it as one test that disagreed with itself, or worse, lets a
// pass in one binary mask a flake in another.
//
// A classname and name recorded twice resolve the way ReadOutcomes resolves a
// repeated name, and for the same reason: the worse outcome, Fail over Skip
// over Pass. A testcase missing either half is not addressable by a caller
// holding both, and is recorded under neither.
func ReadOutcomesByClass(r io.Reader) (map[string]Outcome, error) {
	out, _, err := readOutcomes(r, classKeyOf)
	return out, err
}

// classKeyOf is ClassKey, or empty for a testcase missing either half.
func classKeyOf(classname, name string) string {
	if classname == "" || name == "" {
		return ""
	}
	return ClassKey(classname, name)
}

// readOutcomes walks the <testcase> elements and records each under the key
// keyOf gives it, empty meaning a case no caller can address. The two readers
// differ only in that key: one document, one bound on what counts as a test's
// outcome, so a fix to either is a fix to both. mixed holds, for each key two
// testcases recorded with differing outcomes, every outcome recorded under it.
func readOutcomes(r io.Reader, keyOf func(classname, name string) string) (out map[string]Outcome, mixed map[string]map[Outcome]bool, err error) {
	dec := xml.NewDecoder(r)
	out, mixed = map[string]Outcome{}, map[string]map[Outcome]bool{}
	// The key of the <testcase> currently open, empty outside one, so that an
	// element named `failure` elsewhere in the document cannot be read as some
	// test's outcome — the bound Read already keeps.
	key := ""
	// What the open <testcase> has recorded so far. It joins out only once the
	// case is whole, because two children of one case are not two cases.
	outcome := Pass
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "testcase":
				key, outcome = keyOf(attr(t, "classname"), attr(t, "name")), Pass
			case "failure", "error":
				outcome = worse(outcome, Fail)
			case "skipped":
				outcome = worse(outcome, Skip)
			}
		case xml.EndElement:
			if t.Name.Local != "testcase" {
				continue
			}
			if key != "" {
				prev, repeated := out[key]
				if repeated && prev != outcome && mixed[key] == nil {
					// Every earlier case under the key recorded prev.
					mixed[key] = map[Outcome]bool{prev: true}
				}
				if set := mixed[key]; set != nil {
					set[outcome] = true
				}
				out[key] = worse(prev, outcome)
			}
			key = ""
		}
	}
	return out, mixed, nil
}

// worse is the worse of two outcomes: Fail over Skip over Pass.
func worse(a, b Outcome) Outcome {
	if rank(a) > rank(b) { // [lydite:exclude_from_mutation][rank is injective over the three outcomes, so a tie only occurs when a == b and both branches return the same value]
		return a
	}
	return b
}

func rank(o Outcome) int {
	switch o {
	case Fail:
		return 2
	case Skip:
		return 1
	default:
		return 0
	}
}

// ReadSuiteTimesFile reads how long each suite in one JUnit report took.
func ReadSuiteTimesFile(path string) (map[string]time.Duration, error) {
	f, err := os.Open(path) // #nosec G304 -- the path is one a runner declared it writes to
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	times, err := ReadSuiteTimes(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return times, nil
}

// ReadSuiteTimes reads the time each <testsuite> records, keyed by its name.
//
// gotestsum writes one suite per package, named by its import path and timed
// as the package's test binary ran — which is what mutation holds a mutant's
// own-package phase against. A suite recording no time at all is left out
// rather than kept as zero: gotestsum writes 0 for a package with no tests and
// for one whose result came from the test cache, and neither is a measurement
// of how long the package takes. A caller that reads absence as "unmeasured"
// then cannot mistake either for a package that runs in no time.
func ReadSuiteTimes(r io.Reader) (map[string]time.Duration, error) {
	dec := xml.NewDecoder(r)
	out := map[string]time.Duration{}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		t, ok := tok.(xml.StartElement)
		if !ok || t.Name.Local != "testsuite" {
			continue
		}
		name, raw := attr(t, "name"), attr(t, "time")
		if name == "" || raw == "" {
			continue
		}
		seconds, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil, fmt.Errorf("suite %q records time %q: %w", name, raw, err)
		}
		if d := time.Duration(seconds * float64(time.Second)); d > 0 {
			out[name] = d
		}
	}
	return out, nil
}

// attr reads one attribute off an element, answering "" for an absent one.
func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// Read counts the tests in a JUnit report.
//
// The document is walked as a token stream rather than unmarshalled into a
// tree, because a report is one line per test and a large suite's is
// megabytes: the counts are three integers whatever the size, and holding the
// whole document to arrive at them would make a repository's own test volume
// the thing that decides whether its ledger entry can be written.
func Read(r io.Reader) (contract.Counts, error) {
	dec := xml.NewDecoder(r)
	var c contract.Counts
	// depth of nesting inside the <testcase> currently open, so that an
	// element named `failure` somewhere else in the document — a producer's
	// own <properties>, or a nested suite's summary — cannot be read as this
	// test's outcome.
	inCase := false
	// One outcome per test. A producer may write several <failure> elements
	// for one testcase (a test that failed and whose teardown then errored),
	// and counting each would report more failures than there were tests.
	counted := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return contract.Counts{}, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "testcase":
				inCase, counted = true, false
				c.Total++
			case "failure", "error":
				if inCase && !counted {
					c.Failed++
					counted = true
				}
			case "skipped":
				if inCase && !counted {
					c.Skipped++
					counted = true
				}
			}
		case xml.EndElement:
			if t.Name.Local == "testcase" {
				inCase = false
			}
		}
	}
	return c, nil
}
