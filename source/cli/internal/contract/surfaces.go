package contract

// SurfaceComparison is one component's public-API comparison, computed and
// separated from any decision so it can cross a job boundary.
type SurfaceComparison struct {
	Component    string    `json:"component"`
	Dir          string    `json:"dir"`
	Findings     []Finding `json:"findings,omitempty"`
	Uncomputable string    `json:"uncomputable,omitempty"`
	// Skipped names every part of the component the comparison left out
	// because it declares no surface at all — a TypeScript package naming no
	// entry point. It is rendered rather than dropped: a package nothing
	// compared is otherwise indistinguishable from one compared and found
	// clean. Like Findings and Uncomputable it crosses the job boundary as
	// text the compared code could have written, and like them it can only
	// ever add a line to the report, never remove a gate.
	Skipped []string `json:"skipped,omitempty"`
}

// SurfaceDocument is what `review compare` writes and `review --surfaces`
// reads: the merge-base that run resolved, and each opted-in component's raw
// comparison result.
//
// The base travels with the results rather than being re-resolved by the
// reader: origin's default branch can move between two independent
// resolutions of "auto", and a decision computed against a different base
// than the one the comparisons actually ran against would be answering a
// question nobody asked.
type SurfaceDocument struct {
	Base    string              `json:"base"`
	Results []SurfaceComparison `json:"results"`
}
