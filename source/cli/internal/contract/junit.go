package contract

// Counts is what became of one report's tests.
//
// Three numbers rather than a pass count, because passing is the one of the
// four that is derivable: Total − Failed − Skipped. Storing it as well would
// give a reader two quantities free to disagree.
type Counts struct {
	// Total is how many tests the report holds.
	Total int `json:"total"`
	// Failed is how many of them the producer recorded a failure or an error
	// against. The two are one number here: JUnit's distinction is between a
	// test that asserted and lost and one that died before it could, and both
	// are a test that did not pass.
	Failed int `json:"failed"`
	// Skipped is how many were reported without being run.
	Skipped int `json:"skipped"`
}

// Empty reports whether the report held no test at all.
//
// A report with no tests is not a component that passed everything; it is far
// more likely a runner that collected nothing, so a caller records it as
// unmeasured rather than as a run of nought tests.
func (c Counts) Empty() bool { return c.Total == 0 }
