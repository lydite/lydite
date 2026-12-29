package golang

import (
	"context"
	"slices"
	"testing"

	"lydite/lydite/internal/executil"
)

// Check answers for golangci-lint, gosec and govulncheck and CheckAdvisories for
// the advisory check alone, each saying so where its tool cannot be installed: the cancelled
// context and the empty home leave none to run and no way to fetch one.
func TestCheckAdvisoriesIsTheAdvisoryPartOfCheck(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", home)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	names := func(results []executil.Result) []string {
		var out []string
		for _, r := range results {
			out = append(out, r.Name)
			if r.Ok() || (r.Name == GateGovulncheck && (!r.Crashed || r.Detail != r.Err.Error())) {
				t.Errorf("%s = %+v, want the failed install as its detail", r.Name, r)
			}
		}
		return out
	}
	if got, want := names(Check(ctx, t.TempDir(), t.TempDir(), executil.Env{}, "key", nil)), []string{GateGolangciLint, GateGosec, GateGovulncheck}; !slices.Equal(got, want) {
		t.Errorf("Check ran %q, want %q", got, want)
	}
	if got, want := names(CheckAdvisories(ctx, t.TempDir(), executil.Env{}, "key")), []string{GateGovulncheck}; !slices.Equal(got, want) {
		t.Errorf("CheckAdvisories ran %q, want %q", got, want)
	}
}
