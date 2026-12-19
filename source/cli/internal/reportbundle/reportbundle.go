// Package reportbundle embeds the single-file Report page `lydite report`
// serves, so building the binary needs no Node.
//
// index.html is a committed copy of source/web/report/dist/index.html, written
// by source/web/scripts/bundle-hash.sh --write. The package test fails when the
// copy, the digest recorded in source/web/bundle.sha256 or the size cap
// disagree.
package reportbundle

import _ "embed"

//go:embed index.html
var bundle []byte

// Bundle returns the embedded page. The caller must not modify it.
func Bundle() []byte { return bundle }
