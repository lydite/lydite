package contract

import (
	"errors"
	"testing"

	"go.vipengele.org/jsonschema"
)

// The generator refuses any type whose JSON form it cannot read off the
// declaration — a custom marshaler, `,string`, an unknown tag option — so a
// wire type that grows one fails here rather than in a stale schema.
func TestTheContractGeneratesASchema(t *testing.T) {
	if _, err := jsonschema.For[Contract](); err != nil {
		var refused *jsonschema.Error
		if errors.As(err, &refused) {
			t.Fatalf("the generator refuses the contract: %v", err)
		}
		t.Fatal(err)
	}
}
