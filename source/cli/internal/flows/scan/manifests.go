package scanflow

import (
	"context"

	"lydite/lydite/internal/flow"
	scanstages "lydite/lydite/internal/stages/scan"
)

// ManifestsName is the name of the flow ManifestsChanged runs.
const ManifestsName = "scan-manifests"

// StageDetectManifests is its last stage, after StageResolveDiffBase.
const StageDetectManifests = "detect-manifests"

// ManifestsChanged runs the flow that answers whether the change since
// diffBase touches a dependency manifest.
//
// It is a flow of its own, run before the scan's, because the answer decides
// whether that one runs at all: a dependencies-only scan of a change that
// moves no version provisions no toolchain and writes no document.
func ManifestsChanged(ctx context.Context, dir, diffBase, baseBranch string) (scanstages.DetectManifestsOut, error) {
	f, err := newManifests()
	if err != nil {
		return scanstages.DetectManifestsOut{}, err
	}
	r, err := f.Run(ctx, flow.Inputs{InputDir: dir, InputDiffBase: diffBase, InputBaseBranch: baseBranch})
	if err != nil {
		return scanstages.DetectManifestsOut{}, err
	}
	return flow.Output[scanstages.DetectManifestsOut](r, StageDetectManifests)
}

func newManifests() (*flow.Flow, error) {
	return flow.New(ManifestsName).
		Stage(StageResolveDiffBase, scanstages.ResolveDiffBase).
		With("Dir", flow.FromInput(InputDir)).
		With("DiffBase", flow.FromInput(InputDiffBase)).
		With("BaseBranch", flow.FromInput(InputBaseBranch)).
		Stage(StageDetectManifests, scanstages.DetectManifests).
		With("Dir", flow.FromInput(InputDir)).
		With("BaseSHA", flow.FromStage(StageResolveDiffBase, "SHA")).
		Build()
}
