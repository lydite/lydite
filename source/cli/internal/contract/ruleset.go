package contract

// Identity names the ruleset a document or ledger record was measured under.
type Identity struct {
	// Version is the lydite version that measured it.
	Version string `json:"version"`
	// Hash is Digest's answer over the effective ruleset.
	Hash string `json:"hash"`
}
