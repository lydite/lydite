// Package reportbundle embeds the single-file Report page `lydite report`
// serves, so building the binary needs no Node.
//
// index.html in this directory is a small placeholder page, so a plain
// `go build` or `go test` works on a fresh clone. The release build replaces it
// with source/web/report/dist/index.html before compiling, so a release binary
// carries the real dashboard and any other build carries the placeholder.
package reportbundle

import _ "embed"

//go:embed index.html
var bundle []byte

// Bundle returns the embedded page. The caller must not modify it.
func Bundle() []byte { return bundle }
