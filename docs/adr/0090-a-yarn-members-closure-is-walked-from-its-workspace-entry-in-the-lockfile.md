# A Yarn workspace member's closure is walked from its `workspace:` entry in the lockfile

This supersedes the refusal of a nested yarn member in
[ADR 0042](0042-a-typescript-components-licences-are-read-from-its-lockfile.md), which held that yarn's
hoisted `node_modules` records no edge to scope a member by and that the lockfile offered nothing
usable. A Berry lockfile does: the member's own `<name>@workspace:<path>` entry lists its
`dependencies`, and every other entry's key lists the descriptors it satisfies. The scope of a Berry
member is the transitive walk of those edges, following `workspace:` descriptors into sibling members
(a member's key can list both `workspace:*` and `workspace:<path>`) and unwrapping `patch:`
resolutions. A yarn classic (v1) lockfile has no `workspace:` entries, so a nested classic member stays refused.

An installed peer dependency is a dependency, as it is in the npm walk. The lockfile records the range
a package accepts for a peer but not which package provides it, so every entry with the peer's name is
a candidate, and the one that counts is the copy Node loads from the depending package's directory. A
candidate that is not that copy is skipped, and a peer that is not installed drops out.

The copy is identified by the locator Yarn recorded for its location in `node_modules/.yarn-state.yml`,
which is the `resolution` of the entry it was installed from once the `virtual:<hash>#` of a per-depender
instance is removed. Identifying it by the name and version in its manifest alone was rejected: an entry
and its patch share both, so both would be walked, and a git, tarball, `file:`, `link:` or `portal:`
candidate need share neither, so it would match any copy and hide a stale one. A registry or patch
candidate's name and version are still compared with the manifest, because a copy replaced after the
install keeps its record. An installed copy no candidate matches, from a stale tree or a patch that
rewrites the version, is an error, because skipping it would leave a licence the member loads unread.

Leaving `peerDependencies` out, on the ground that another package in the closure satisfies the peer,
was rejected: when only the root or an unrelated sibling provides it, Yarn hoists it, the member loads
it, and its licence is never read. Choosing the candidate by evaluating the peer's semver range was also
rejected: Yarn installs a peer outside its range with a warning, so the range does not say which copy is
loaded.

The lockfile decides *which* packages belong to the member; each package's licence still comes from its
installed `package.json`, found the way Node finds it, from the depending package's own `node_modules`
and then each ancestor's. A package in the closure with no readable `package.json` is an error, never
`Unknown`, so an uninstalled tree is unmeasured rather than clean. The one exception is a package the
lockfile declares absent by design: its entry carries `conditions:` (a platform constraint) that the
host does not certainly meet, or the depending entry's `dependenciesMeta` marks it `optional: true`.
Real lockfiles carry hundreds of these, and erroring on every one would leave most members unmeasured.
Yarn PnP has no `node_modules` and stays unmeasured.

`conditions:` are evaluated against the host's `os` and `cpu`; a `libc` term, or one that is not
recognised, counts as possibly unmet. Letting any package with `conditions:` be absent was rejected: a
required native package missing on a platform that matches, from a partial install, would make the
licence set smaller without a word. The cost is that a tree installed for another platform through
`supportedArchitectures` can be unmeasured, which fails closed.

The Berry format check stays a fail-closed allowlist of formats whose entry shape has been verified
against a real lockfile, and gains `"10"`. A minimum such as `>= 4` was rejected: it accepts a future
format nobody has looked at, and the failure then surfaces as wrong licences instead of a refusal.
