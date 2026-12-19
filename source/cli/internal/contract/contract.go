package contract

// Contract is the aggregate root of the published schema: one field per
// document lydite writes, so the schema is one file whose shared types are
// each defined once.
//
// Nothing writes or reads a Contract. A consumer validates a document against
// the definition its field names, never against this object, so the root's own
// required fields constrain nothing that exists on disk.
type Contract struct {
	// Record is one line of a ledger partition: an entry recording a commit's
	// scalars, or a gap saying records are missing.
	Record Record `json:"record"`
	// Rollup is one row of the ledger's daily projection of a branch.
	Rollup Rollup `json:"rollup"`
	// OpenFindings is one part of a branch's open-findings snapshot.
	OpenFindings OpenDocument `json:"open_findings"`
	// Run is the report document every command writes: `scan.json`,
	// `test.json`, and any command's `--json` output.
	Run RunDocument `json:"run"`
	// Measurements is `measurements.json`, what a test run measured.
	Measurements Measurements `json:"measurements"`
	// Mutants is `mutants.json`, what a mutation run made of its mutants.
	Mutants Mutants `json:"mutants"`
	// ThreadOps is the hand-off `lydite threads` writes to the path `--ops`
	// names: everything one run changes about a pull request's threads.
	ThreadOps ThreadOps `json:"thread_ops"`
	// Surfaces is the hand-off `review compare` writes and `review
	// --surfaces` reads: each opted-in component's public-API comparison.
	Surfaces SurfaceDocument `json:"surfaces"`
	// Report describes one `lydite report` page: its window, bundle, which
	// documents it read and the state of each branch's history.
	Report Report `json:"report"`
	// Inline is the data envelope a report page embeds.
	Inline Inline `json:"inline"`
}
