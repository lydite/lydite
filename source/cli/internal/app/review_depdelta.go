package app

import (
	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/reviewdecision"
	"lydite/lydite/internal/ui"
)

// gateDependencies labels each manifest's verdict in the report.
const gateDependencies = "dependencies"

// dependencyRow renders a manifest that was compared and found to add nothing.
//
// A manifest that added a package, or could not be measured, is a
// disqualification reviewdecision.Decide already returned, and reaches the
// report as one. A manifest that was compared and added nothing says so under
// its own name: a manifest missing from the report is indistinguishable from
// one nothing was measured over.
func dependencyRow(o reviewdecision.Outcome, status contract.Status) ui.Row {
	return ui.Row{
		Status: status,
		Label:  gateDependencies + "(" + o.Manifest.Path + ")",
		Value:  "no package added against " + shortSHA(o.Base),
	}
}
