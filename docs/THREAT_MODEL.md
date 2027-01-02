# Threat model

Read this before writing, reviewing or triaging code that touches access, secrets, logging, untrusted
input or network exposure. To report a vulnerability, see [SECURITY.md](../SECURITY.md).

Terms such as **Referral** and **Clearance** are defined in [CONTEXT.md](../CONTEXT.md). Go packages are
under `source/cli/internal/`, and rules under `.agentic-toolkit/definitions/rules/`.

## What this is and where it runs

`lydite` is a command-line tool that scans, tests and measures a repository, on a developer's machine and
in CI. It decides whether a change may merge without a person reading it (a **Referral**) and records the
person's answer (a **Clearance**). It listens on no network.

Two Cloudflare Workers support it: `pr-relay` (`pr.lydite.org`) posts to pull requests as the `lydite`
GitHub App, and `oauth-exchange` (`app.lydite.org`) signs a dashboard viewer in. They store nothing.

## What we protect

1. The `lydite` App's private key, held by `pr-relay` alone. It can post to every repository the App is
   installed on (ADR 0022).
2. The release signing key. It decides what `lydite update` installs (ADR 0084).
3. The meaning of `lydite/referral` and `lydite/clearance`: that success came from the declared
   exemptions, or from a person with push permission who cleared that commit.
4. The GitHub token of the job or person running `lydite`, and any secret in the code it scans.
5. The dashboard App's client secret and a viewer's refresh token (ADR 0080).
6. The **Ledger** on the `lydite` branch, which cannot be measured again (ADR 0029).

## Who is trusted

- **The person running `lydite`**, and whoever configures it: their environment, their configuration and
  everything their account can already do.
- **The maintainers of this repository.**
- **The repository `lydite` runs on, when a person runs it.** Its suites, build scripts and linters run with
  that person's environment, so running `lydite` on a repository means trusting it.
- **The owner's own tools**, `gt`, `toleo` and `lydite/actions`.
- **Anyone with push permission to a repository** may clear a referral there. Push permission is a floor:
  whoever holds that person's credentials, an agent included, can clear too (ADRs 0015 and 0052).
- **GitHub**, for the identity of a job (its signed OIDC claims), of a commenter and of a status's creator.
- **OSV (`api.osv.dev`)**, for an answer that names no advisory: `lydite` cannot tell it from a true one.
  This holds for the advisory check of a declared Kotlin component with a lockfile, while
  `kotlin.enabled` is true, its default, and a repository cannot set the address asked.
- **Maven Central (`repo1.maven.org`) and Google's Maven repository (`dl.google.com`)**, to answer
  with the POM a publisher released. What the POM says is the publisher's, and is untrusted (see
  [Untrusted input](#untrusted-input)). A repository cannot set either address.

Trust in a party does not extend to the content of a change under review. That is untrusted whoever
wrote it. Forks, issue text and anything fetched from the network are untrusted too; of OSV's answer,
only what is stated above is believed.

## Untrusted input

| Input | Enters at | Before it is used |
|---|---|---|
| The code under review: build scripts, lifecycle scripts, suites, and the setup and teardown a component opts into the scan | `rustapisurface`, `tsapisurface`, `reviewdecision`, `stages/scan` | a setup or teardown in the scan gets no inherited environment, which is no boundary (ADR 0091; see [Accepted risks](#accepted-risks)). An API comparison that executes it gets no inherited environment, and is refused in a process that holds a credential (ADR 0057). In CI, a job that holds a write credential should not run it; the README's single job does (see [Accepted risks](#accepted-risks)) |
| A Gradle component's wrapper and build | `runner`, `test/run` | run as the change's own code, with the job's environment, as any suite is. A wrapper declaring no `distributionSha256Sum`, or older than Gradle 7.6, is not run. Gradle, not `lydite`, checks the sum when it downloads (see [Accepted risks](#accepted-risks)). A change to the build or wrapper is a **Disqualifier**, except in an included build not named `build-logic`, which a repository names in its own disqualifiers |
| The reports a build writes (JUnit and Kover XML) | `runner`, `coverage`, `junit` | looked up under the component's directory, with no symlink followed or matched. Files matching the component's report patterns are deleted before a run, and a pattern must stay inside the component and name a `build` directory. Go's `encoding/xml` expands no entity a document declares and fetches nothing it names. A Kover entry matching no tracked file, or two, is reported and not guessed |
| The change's own `.lydite/exemptions.yml` | `referral`, `reviewdecision` | not used: exemptions are read at the merge-base, and an edit to the file is a **Disqualifier** (ADR 0014) |
| What an author says about a change: title, commit marker, annotation | `reviewdecision`, `declaration` | may add a referral, never remove one (ADR 0014) |
| A webhook payload | `stages/clearance`, `stages/scm` | used only to point at a comment, which is read live; a payload naming another repository is refused (ADR 0061) |
| A pull request comment | `clearance` | the author's push permission is read from GitHub, only the first line is parsed, and a clearance applies to one commit (ADR 0015) |
| A request to the relay | `source/cloud-services/pr-relay` | see [Entry points](#entry-points) |
| A document written by a job that ran the change's code | `reviewdecision` | its base must match the one resolved here, and every opted-in component must have a result |
| A path from the change | `stages/clearance` | escaped with `escapeGlob` before it becomes an exemption pattern (ADR 0049) |
| Text a scanner or the change produced, shown in the Report | `stages/report` | inlined as JSON with HTML escaping on, so it cannot close the script element |
| An answer from `api.osv.dev` | `kotlin` | read over HTTPS from an address the repository cannot set, bounded in size and pages. An answer that does not cover every query, or a record under another id, fails the row. Its text is passed through `gitdiff.Reportable` before it is shown, and an advisory id is escaped before it enters a URL. A complete answer that names no advisory is believed (see [Who is trusted](#who-is-trusted)) |
| A POM from `repo1.maven.org` or `dl.google.com`, which its publisher wrote | `maven` | read over HTTPS, at most 4 MiB, with no declared entity expanded and nothing it names fetched. Its parent coordinates steer further requests: a coordinate is let into a request path only as plain segments (no separator, `..`, `${…}` or version range), the host stays one of the two, redirects included, at most 20 parents are followed, a cycle ends the chain, and one scan's requests share a 5-minute budget. Its licence names and URLs are matched against a fixed table, and text from it is passed through `gitdiff.Reportable` before it is shown. The licence it states is believed (see [Accepted risks](#accepted-risks)) |
| A Gradle lockfile from the change | `gradle`, `kotlin`, `referral`, `depdelta` | parsed strictly: a line that is not a pin is an error. The scan follows no symlink to one. One that is lost, unreadable or stops locking a compile or runtime classpath is a **Disqualifier**. A single pin removed from a classpath still locked is not |
| A tool or toolchain download | `download`, `toolchain` | checksum verified before any byte is used; extraction refuses an entry that leaves its destination |
| Workflow inputs and event fields | `.github/workflows`, `.github/actions` | passed to a script through `env:`, never as an expression inside `run:` |

## What leaves the machine

A scan of a Kotlin component sends the `group:artifact` and version of every dependency its lockfiles
pin in a compile or runtime classpath to `api.osv.dev`, private coordinates included, and the ids of
the advisories it names back. No source and no credential is sent. It is on by default;
`kotlin.enabled: false` stops it (ADR 0095; see [Accepted risks](#accepted-risks)).

Under a stated `licence.policy.allow`, the scan also sends the group, artifact and version of those
dependencies, private ones included, to `repo1.maven.org` and `dl.google.com`, to read their POMs:
the repository a group is published to first, and the other when that one has none, so a private
coordinate reaches both. It sends them too for the parents a POM names, and for the merge-base's
versions of a package the policy does not pass. No source and no credential is sent.
`kotlin.enabled: false` or an empty policy stops it (ADR 0096; see
[Accepted risks](#accepted-risks)).

## Entry points

| Entry point | Who can reach it | The check in front |
|---|---|---|
| `pr-relay`: `POST /comment`, `/review`, `/status`, `/merge-group` | anyone on the internet | a GitHub Actions OIDC token, verified for signature, issuer, audience and expiry (`source/cloud-services/libs/github-app/src/oidc.ts`) |
| `oauth-exchange`: `GET /auth/login`, `GET /auth/callback` | anyone on the internet | the callback needs the state and PKCE verifier bound to the browser by an `HttpOnly` cookie |
| `oauth-exchange`: `POST /auth/refresh`, `POST /auth/logout` | the dashboard's own origin | the `Origin` header, and a `SameSite=Strict` cookie |

Behind the relay's check:

- The repository comes from the verified claim, never from the body.
- What a write targets is read live from GitHub: a status names the pull request's current head, and a
  review changes only comments that belong to that pull request.
- `lydite/referral` and `lydite/clearance` can be posted only by a workflow named in an exact allowlist in
  `source/cloud-services/pr-relay/wrangler.toml`. An empty list admits nobody.
- A status read back as proof counts only if `lydite[bot]` created it.
- The installation token is minted for one repository, with `pull_requests: write` and `statuses: write`.

## Secrets and releases in CI

- A stored secret is used only through a GitHub environment, and only one protected to `main`. The
  `GITHUB_TOKEN` a job receives is not a stored secret.
- A release is made by merging the release pull request `toleo` opens. Nobody releases by
  pushing a tag.
- Every third-party action or download is pinned to a commit, a version with a checksum, or a key.

## Logs, errors and output

- Opaque internal IDs may be logged. A function or endpoint that takes an ID assumes it is opaque, so that
  ID is safe to log: passing an email address, a name or another contact detail as an ID is the caller's
  error.
- IP addresses are allowed in server logs and audit records.
- A request or user object may be logged only when redacted.
- Credentials, session and reset tokens, and contact details, email addresses included, are never logged.
  What the scanned repository's own scripts print, or set for their build, is an exception: `lydite`
  passes it on as it is (see [Accepted risks](#accepted-risks)).

- A component's declared environment is reported by variable name, never by value (ADR 0046).
- `gitleaks` runs with `--redact`, and a secret it finds is never quoted in a **Finding** (ADR 0035).
- A relay refusal of a token says nothing about why, and neither Worker logs anything.
- A finding may quote source code in the report, the comment and the review thread. The findings snapshot
  on the `lydite` branch never does: it omits the excerpt and the tool's extended text (ADR 0081).

## Mechanisms to reuse

- **Reading the credential**: `trust.FromEnvironment`, reached by a stage only through
  `truststages.InitTrust`. Nothing outside `trust` can construct a context that holds a token.
- **Running the code under review**: `executil.RunQuietIsolatedEnv`, or `executil.RunForegroundIsolatedEnv`
  for a setup or teardown in the scan. The environment is a list of what is allowed.
- **Downloading a tool**: `download.Verified`. A binary placed directly on `PATH` needs SHA-512
  (`verify-a-binary-placed-directly-on-path-with-sha-512-only.md`).
- **Writing to GitHub from a job without a credential**: the relay, through `internal/relay`.
- **Verifying a job's identity in a Worker**: `source/cloud-services/libs/github-app`.

## Accepted risks

| Risk | Why it is accepted | Holds as long as |
|---|---|---|
| Whoever holds a maintainer's credentials can clear a referral | an authenticator code cannot be bound to the commit it clears (ADR 0052) | a clearance still needs push permission and names one commit |
| A compromised workflow on the clearance allowlist could clear a referral nobody cleared | it already decides what a clearance is (ADR 0051) | it can move a referral only from pending to success, never past a failed gate |
| A repository's declared `env:` can steer its own scan, for example `GOFLAGS` or `GOVULNDB` | it is the repository's configuration, and a filter would have to be complete to be safe (ADR 0046) | editing `.lydite/components.yml` is a disqualifier, and every scan names the variables |
| `install.sh` checks a release's checksum and not its signature | the script and the checksum come over HTTPS from the same release | `lydite update` keeps refusing a release without a valid signature |
| CI runs `gt`, `toleo` and `lydite/actions` at versions that move | their owner is this repository's owner | the tool is the owner's; everything else is pinned |
| Dependabot's minor and patch updates merge without a person reading them | they have been public for a waiting period and have passed the checks | both guards stay, and a major update needs a person |
| A secret in git history, or in a file git ignores, is not reported | the gate covers what the repository could publish next (ADR 0035) | untracked files that are not ignored stay in scope |
| Editing a file that `.gitleaks.toml` extends is not a disqualifier | finding it means following a path `lydite` does not otherwise read (ADR 0035) | a repository that extends its config names the file in its own disqualifiers |
| Logging out leaves a copied refresh token valid at GitHub until it expires | logout is local (ADR 0080) | the dashboard App holds `contents: read` only |
| Once added, a dependency is trusted in every job, its install scripts included, even where a job publishes or signs | adding a dependency means vetting it | it was vetted when it was added |
| The change's own code (a suite, a build script, or a component's setup or teardown) can read the credentials of the CI job that runs it, from `lydite`'s own process or from what the checkout left in the tree | running that code is what the job is for, and refusing it beside a credential would rule out the README's single job (ADR 0091) | setup stays opt-in, and the docs say to give that job no credential it can do without |
| A setup can forge the checks that run after it and the saved report, and, where a tool cache or a writable `PATH` directory is kept between runs, plant a scanner that later scans run, those of other repositories sharing it included | setup exists to change what its component's checks read (ADR 0091) | scanners that need no setup, the licence gate aside, finish first in the same scan, and the scan's exit status never comes from the saved report |
| A golangci config in the scanned tree is used as written, so it can load Go plugins and read and write files as the scan's user, inside `lydite scan` with that job's environment | the maintainer accepts it: lydite runs the config as golangci-lint does (ADR 0092) | a run on a change from someone without write access holds no secret or write credential |
| What the scanned repository's own scripts print, or set for their build, can reach the log and the saved report files, and the pull request comment too when they fail, a credential included | it is often the only account of what a command did, or of what stopped it (ADR 0091) | the comment quotes that output only when the check or the command fails |
| `lydite` checks neither a Gradle component's `gradle-wrapper.jar` nor the host its distribution URL names | the wrapper is the change's own code | a wrapper edit stays a disqualifier, and the job holds no credential it can do without |
| A forked Gradle daemon and its workers are outside the process group `lydite` kills, and on cancel keep the job's environment until the daemon loses its client | they run the change's own code, and the daemon ends once its client is gone | the job holds no credential it can do without, and the `gradle-fixtures` CI job keeps asserting that an ordinary build leaves no process |
| `lydite mutation` copies a Kotlin component's `local.properties`, which may hold keys, into each temporary worker, where it sits until the worker is closed. A run killed outright leaves it there | the build cannot find the Android SDK without it, and the suites that run in the worker are the change's own code, which can read the original | the worker directory is readable by its owner alone and is removed when the worker closes |
| By default, a scan sends the name and version of every dependency a Kotlin component's lockfiles pin in a compile or runtime classpath, private ones included, to `api.osv.dev` | asking OSV about each pin is how the advisory check works (ADR 0095) | it happens only for a declared Kotlin component with a lockfile, `kotlin.enabled: false` stops it, and a repository cannot set the address they are sent to |
| A scan under a licence policy sends the name and version of every dependency a Kotlin component's lockfiles pin in a compile or runtime classpath, private ones included, to `repo1.maven.org` and `dl.google.com` | reading each pin's POM is how the licence check works (ADR 0096) | it happens only for a declared Kotlin component with a lockfile and a non-empty `licence.policy.allow`, `kotlin.enabled: false` stops it, and a repository cannot set either address |
| A POM is untrusted publisher input, and the licence it states is believed. Terms stated only in a licence's `<comments>` are not evaluated, so they do not stop it passing. The row names each dependency whose POM has such a comment, and shows none of its text. A publisher who releases an oversized or malformed POM, as a dependency's own or as a parent of it, leaves the licence row `unmeasured`: that package's licence is never claimed, a declared entry cannot cover it, and the row does not fail the scan | the POM is the publisher's only statement of the licence, and a fetch that got no usable answer cannot be told from an outage (ADR 0096) | the row names what was not fetched, an added dependency is referred whatever its licence, and a `versions:` condition is not satisfied beside an `unmeasured` licence row. A version bump of a dependency already present can clear under a `versions:` exemption with the comment unread |
| A wrong entry in the table that maps a POM's names and URLs to SPDX identifiers passes a dependency whose licence the policy does not allow | a POM states its licence as free text, so it takes a table to read one (ADR 0096) | a string that fits more than one licence stays out of the table, and the table is changed only by a reviewed change to `lydite` |
| A POM naming several licences passes when any one of them is allowed, even where all of them apply | a POM has no way to say whether its licences are a choice (ADR 0096) | one entry that cannot be identified still makes the whole declaration unreadable |
| An outage of `repo1.maven.org` or `dl.google.com` leaves the licence row `unmeasured`, which does not fail the scan | an outage says nothing about a licence, and a failing row would block changes that introduced nothing (ADR 0096) | the row is never shown as passing, and a `versions:` condition is not satisfied beside it |

## Out of scope

- Running `lydite` by hand on a repository you do not trust.
- A trusted party acting in bad faith.

## Judging a finding

1. Does the attacker it needs already hold a trusted position above, without going through a change
   under review? Then it is a correctness bug at most, not a vulnerability.
2. Does untrusted input reach something it can harm, without the handling stated above? Then it is a
   vulnerability.
3. Is its whole harm an accepted risk, under the stated condition? Then it is settled.
4. Is it not covered here? Say so, and judge it on its own.
