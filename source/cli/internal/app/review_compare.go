package app

import (
	"context"
	"errors"
	"fmt"

	"go.vipengele.org/cli/spec"

	"lydite/lydite/internal/flow"
	reviewflow "lydite/lydite/internal/flows/review"
)

func newReviewCompareCmd() *spec.Command {
	dir := spec.StringFlag("dir", "root directory whose .lydite/components.yml applies", spec.Default("."))
	base := spec.StringFlag("base", `commit this change is measured against ("auto" resolves the merge-base with the base branch)`,
		spec.Default("auto"))
	baseBranch := spec.StringFlag("base-branch", baseBranchUsage)
	surfacesPath := spec.StringFlag("write-surfaces", "write the raw comparison result to this path")
	return &spec.Command{
		Name:    "compare",
		Summary: "Compare every opted-in component's public API against the merge-base, and write the raw result",
		Description: `Compare every opted-in component's public API against the merge-base, and
write the raw result.

This is the only half of what review decides that runs any of the change's
own code: a Rust component's comparison builds and runs the head tree's own
build.rs and proc-macros. It computes no decision and reads no exemptions —
--write-surfaces names where the raw result goes, for a later
'review --surfaces' in a job that holds the publishing credential this one
need not, and never re-runs this comparison to reach it.`,
		Flags: []spec.Flag{dir, base, baseBranch, surfacesPath},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			path := surfacesPath.Get(inv)
			if path == "" {
				return fmt.Errorf("--write-surfaces names where to write the result")
			}
			compare, err := reviewflow.NewCompare()
			if err != nil {
				return err
			}
			_, err = compare.Run(ctx, reviewflow.CompareParams{
				Dir:        dir.Get(inv),
				Base:       base.Get(inv),
				BaseBranch: baseBranch.Get(inv),
				Toolchains: commandToolchains{inv.Env.Stderr},
				Progress:   inv.Env.Stderr,
				Path:       path,
			}.Inputs())
			return compareError(err)
		},
	}
}

// compareError is a comparison's failure as this command reports it: the
// stage's own error, not the flow's framing of it.
func compareError(err error) error {
	var failed *flow.StageError
	if errors.As(err, &failed) {
		return failed.Err
	}
	return err
}
