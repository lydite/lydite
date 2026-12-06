package contract

import (
	"testing"

	"go.vipengele.org/jsonschema/schematest"
)

// The committed schema is generated from Contract, so a json tag changed
// without regenerating it fails here. JSONSCHEMA_UPDATE=1 go test
// ./internal/contract rewrites the file.
func TestTheCommittedSchemaMatchesTheContract(t *testing.T) {
	schematest.Assert[Contract](t, "../../schema/v0/lydite.schema.json")
}
