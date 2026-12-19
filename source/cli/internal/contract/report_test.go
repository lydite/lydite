package contract

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A history that was never read is a state of its own: the branch is named
// with its state and carries no window, so it cannot read as an empty list.
func TestAnUnreadHistoryIsAStateNotAnEmptyWindow(t *testing.T) {
	r := Report{
		At:      time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		History: map[string]ReportBranch{"main": {State: HistoryNoRef}},
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if !strings.Contains(got, `"main":{"state":"no-ref"}`) {
		t.Fatalf("report = %s", got)
	}
}

// A window with no kept record carries no start, and a truncated one says so.
func TestAWindowWithNoRecordsHasNoStart(t *testing.T) {
	b, err := json.Marshal(Window{Truncated: true, Dropped: 3})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"truncated":true,"kept":0,"dropped":3}`; string(b) != want {
		t.Fatalf("window = %s, want %s", b, want)
	}
}

// An unresolved base names no commit, and its state still travels.
func TestAnUnresolvedComparisonNamesNoCommit(t *testing.T) {
	b, err := json.Marshal(BaseComparison{State: ComparisonUnresolved})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"state":"unresolved"}`; string(b) != want {
		t.Fatalf("comparison = %s, want %s", b, want)
	}
}
