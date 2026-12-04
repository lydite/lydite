// The version pin for minisign, which signs a release's checksums file with
// the key whose public half is internal/selfupdate/minisign.pub.
//
// A separate module for the reason internal/golang/go-pin is one: declaring
// the tool in lydite's own go.mod drags its dependency graph into code lydite
// never links, which then generates Dependabot pull requests against a build
// that does not use any of it.
//
// Nothing here is ever built into lydite. It exists so Dependabot's `gomod`
// ecosystem can see the version.
module lydite/lydite/internal/selfupdate/minisign-pin

go 1.26.0

tool aead.dev/minisign/cmd/minisign

require (
	aead.dev/minisign v0.3.0 // indirect
	golang.org/x/crypto v0.13.0 // indirect
	golang.org/x/sys v0.12.0 // indirect
	golang.org/x/term v0.12.0 // indirect
)
