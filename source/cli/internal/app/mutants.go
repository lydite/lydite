package app

import (
	"os"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/mutation"
)

// mutantsName is the file a mutation run writes its counts to, inside the
// reports directory.
const mutantsName = mutation.CountsFileName

// writeMutants saves the document beside the run's report.
//
// Unconditionally, exactly as saveDocument writes the report: a measurement
// that reaches the recording step only when somebody remembered a flag records
// nothing when they forget.
func writeMutants(root string, doc contract.Mutants) error {
	dir := reportsDir(root)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	ignoreReports(dir)
	return mutation.WriteCounts(dir, doc)
}

// readMutants loads one run's counts from a reports directory.
func readMutants(dir string) (contract.Mutants, error) {
	return mutation.ReadCounts(dir)
}

// foldMutants merges the documents of a sharded run into one.
//
// A component any shard left incomplete is folded into IncompleteComponents,
// never into Components, and Components is all a recording reads: a partial
// count reaches the quality history by no route, however many shards finished.
func foldMutants(docs []contract.Mutants) (contract.Mutants, error) {
	return mutation.FoldCounts(docs)
}
