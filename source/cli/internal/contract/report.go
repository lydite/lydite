package contract

import "time"

// HistoryState is what `lydite report` found when it read one branch's
// history. Every way a history can be absent is its own state, so a branch
// with nothing to draw is never mistaken for one whose list is empty.
type HistoryState string

const (
	// HistoryRead is a history that was read; the branch's inlined sections
	// carry it.
	HistoryRead HistoryState = "read"
	// HistoryNoRef is a history ref the repository does not have.
	HistoryNoRef HistoryState = "no-ref"
	// HistoryNoHistory is a ref that exists and holds no records for the
	// branch.
	HistoryNoHistory HistoryState = "no-history"
	// HistoryNotFetched is a ref the checkout did not fetch, so nothing says
	// whether a history exists.
	HistoryNotFetched HistoryState = "not-fetched"
	// HistoryUnavailable is a history that exists and could not be read, an
	// unreadable archive among the causes.
	HistoryUnavailable HistoryState = "unavailable"
)

// HistoryStates is every state a branch's history can be in.
var HistoryStates = []HistoryState{HistoryRead, HistoryNoRef, HistoryNoHistory, HistoryNotFetched, HistoryUnavailable}

// JSONSchemaEnum is the closed set the schema allows a history state to hold.
func (HistoryState) JSONSchemaEnum() []HistoryState { return HistoryStates }

// ComparisonState is what `lydite report` found when it looked for the record
// of the commit the run is compared against. A base with no record is its own
// state, so an absent comparison never reads as one with nothing in it.
type ComparisonState string

const (
	// ComparisonRecorded is a base commit the base branch's history holds a
	// record for.
	ComparisonRecorded ComparisonState = "recorded"
	// ComparisonNoRecord is a base commit resolved locally that the base
	// branch's history holds no record for.
	ComparisonNoRecord ComparisonState = "no-record"
	// ComparisonUnresolved is a base commit the checkout could not resolve
	// without fetching.
	ComparisonUnresolved ComparisonState = "unresolved"
)

// ComparisonStates is every state a comparison can be in.
var ComparisonStates = []ComparisonState{ComparisonRecorded, ComparisonNoRecord, ComparisonUnresolved}

// JSONSchemaEnum is the closed set the schema allows a comparison state to
// hold.
func (ComparisonState) JSONSchemaEnum() []ComparisonState { return ComparisonStates }

// BaseComparison is the base commit a run is compared against, and whether the
// base branch's history records it.
type BaseComparison struct {
	// BaseCommit is absent when State is unresolved.
	BaseCommit string          `json:"base_commit,omitempty"`
	State      ComparisonState `json:"state"`
}

// Window is the part of a branch's ledger a report inlines: a newest suffix
// bounded by a byte budget, so the page can say where its history starts and
// that older records were left out.
type Window struct {
	// Start is the earliest kept record's timestamp, absent when no record
	// was kept.
	Start *time.Time `json:"start,omitempty"`
	// Truncated is whether records older than Start exist and were dropped.
	Truncated bool `json:"truncated"`
	Kept      int  `json:"kept"`
	Dropped   int  `json:"dropped"`
}

// ReportBranch is how one branch's history was read.
type ReportBranch struct {
	State HistoryState `json:"state"`
	// Detail says why a history is unavailable, when it can.
	Detail string `json:"detail,omitempty"`
	// Window is absent unless the history was read.
	Window *Window `json:"window,omitempty"`
	// Skipped is how many ledger lines would not parse.
	Skipped int `json:"skipped,omitempty"`
}

// ReportBundle identifies the bytes of the page's script bundle.
type ReportBundle struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// ReportDocuments is which of a run's report documents were read. A missing
// document is named here and never rendered as an empty one.
type ReportDocuments struct {
	Read    []string `json:"read,omitempty"`
	Missing []string `json:"missing,omitempty"`
}

// Report describes one `lydite report` page: what it was written from, not
// the data it inlines.
type Report struct {
	At time.Time `json:"at"`
	// Branch is the branch the run was on, and Base the one whose history the
	// page reads by default.
	Branch string `json:"branch,omitempty"`
	Base   string `json:"base,omitempty"`
	// Commit is the checked-out HEAD. On a pull_request run that is the
	// synthetic merge commit, which exists on no branch, so a link to a
	// file at it does not resolve there.
	Commit    string                  `json:"commit,omitempty"`
	Bundle    ReportBundle            `json:"bundle"`
	Documents ReportDocuments         `json:"documents"`
	History   map[string]ReportBranch `json:"history,omitempty"`
	// Comparison is the run's base commit and whether it is recorded.
	Comparison BaseComparison `json:"comparison"`
}

// InlineFailure is why the report could not read part of the data it inlines.
// Kind is one of the names the SDK's failure union carries, and RetryAt is
// spelt as that union spells it.
type InlineFailure struct {
	Kind    string `json:"kind"`
	RetryAt string `json:"retryAt,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// InlineRun is the run an inlined report is written from.
type InlineRun struct {
	// Commit is the checked-out HEAD, the synthetic merge commit on a
	// pull_request run. A link to one of the run's files uses Inline.Head,
	// else Commit when the checkout is not a pull-request merge; with
	// neither the file is shown as text.
	Commit       string        `json:"commit,omitempty"`
	Documents    []RunDocument `json:"documents,omitempty"`
	Measurements *Measurements `json:"measurements,omitempty"`
	Mutants      *Mutants      `json:"mutants,omitempty"`
}

// InlineBranch is one branch's history as the report read it. A section that
// is absent is one the report carries none of; Failure is why it could not
// read the branch at all. Ledger is a pointer so a branch that was read but
// kept no records encodes as an empty list, while a branch that was not read
// leaves the key out.
type InlineBranch struct {
	Ledger     *[]Record      `json:"ledger,omitempty"`
	Skipped    int            `json:"skipped,omitempty"`
	Window     *Window        `json:"window,omitempty"`
	Projection []Rollup       `json:"projection,omitempty"`
	Findings   *OpenDocument  `json:"findings,omitempty"`
	Failure    *InlineFailure `json:"failure,omitempty"`
}

// Inline is the data envelope a report page embeds: one run and the history
// of the branches it is read against.
type Inline struct {
	// At is the time everything inlined was read.
	At time.Time `json:"at"`
	// Branch is the base branch whose history a widget reads by default.
	Branch string `json:"branch,omitempty"`
	// Repository is the GitHub repository as owner/name, absent when it
	// cannot be resolved to one on github.com.
	Repository string `json:"repository,omitempty"`
	// Head is the pull request's head commit, absent outside a pull request
	// run.
	Head     string                  `json:"head,omitempty"`
	Run      *InlineRun              `json:"run,omitempty"`
	Branches map[string]InlineBranch `json:"branches,omitempty"`
	// Comparison is the run's base commit and whether Branch's history
	// records it.
	Comparison *BaseComparison `json:"comparison,omitempty"`
}
