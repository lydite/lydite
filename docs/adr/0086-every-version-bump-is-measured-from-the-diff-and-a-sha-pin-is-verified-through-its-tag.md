# Every version bump is measured from the diff, and a SHA pin is verified through its tag

A dependency bump clears the `versions: patch-and-minor` condition only when lydite has read the
move itself. This records the readers that exist, how a bump in a declaring manifest or a GitHub
Actions file is measured, and the alternatives refused. It supersedes parts of
[ADR 0047](0047-an-added-dependency-refers-and-a-version-bump-is-conditionally-exempt.md) and
[ADR 0014](0014-evidence-only-referral-matching.md), named below.

## Decision

### Lockfile readers

`go.mod`/`go.sum`, `Cargo.lock`, `package-lock.json`, `pnpm-lock.yaml` (version 9), `yarn.lock`
(classic and berry), `requirements.txt` (exact `==` pins only), `poetry.lock`, `uv.lock` and
`Pipfile.lock` are read. Input a reader cannot parse or cannot read unambiguously is unmeasured,
never an empty delta: a set that could not be built says nothing about whether a dependency was
added.

### GitHub Actions `uses:` references

References in `.github/workflows/*.yml|yaml` and any `action.yml|yaml` are compared.

- A tag ref compares by version arithmetic. A floating major (`@v4`) is unmeasured.
- A SHA ref is verified by resolving the tag in its trailing comment on both sides with an
  unauthenticated `git ls-remote` against the action's repository. The peeled `^{}` line wins, the
  answer is cached per (repository, tag), and a private, unreachable or unknown tag is
  unmeasured. The resolver is bound by the flow; none bound means unmeasured.
- A changed `owner/repo`, a tag-to-SHA switch, a `docker://` reference and an added or removed
  line are unmeasured or an added dependency. Local `./` references are ignored. A file with any
  changed line other than a `uses:` reference is unmeasured.

The tag lookup is a third input beside the two trees. It reads a public ref and no author-written
text beyond the tag name the comment carries, and that name is only ever used to look up a SHA
that must then match: a comment naming a tag that does not resolve to the pinned SHA leaves the
pin unmeasured.

### Declaring manifests

`package.json`, `Cargo.toml` and `pyproject.toml` are compared by `depdelta.CompareDeclared` under
a strict version-only rule. With every dependency version replaced by a placeholder the two trees
must be equal; each moved requirement keeps one comparator and its operator and moves by a patch
or minor, not lower; compound and loose specifiers are excluded. When the base tree has a
lockfile of the same ecosystem in the manifest's directory or the nearest ancestor holding one,
the edit is also held to it: that lockfile must itself be edited, and its measured delta must
contain every moved package by name, since a requirement moving with no resolution moving beside
it says nothing about what installs. With no such lockfile anywhere up to the repository root,
there is no resolution to hold the edit to, and a version-only edit clears on its requirement move
alone: a manifest with no base lockfile clears on its own version-only edit, so listing one in an
exemption's `paths` for a component with no lockfile accepts that.

An edit that is not version-only is a third outcome, distinct from measured and unmeasured: the
`versions` condition is false, nothing is disqualified, and nothing joins the fingerprint. TOML is
read with `github.com/BurntSushi/toml`, a pure-Go library added to `source/cli/go.mod`.

### The workflow veto yields per path

The built-in "CI workflow edited" veto still stands for every workflow edit, and yields for a path
whose every changed line is a measured patch or minor `uses:` move (`Evidence.UsesOnly`). The
merge-queue recompute (`DecideFromDiff` with empty evidence) never yields, so a change cleared
this way is not carried forward in the queue
([ADR 0053](0053-a-clearance-carries-forward-when-the-decision-it-was-given-for-is-unchanged.md))
and is referred again there. The yield adds no fingerprint input.

### Nothing depends on the author

There is no condition on who opened the change. A bump's class comes only from lydite's reading
of the diff.

## Rejected

- **An author condition** (for example, only a dependency bot's pull requests). Author identity is
  not diff evidence ([ADR 0014](0014-evidence-only-referral-matching.md)); it needs forge
  plumbing to resolve; it never carries forward in the merge queue, where the recompute has no
  author; and a new exemption key fails to parse under an older binary's `KnownFields(true)`.
- **Trusting a bot's declared update class.** The class is text the author wrote, and a claim may
  only add a referral, never remove one.
- **Referring every SHA-pinned action.** It keeps the most common automated bump permanently
  with a person, the friction [#82](https://github.com/lydite/lydite/issues/82) exists to remove.
- **The forge REST API for tags.** It needs a token and spends a rate limit, and differs between
  forges. `git ls-remote` is unauthenticated and uniform.
- **A hand-written TOML parser.** A parser written by guessing at a format fails by reporting a
  file it half-understood as clean; the library is pure Go and honours the no-cgo constraint.

## Supersedes

- In ADR 0047, "Three ecosystems are read, and the rest are referred by name": yarn, pnpm and pip
  are read, and `Cargo.toml` (with `package.json` and
  `pyproject.toml`) has a reader under the rule above.
- In ADR 0047, "Every input here is read off two trees": an Actions SHA pin also reads a tag
  lookup. The statement that nothing an author writes is consulted holds, since the tag name is
  only a lookup key checked against the pinned SHA.
- In ADR 0014, the built-in disqualifier on an edit to `.github/workflows/`: it yields per path
  to a measured `uses:` bump alone. The built-in set still cannot be removed by a repository.

## Consequences

- This repository's own `dependency-version-bump` entry is rendered by gt from `.gt-repo.yaml`
  and widens when gt lists the new paths.
- A bump whose measured class is patch or minor in any of these ecosystems can clear without a
  person; everything unmeasured is referred.
- Any edit to an `action.yml`/`action.yaml` or a workflow other than its `uses:` lines (a `run:`
  step, an input, a description) is unmeasured and is referred under the
  dependency-delta-unmeasured kind, the fail-closed outcome.
- A tag ref, and the tag a SHA pin's comment names, is judged by version arithmetic on its name
  and, for a SHA pin, by the tag resolving to the pinned SHA. Nothing verifies who can create a
  tag or branch of that name in the action's repository, so the measured patch or minor claim is
  as trustworthy as that repository's own protection of its refs. A repository that lets a
  contributor push an unreviewed tag or branch a workflow follows can have a bump measured as
  routine. An exemption that covers workflow files accepts that trust; an owner who does not
  extend it to an action's repository leaves the workflow files out of the exemption's `paths`.
