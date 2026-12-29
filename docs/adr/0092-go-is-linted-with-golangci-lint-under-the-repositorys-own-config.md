# Go is linted with golangci-lint under the repository's own config

`lydite scan` lints each Go component with golangci-lint. A component's golangci config, the nearest
one from its directory up to the scan root, decides which linters run; a component with none gets
lydite's default, golangci's `standard` set. The row fails on any finding, as clippy's and Biome's
do. The config is used as written, with flags only for what the row needs to be true: every finding
is reported, a finding fails the run, and the scan does not rewrite source. Editing a golangci config
refers the change, because the config decides what the gate looks at.

lydite installs golangci-lint with `go install` from a pin module Dependabot watches, built with
the component's Go toolchain.

## Considered Options

- **lydite's config only, as for Biome.** A change could not loosen the gate, but Go repositories
  commonly carry a golangci config that states their build tags, exclusions and linters, and
  ignoring it reports findings the repository has already decided about.
- **Fail only on findings a change introduces.** It eases adoption, at the price of a Go row that
  means something else than the other lint rows and a verdict that depends on how much history the
  checkout holds.
- **Upstream's release binaries.** Upstream supports them and calls `go install` not guaranteed to
  work. Their integrity rests on a checksum file served beside the archive, and a binary built with
  an older Go refuses a module that requires a newer one. A `go install` of a pinned version is
  verified by the Go checksum database and is built by the toolchain it analyses with.

## Consequences

- A Go repository with lint debt goes red when it takes the release that carries this.
- There is no switch for this row alone; `go.enabled` covers all Go scanning.
