// Package ruleset names the rules a report was measured under.
//
// A Ruleset identity is the lydite version together with a digest of the
// effective ruleset: the configuration as parsed (defaults applied), the
// component declaration, and the tool pins. None of them is read from the
// environment, so two runs over the same tree under the same binary agree on
// the identity wherever they run.
package ruleset

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"slices"
)

// tag opens every digest, so a digest of a different shape can never equal
// one of this shape.
const tag = "lydite-ruleset-v1"

// Identity names the ruleset a document or ledger record was measured under.
type Identity struct {
	// Version is the lydite version that measured it.
	Version string `json:"version"`
	// Hash is Digest's answer over the effective ruleset.
	Hash string `json:"hash"`
}

// Digest hashes the effective ruleset and returns it as `sha256:<hex>`.
//
// config and components are marshalled as JSON, which writes map keys in
// sorted order, so the order a map was filled in never moves the digest. Every
// section, and every pin's key and value, is length-framed as `<len>:<bytes>`,
// so bytes cannot move across a boundary — from config into components, or
// from a pin's key into its value — and leave the digest unchanged.
//
// An error names only the input that failed. A component declaration's env:
// values can hold secrets, so neither the marshalled content nor the
// encoder's own error, which may describe a value, reaches the error text.
func Digest(config, components any, pins map[string]string) (string, error) {
	configJSON, err := json.Marshal(config)
	if err != nil {
		return "", errors.New("ruleset: marshalling config")
	}
	componentsJSON, err := json.Marshal(components)
	if err != nil {
		return "", errors.New("ruleset: marshalling components")
	}

	h := sha256.New()
	frame(h, []byte(tag))
	frame(h, configJSON)
	frame(h, componentsJSON)

	keys := make([]string, 0, len(pins))
	for k := range pins {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var block []byte
	for _, k := range keys {
		block = appendFrame(block, []byte(k))
		block = appendFrame(block, []byte(pins[k]))
	}
	frame(h, block)

	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// frame writes b to h as `<len>:<bytes>`.
func frame(h hash.Hash, b []byte) {
	// hash.Hash's Write never returns an error.
	_, _ = h.Write(appendFrame(nil, b))
}

// appendFrame appends b to dst as `<len>:<bytes>`.
func appendFrame(dst, b []byte) []byte {
	dst = fmt.Appendf(dst, "%d:", len(b))
	return append(dst, b...)
}

// Agree returns the one identity every argument names, or nil when there is
// none to name: no identities at all, any of them nil, or any two differing in
// version or hash. A fold over documents measured under different rulesets has
// no single ruleset to report, and naming one of them would claim the rest
// were measured under it too.
func Agree(ids ...*Identity) *Identity {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if id == nil || *id != *ids[0] {
			return nil
		}
	}
	agreed := *ids[0]
	return &agreed
}
