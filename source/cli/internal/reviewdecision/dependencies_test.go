package reviewdecision

import (
	"context"
	"errors"
	"strings"
	"testing"

	"lydite/lydite/internal/referral"
)

const (
	pinnedA = "1111111111111111111111111111111111111111"
	pinnedB = "2222222222222222222222222222222222222222"
)

// fakeTags resolves from a fixed table and counts every resolution asked for.
type fakeTags struct {
	table map[string]string
	asked int
}

func (f *fakeTags) ResolveTag(_ context.Context, repository, tag string) (string, error) {
	f.asked++
	if sha, ok := f.table[repository+"@"+tag]; ok {
		return sha, nil
	}
	return "", errors.New("no such tag")
}

// ciWorkflow is a workflow pinning actions/setup-go at ref, with run as its
// last step.
func ciWorkflow(ref, run string) string {
	return "name: ci\non: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n" +
		"      - uses: actions/setup-go@" + ref + "\n      - run: " + run + "\n"
}

// A verified commit-pin bump is measured from both commits and the diff
// between them, and is uses-only; each (repository, tag) pair is resolved
// once however many workflows pin it.
func TestMeasureDependenciesVerifiesAnActionsPinBump(t *testing.T) {
	base, head := ciWorkflow(pinnedA+" # v5.0.0", "make"), ciWorkflow(pinnedB+" # v5.0.1", "make")
	dir, baseSHA := repo(t,
		map[string]string{".github/workflows/ci.yml": base, ".github/workflows/lint.yml": base},
		map[string]string{".github/workflows/ci.yml": head, ".github/workflows/lint.yml": head})
	tags := &fakeTags{table: map[string]string{"actions/setup-go@v5.0.0": pinnedA, "actions/setup-go@v5.0.1": pinnedB}}

	got := measureDependencies(context.Background(), dir, baseSHA, []string{".github/workflows/ci.yml", ".github/workflows/lint.yml"}, tags)
	if len(got) != 2 {
		t.Fatalf("measureDependencies = %+v, want both workflows", got)
	}
	for _, m := range got {
		if m.Unmeasured != "" || !m.UsesOnly || len(m.Delta.Changed) != 1 || m.Delta.Changed[0].Head[0] != "v5.0.1" {
			t.Errorf("%s = %+v, want a verified uses-only patch bump", m.Path, m)
		}
	}
	if tags.asked != 2 {
		t.Errorf("resolved %d times, want each tag once", tags.asked)
	}
}

// A pin that cannot be verified, a workflow edit beside the bump, and a new
// workflow are each unmeasured, and refer under their own kind.
func TestMeasureDependenciesLeavesAnUnverifiableWorkflowUnmeasured(t *testing.T) {
	tags := &fakeTags{table: map[string]string{"actions/setup-go@v5.0.0": pinnedA, "actions/setup-go@v5.0.1": pinnedA}}
	for name, c := range map[string]struct {
		base, head map[string]string
		tags       TagResolver
		want       string
	}{
		"mismatch": {
			map[string]string{".github/workflows/ci.yml": ciWorkflow(pinnedA+" # v5.0.0", "make")},
			map[string]string{".github/workflows/ci.yml": ciWorkflow(pinnedB+" # v5.0.1", "make")},
			tags, "is not the commit v5.0.1 names",
		},
		"nil resolver": {
			map[string]string{".github/workflows/ci.yml": ciWorkflow(pinnedA+" # v5.0.0", "make")},
			map[string]string{".github/workflows/ci.yml": ciWorkflow(pinnedB+" # v5.0.1", "make")},
			nil, "cannot be verified",
		},
		"run edit": {
			map[string]string{".github/workflows/ci.yml": ciWorkflow("v5.0.0", "make")},
			map[string]string{".github/workflows/ci.yml": ciWorkflow("v5.0.1", "make test")},
			nil, "changes lines other than uses:",
		},
		"new workflow": {
			map[string]string{"README.md": "hello"},
			map[string]string{".github/workflows/ci.yml": ciWorkflow("v5.0.0", "make")},
			nil, "changes lines other than uses:",
		},
	} {
		dir, base := repo(t, c.base, c.head)
		got, err := Decide(context.Background(), Input{Dir: dir, Base: base, Tags: c.tags})
		if err != nil {
			t.Fatalf("%s: Decide: %v", name, err)
		}
		if len(got.Dependencies) != 1 || !strings.Contains(got.Dependencies[0].Unmeasured, c.want) || got.Dependencies[0].UsesOnly {
			t.Errorf("%s: dependencies = %+v, want unmeasured with %q", name, got.Dependencies, c.want)
			continue
		}
		var unmeasured bool
		for _, dq := range got.Decision.Disqualifications {
			unmeasured = unmeasured || dq.Kind == referral.DisqualificationDependencyDeltaUnmeasured
		}
		if !unmeasured {
			t.Errorf("%s: disqualifications = %v, want the unmeasured workflow referred", name, kinds(got.Decision))
		}
	}
}

// A workflow in a repository scanned from a subdirectory is still diffed at
// its root-relative path.
func TestMeasureDependenciesDiffsAWorkflowFromASubdirectory(t *testing.T) {
	dir, base := repo(t,
		map[string]string{".github/workflows/ci.yml": ciWorkflow("v5.0.0", "make"), "source/README.md": "x"},
		map[string]string{".github/workflows/ci.yml": ciWorkflow("v5.1.0", "make")})
	got := measureDependencies(context.Background(), dir+"/source", base, []string{".github/workflows/ci.yml"}, nil)
	if len(got) != 1 || got[0].Unmeasured != "" || !got[0].UsesOnly {
		t.Errorf("measureDependencies = %+v, want a uses-only minor bump", got)
	}
}
