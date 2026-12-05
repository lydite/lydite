package contract

import "testing"

func TestLineCountPercent(t *testing.T) {
	if got := (LineCount{}).Percent(); got != 0 {
		t.Errorf("empty count Percent = %v, want 0", got)
	}
	if got := (LineCount{Covered: 1, Total: 4}).Percent(); got != 25 {
		t.Errorf("Percent = %v, want 25", got)
	}
}
