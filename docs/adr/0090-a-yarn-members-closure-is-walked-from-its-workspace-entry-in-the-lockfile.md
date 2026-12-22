# A Yarn workspace member's closure is walked from its `workspace:` entry in the lockfile

This supersedes the refusal of a nested yarn member in
[ADR 0042](0042-a-typescript-components-licences-are-read-from-its-lockfile.md), which held that yarn's
hoisted `node_modules` records no edge to scope a member by and that the lockfile offered nothing
usable. A Berry lockfile does: the member's own `<name>@workspace:<path>` entry lists its
`dependencies`, and every other entry's key lists the descriptors it satisfies. The scope of a Berry
member is the transitive walk of those edges, following `workspace:` descriptors into sibling members
(a member's key can list both `workspace:*` and `workspace:<path>`) and unwrapping `patch:`
resolutions, and not following `peerDependencies`, which a package already in the closure satisfies.
A yarn classic (v1) lockfile has no `workspace:` entries, so a nested classic member stays refused.

The lockfile decides *which* packages belong to the member; each package's licence still comes from its
installed `package.json`, found the way Node finds it, from the depending package's own `node_modules`
and then each ancestor's. A package in the closure with no readable `package.json` is an error, never
`Unknown`, so an uninstalled tree is unmeasured rather than clean. The one exception is a package the
lockfile declares absent by design: its entry carries `conditions:` (a platform constraint), or the
depending entry's `dependenciesMeta` marks it `optional: true`. Real lockfiles carry hundreds of these,
and erroring on every one would leave most members unmeasured. Yarn PnP has no `node_modules` and stays
unmeasured.

The Berry format check stays a fail-closed allowlist of formats whose entry shape has been verified
against a real lockfile, and gains `"10"`. A minimum such as `>= 4` was rejected: it accepts a future
format nobody has looked at, and the failure then surfaces as wrong licences instead of a refusal.
