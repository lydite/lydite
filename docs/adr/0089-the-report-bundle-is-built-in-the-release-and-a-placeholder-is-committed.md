# The Report bundle is built in the release, and a placeholder is committed

This supersedes [ADR 0088](0088-the-report-bundle-is-embedded-as-a-committed-copy.md) and the
"dashboard bundle is committed, and guarded" section of [ADR 0010](0010-repo-topology.md).

`lydite report` writes a page from the Report app in `source/web/report`, and the binary has to
carry the bundle that page is built from. A binary built from a fresh clone has to compile without
Node.

## Decision

`source/cli/internal/reportbundle/index.html` is a small placeholder page. It holds a `<script>`
and the data element's id, which is all the page-injection code needs, so `go build` and `go test`
work on a fresh clone and `lydite report` renders a page that says the binary was built without
the dashboard.

The release build (`toleo-build.yml`) builds the web workspace and copies
`source/web/report/dist/index.html` over the placeholder before it compiles the binary, so every
release binary carries the real dashboard. `source/web/report/dist/` is not committed.

Nothing is guarded. There is no recorded digest, no bundle check on pull requests, and nothing to
rebuild when a dependency moves. A release is built by that one job and the web build is a step in
it, so a release cannot embed anything but what the lockfile and sources build.

## Why the committed bundle went

A committed build output needs a digest and a check to keep it honest, and the check fails every
Dependabot bump of `source/web`: the bump changes the lockfile, and only someone with a Node
toolchain can rebuild and commit the output. Rebuilding it from CI on the pull request needs a
workflow that runs the bumped dependencies' code and then pushes with a credential, which is a
larger attack surface than the artifact it protects. The release runs in CI, where Node is
available, so the reason for committing the output (that nobody needs Node to build) does not hold
for the one build that ships it.

## Alternatives refused

- **Keeping the committed bundle and rebuilding it on Dependabot pull requests.** It needs a
  privileged workflow that pushes to a branch holding code a dependency influenced, and each fix to
  that workflow's trust boundary exposed another.
- **A gitignored embed.** A fresh clone has no file to embed, so `go build` fails until someone
  builds the web workspace first. A committed placeholder keeps the build working.

## Consequences

A binary built from source rather than from a release (`go build`, `go install`) carries the
placeholder, so `lydite report` from it renders no dashboard until the web workspace is built and
copied into `reportbundle/` by hand.
