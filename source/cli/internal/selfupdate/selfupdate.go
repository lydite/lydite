// Package selfupdate describes lydite's own releases to go.vipengele.org/update: where they are
// published, what their assets are called, and which key their checksums file must be signed by.
//
// A release publishes the raw binary for each platform as lydite_<version>_<os>_<arch>, with no
// archive around it, beside checksums.txt, which lists the SHA-256 of every asset, and
// checksums.txt.minisig, the minisign signature of that file. A release is trusted only once the
// signature verifies under a trusted key; an unsigned release is refused, never taken on its
// checksum alone. The trusted key is the release key embedded from minisign.pub unless
// [WithTrustedKeys] names others.
package selfupdate

import (
	"context"
	_ "embed"

	"go.vipengele.org/cli/spec"
	"go.vipengele.org/cli/spec/paths"
	"go.vipengele.org/update"
)

// releaseKey is the minisign public key every lydite release's checksums.txt is signed with,
// in the minisign.pub format update's TrustedKeys accepts as is.
//
//go:embed minisign.pub
var releaseKey string

const (
	// AssetTemplate names a release's raw binary for one platform. It carries no {ext}, which is
	// what tells update the asset is the binary itself rather than an archive holding it.
	AssetTemplate = "{name}_{version}_{os}_{arch}"
	// ChecksumsAsset is the release asset listing every asset's SHA-256; its signature is this
	// name followed by ".minisig".
	ChecksumsAsset = "checksums.txt"
)

// Identity is lydite as update knows it: the binary, the repository its releases are published
// from, the prefix of its environment variables and the directory it owns under the platform's
// state root.
var Identity = spec.Identity{
	Name:      "lydite",
	Owner:     "lydite",
	Repo:      "lydite",
	EnvPrefix: "LYDITE",
	DirName:   "lydite",
}

// ReleaseKey returns the embedded minisign public key lydite's releases are signed with.
func ReleaseKey() string {
	return releaseKey
}

// Option adjusts the Config [New] builds.
type Option func(*options)

type options struct {
	trustedKeys []string
}

// WithTrustedKeys replaces the embedded release key with keys, each in the format of a
// minisign.pub file or its base64 key line alone. A signature by any one of them is accepted, and
// the release key is no longer trusted. An empty list leaves the Config with no key, which update
// refuses as invalid rather than accepting an unsigned release.
func WithTrustedKeys(keys ...string) Option {
	return func(o *options) {
		o.trustedKeys = keys
	}
}

// New returns the update.Config for a lydite binary reporting version. A bare version such as
// "1.2.3", the form a release build carries, is given its "v" so update reads it as the release
// version it is; any other version, "dev" among them, is passed through and never checks for an
// update.
//
// Requests to the GitHub API are unauthenticated: a token in the environment is never sent, so a
// CI job's credential cannot reach a request lydite makes on its own behalf. State lives under
// the XDG state directory on every platform. Every field the Config leaves zero takes update's
// own production default.
func New(version string, opts ...Option) update.Config {
	o := options{trustedKeys: []string{releaseKey}}
	for _, opt := range opts {
		opt(&o)
	}
	return update.Config{
		Identity:       Identity,
		AssetTemplate:  AssetTemplate,
		ChecksumsAsset: ChecksumsAsset,
		TrustedKeys:    o.trustedKeys,
		PathsLayout:    paths.LayoutXDG,
		Version:        releaseVersion(version),
		Token:          noToken,
	}
}

// noToken opts every GitHub API request out of authentication.
func noToken(context.Context) (string, error) {
	return "", nil
}

// releaseVersion gives a version that starts with a digit its leading "v".
func releaseVersion(version string) string {
	if version != "" && version[0] >= '0' && version[0] <= '9' {
		return "v" + version
	}
	return version
}
