package teststages

import (
	"reflect"
	"testing"

	"lydite/lydite/internal/contract"
	"lydite/lydite/internal/crap"
	"lydite/lydite/internal/gitstate"
	testmeasure "lydite/lydite/internal/test/measure"
)

// Only a component this run measured and scored, with something above the
// gate, has a list; a carried one and one with nothing above have none.
func TestCRAPFunctionsListsOnlyAMeasuredComponentWithSomeAboveTheGate(t *testing.T) {
	over := crap.Function{Name: "Parse", File: "a.go", Line: 3, Complexity: 9, Lines: contract.LineCount{Covered: 1, Total: 8}, Value: 30}
	ms := []testmeasure.Measurement{
		{Name: "over", CRAP: crap.Report{Scored: 2, Over: []crap.Function{over}, Worst: 30}},
		{Name: "clean", CRAP: crap.Report{Scored: 2, Worst: 3}},
		{Name: "kept", CRAP: crap.Report{Scored: 2, Over: []crap.Function{over}}},
	}
	record := gitstate.Baseline{"over": {}, "clean": {}, "kept": {}}
	got := crapFunctions(ms, record, map[string]bool{"kept": true})
	want := map[string][]contract.CRAPFunction{"over": {{Name: "Parse", File: "a.go", Line: 3, Complexity: 9, Covered: 1, Total: 8, Score: 30}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("crapFunctions = %+v, want %+v", got, want)
	}
}
