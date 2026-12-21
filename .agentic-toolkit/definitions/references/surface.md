# Surface: `lydite publish`, `lydite threads`, and the identity that posts them

> **The reference for `lydite publish`, the standing comment, `lydite threads` and the review
> threads, `internal/threads`, `source/cloud-services/pr-relay`, and
> `source/cloud-services/oauth-exchange`.**

Every gate lydite has reports to a job log; the **Surface** is where the verdict reaches the
person whose change it is about. There are two of them, and one rule separates them: **the
comment carries what is true of the change; the review carries what is true of a line.** The
comment is a standing pull-request comment carrying the referral, the scan, the suites and the
mutants as one collapsible section each; the review is one thread per finding that reaches the
change, on the line or the file it is about. See
[ADR 0023](../../docs/adr/0023-one-standing-comment-rendered-by-the-cli.md) for the comment,
[ADR 0031](../../docs/adr/0031-a-located-finding-is-a-review-thread.md) for the threads, and
[ADR 0022](../../docs/adr/0022-a-vendor-operated-app-and-an-oidc-relay.md) for the identity.

**`lydite publish` renders and posts nothing.** `--reports <dir>` (repeatable), `--out
<file|->`. No network, no token, no knowledge of a hosting platform. A developer runs it locally
and reads exactly what a reviewer will see; and the posting step is content-agnostic, so
refining the comment never needs a release of whatever posts it. `lydite/actions` therefore
parses no output at all: it reads the documents a run wrote, which is the only interface
lydite publishes for a consumer.

**Every command writes its report document into `.lydite-reports/`, on every run.**
`scan.json`, `test.json`, `review.json` — unconditionally, not only under `--json`, because a
run whose results reach a later step only when somebody remembered a shell redirection
publishes nothing when they forget. `ui.Document` and `ui.ReadDocument` are that shape read
back, and they **accept unknown keys**, which is the opposite of lydite's stance everywhere
else: the document is lydite's own output rather than something an author wrote, and the reader
is routinely an older binary than the writer. A missing command or verdict is still refused —
that is not a newer shape, it is not a report.

**`--reports` takes N directories, and that shape is load-bearing.** A local run produces every
command's document at one scan root; a CI run produces one per job. It is also what makes
[ADR 0017](../../docs/adr/0017-shards-the-scheduler-and-the-planner.md)'s shard matrix additive: more
`test` jobs is more directories and nothing about the comment changes.

**A missing input is a section, never an omission — for a concern the run expected, not only a
directory it was given.** A named directory that is absent, unreadable or holds no document
renders `unmeasured`, naming what was missing. But naming the directory was never the whole of
the guarantee: an artifact that never exists — a job that dies before it uploads, a path
mismatch between the writer and the reader — is never passed to `buildComment` at all, so a
check confined to named directories has nothing to render unmeasured and nothing to say. `lydite
publish --expect` closes that gap: it names the commands this run was supposed to produce a
report for, independently of which directories arrived, and a command left unaccounted for after
every directory is read renders `unmeasured` the same way an empty or unreadable directory does.
Both cases converge on one status and one section; only `--expect` catches the one no directory
was ever named for. A section that quietly disappears is indistinguishable from a concern that
passed — the wardnet#957 failure, and see
[the rule that states it](../../.claude/rules/a-gate-that-could-not-run-never-renders-as-one-that-passed.md).

The distinction this closes is not academic: for four merged pull requests —
[#181](https://github.com/lydite/lydite/pull/181),
[#182](https://github.com/lydite/lydite/pull/182),
[#188](https://github.com/lydite/lydite/pull/188), and
[#193](https://github.com/lydite/lydite/pull/193) — the referral job's report was never uploaded,
`buildComment` was never given a directory to find it missing from, and the standing comment
rendered no referral section at all while its overall verdict still read clean. No check can
silently vanish from the surface is the property this guarantee exists to hold, and it was false
on all four, because the one check that mattered was never in a directory to begin with.

**The comment carries one line for the full report, and it is not a section.** `lydite publish
--report-url <url>` renders "Open the full report" linking to the URL, between the sections and
the footer rule. `--expect report` is a reserved name `publish` handles itself, removed from the
list before the concern mechanism sees it. Three cases: a URL set (with or without `--expect
report`) renders the link line; no URL but `--expect report` renders one line saying the full
report could not be produced for this run; neither renders nothing. The line never changes the
verdict, the headline or a section count. The URL is the signal: `publish` never reads
`report.json`, and the workflow sets `--report-url` only after its upload step succeeded, so a
failed `lydite report`, a missing file and a failed upload all read as no URL. The
could-not-be-produced line is the visibility the rule above demands, without a section's verdict
weight. `--report-url` is operator-set, like `--base`, and is rendered as the link target without
an allowlist, encoded for the characters that end or reinterpret a link destination.

**A section is `unmeasured` only when nothing in it was decided.** Promoting on any single
unmeasured row would mark ordinary runs as ungated: `--affected` reports every unselected
component as unmeasured, and `review` reports a dirty working tree the same way. A partly
measured section says so in the counts on its own summary line, which is visible without
opening it.

**A concern the repository declined to run is its own status, `StatusDeclined`, not
`unmeasured`.** A command asked to skip itself — `lydite mutation --declined` — still writes its
report document, carrying one row that says so, so the section renders rather than disappearing.
Left as `unmeasured` it would trigger the same "no verdict came from" headline a genuinely
missing input does, which is the one distinction this status exists to draw: a gap nobody asked
about reads differently from a decision the repository stated on purpose. See
[ADR 0044](../../docs/adr/0044-a-declined-concern-renders-as-declined.md).

**`scan` writes a log per check**, under `.lydite-reports/scan/<slug>.log`, and sets `Row.Log`.
`test` has written one per component since it had rows; a scan check that failed left its
findings only in a job log, which is unreachable from a comment. The output is already captured
by `executil.Run` — a scanner's findings *are* the result, so they still stream live — so this
is an extra sink rather than a redirection. A failing row shows its `Detail` if it has one
(Biome's findings reach a reader no other way) and the tail of its log otherwise.

**Quoted output is capped per section.** A platform refuses a comment over a size limit, and a
refused comment is no surface at all — which is what this exists to prevent.

**`review --publish` writes the commit status and no comment.** The status is the record a
clearance acts on and has to land early, so the referral job — `lydite/actions`'
`lydite-referral-publish.yml` — has no `needs` and publishes within seconds of a push (ADR
0015). Its verdict reaches the comment by the route
every other command's results take — the document it wrote — because rendering it twice would be
two derivations of one answer. `ui.Marker` is `<!-- lydite:results -->`: one comment per change,
upserted by the marker rather than by author, which is what lets the relay and the fallback hand
over instead of leaving two standing verdicts. It has to **open** the body, or a person quoting
the verdict becomes the comment the next run replaces — and that rule lives in three places,
because one upsert does: the CLI, the relay, and the composite action's fallback.

## The relay, and the fallback

`source/cloud-services/pr-relay` writes on a consumer's behalf so that **no CI job holds a
credential**. The job presents the GitHub Actions OIDC token; the relay verifies signature (JWKS),
`iss`, a declared `aud` and `exp`, takes the repository from the `repository` claim and never
from the body, reads the pull-request number out of `ref` (`refs/pull/<n>/merge` and
`refs/pull/<n>/head` both; a clearance run is the one exception, below), mints an installation token narrowed to that one repository and to
`pull_requests: write` and `statuses: write`, writes, and discards it. It stores nothing.

Four endpoints. `POST /comment` upserts the standing comment by its marker; `POST /status`
records a verdict on a revision of that pull request — `{state, context, description, sha}`, with
nothing defaulted — so the check is authored by the App rather than by whichever token the job
held; the repository is the claim's, the revision has to equal the pull request's current head as
`GET /pulls/:n` answers it — never `claims.sha`, which on a `pull_request` run is the platform's
synthetic merge commit, the same revision `forge.PullRequestEvent` reads a head from the event
payload rather than `GITHUB_SHA` to avoid — and `context` is refused unless it starts `lydite/`,
so a caller can no more author a status on another commit or under another tool's check name than
it can name another repository. `POST /merge-group` is the fourth, and the odd one out: it
composes `lydite/referral` itself from a fingerprint comparison rather than relaying a caller's
own verdict, because a merge-queue entry's ref belongs to no pull request and carries no
`lydite/clearance` of its own to relay. The CLI submits whether the recomputed decision refers at
all; an unreferred entry (a fully exempt change) is published `success` directly, since a
clearance is only ever given against a referral and there is none to wait on. For a referred
entry, given a verified `merge_group` claim, the route resolves the originating pull request's
real head live (never the queue ref's own embedded SHA, which is the base tip the entry was
replayed onto), rules out a batched queue commit by comparing the queue commit's changed paths
against the pull request's own changed paths, both from that same base, and only then reads the
`lydite/clearance` status standing there and trusts it as evidence when that status's own
`creator` login is the lydite App's bot user, `lydite[bot]` — a context name and a state are not
enough, since anybody holding `statuses: write` can post under `lydite/clearance` and paste in a
fingerprint they recomputed themselves; see
[the rule on checking a status's creator before trusting it as authority](../rules/a-status-read-back-as-authority-must-be-checked-against-its-own-creator.md).
It then compares the recorded fingerprint against the one the CI job submitted and publishes
`lydite/referral` at the queue revision: `success`, carrying the original clearer's own
attribution forward, on a match; `pending`, naming why, on a mismatch, an unusable fingerprint,
a batched entry, or no usable clearance at all — never `failure`, since `clearance.Decide`
refuses to accept a clearing comment against a `failure` status and publishing one here would
make a mismatched entry permanently unclearable. `source/cli/internal/app/mergequeue.go` (`lydite
clearance queue`) is the CLI side that submits to this route; it holds no writing token of its
own, which is the reason this route composes and writes rather than relaying. See
[ADR 0053](../../docs/adr/0053-a-clearance-carries-forward-when-the-decision-it-was-given-for-is-unchanged.md)
and [`referral-and-clearance.md`](referral-and-clearance.md#a-clearance-carries-forward-across-a-merge-queue)
for the full mechanism, including the known limitation: `/lydite clear` does not yet embed a
fingerprint at clear time, so a *referred* entry's merge-queue comparison currently answers
`pending` regardless of whether the decision held — an unreferred entry is unaffected
([lydite/lydite#254](https://github.com/lydite/lydite/issues/254)). The two gated
contexts are posted only by an isolated job, which the relay tells apart by the OIDC
`job_workflow_ref` and by nothing else — OIDC carries no job identity, so `environment`, audience
and `ref` cannot tell an isolated job from one running the pull request's own code inside the same
workflow file. `lydite/actions` gives the isolated job its own reusable workflow file instead:
`lydite-referral-publish.yml` for the referral and `lydite-clearance.yml` for a clearance, each
separate from `lydite.yml`'s own referral-computing, test and publish jobs, which run the pull
request's own code and hold no such credential (ADR 0051's "The reusable workflows split so the
relay can tell a job apart by file"). A local same-repo reusable workflow is never allowlisted,
because its ref is controlled by the pull request; an external callee in `lydite/actions` cannot
be edited by the pull request's author.

The allowlist is three Wrangler vars, `REFERRAL_WORKFLOW_REFS`, `CLEARANCE_WORKFLOW_REFS` and
`MERGE_GROUP_WORKFLOW_REFS`, each a comma- or newline-separated list of exact
`lydite/actions/.github/workflows/<name>.yml@<ref>` strings, empty by default. An empty list
admits no job, so `lydite/referral` is refused to every caller until it is set. The match is
exact, with no patterns: `job_workflow_ref` carries the ref as the caller wrote it, so a SHA pin
matches only if that exact SHA is allowlisted, and a refusal names the ref it saw so the entry can
be pasted. Consumers pin the floating major tag and this repository pins an exact SHA; both have to
be allowlisted. The three lists are disjoint by construction, not merely by convention: a ref
allowlisted for more than one holds no authority at all, and `/merge-group` refuses outright when
its own caller's ref also appears in either of the other two. This is not the same failure mode
as a referral ref and a clearance ref colliding — those two each still name their own state, so a
ref admitted to both could only ever post one or the other under a name a reviewer can see was
wrong. `MERGE_GROUP_WORKFLOW_REFS` is different: the job it admits posts `lydite/referral` without
being allowed to say what that status reads at all — the relay composes the verdict itself from
the comparison — so a ref that also carried referral or clearance authority would let one workflow
file compose a verdict under two different sets of rules for the same context, which is not a
narrower authority than either alone but a different one neither allowlist was written to grant.

Each ref is trusted for one context, with one narrow, one-directional exception. A referral ref
may post `lydite/referral` only; a clearance ref may post `lydite/clearance` outright, and may
additionally move `lydite/referral` from `pending` to `success` — never to `failure` or `error`,
and never when the standing status is anything but `pending` on a live read the relay takes with
the installation token, never from the request body (`referralResolution`/`currentStatus` in
`source/cloud-services/pr-relay/src/index.ts`; see ADR 0051's "A clearance ref may resolve a
pending referral to success"). The CLI emits the two under those names: the referral verdict is
`clearance.Context` (`lydite/referral`) and a clearance is `clearance.ClearanceContext`
(`lydite/clearance`), both in `internal/clearance/decide.go`, so each status is one the relay
admits for the ref that carries it.

`lydite review --publish --status-out <file>` and `lydite clearance --status-out <file>` render a
status as a `forge.Status` document (state, context, description, target_url, sha, pull_request)
instead of posting it, for a step that posts it. Posting directly with the job's own token remains
the path for a repository that has not adopted the reusable workflows; the two are alternatives,
and neither is attempted after the other.

A clearance is two statuses whichever route it takes, and the rendered route is two documents:
`--status-out <file>` carries `lydite/clearance`, and the sibling with `.referral` before that
path's extension carries `lydite/referral` = success on the same head. Each file is one status
object, so a reader taking `jq -r '.context'` over either reads one context. Only the clearance
document goes to the relay — a clearance ref is admitted to `lydite/clearance` alone, and a
`lydite/referral` body from one is a `403` — so the workflow posts the referral document itself,
with the `statuses: write` token it already holds, whether or not the relay was reached. A
repository requiring `lydite/referral` therefore unblocks on the relay route too. A document that
cannot be written fails the run. `clearance` does not require `--status-out`, and a comment that
clears nothing writes no document.

**A clearance run names its pull request in the body.** `lydite-clearance.yml` runs on
`issue_comment` from the default branch, so its OIDC `ref` is not a pull ref. A job holds
clearance authority — the body-named pull request, and `lydite/clearance` — only when its
`job_workflow_ref` is in the clearance allowlist and not the referral one, its `event_name` is
`issue_comment`, and its `ref` starts `refs/heads/`. The allowlist names a workflow file and a
file says nothing about what started it, so the same callee reached from a `push`, a
`workflow_dispatch` or a same-repository `pull_request` caller is a run whoever can open a pull
request controls; an allowlisted ref presenting any other event or ref shape is a `403` naming
the event and the ref it presented. For a job that holds the authority, the number comes from
the body (`pull_request`) and is
resolved live with the installation token: `/status` is a `403` unless the body's `sha` equals the
resolved head, and `/comment` requires the pull request to resolve and be open. A referral-workflow
token derives the pull request from its claim, and a body number that disagrees is a `403`.
`/review` is not exempted.

`POST /review`
applies the operations document `lydite threads` computed. Before applying anything, `/review`
lists the pull request's own review comments and **refuses the whole request if any `reply` or
`delete` names an id outside that set** — a comment id is a number the caller supplies while
`ref` is the only thing a run cannot choose, and refusing the whole document rather than the one
operation stops the answer being usable to probe which ids exist. It answers with an outcome per
operation, so a posted review and a refused delete are distinguishable.

That takes the comment write out of the job that runs the repository's code: with no writable
token there, the worst a pull request's own suite can provoke through the relay is a wrong comment
on its own pull request. It **narrows [#49](https://github.com/lydite/lydite/issues/49) rather than
closing it.** Recording a coverage baseline is a push to the `lydite` branch and needs
`contents: write`; the relay mints neither that nor anything else beyond `pull_requests: write`
and `statuses: write`, and has no endpoint that commits anything. `lydite test record` takes the
coverage write out of the gating job the same way, and
neither closes the rest: a recording job holds a pushing token whatever command it runs, so it
belongs on a tree that has already merged, never in the job computing or gating a pull request's
own verdict.

- **RS256 is fixed, not read from the token.** Honouring a token's own `alg` is how a verifier
  accepts `alg: none`.
- **A rejection carries no detail.** One that says which check failed is an oracle.
- **`ref` is the only claim a run cannot choose**, so a push build can comment on nothing.
- **The private key is PKCS#8.** GitHub issues an App key as PKCS#1 and WebCrypto imports only
  PKCS#8; the conversion happens once out of band
  (`openssl pkcs8 -topk8 -nocrypt`) and a PKCS#1 key is refused with that command rather than
  failing later as an opaque import error.
- **Each Worker holds only its own App's credential**, as a per-Worker secret rather than an
  account-level store. `pr-relay` cannot read the dashboard's, which is the whole reason the
  read half is a separate App.
- **The `github-token` fallback is required, not a stopgap — for three of the relay's answers,
  not for all of them.** No relay configured, or a `409` saying the App is not installed, falls
  back silently: a consumer who installed nothing still gets the surface, which is why "not
  installed" is an *answer* and not an error. A `5xx` or an unreachable relay (curl's `000`)
  falls back under a `::warning::`, because an outage must not fail a consumer's pull request
  and must not pass unremarked. **A `401`, a `400`, or a `403` on `/comment` fails the composite
  step and posts nothing**: each is a deterministic misconfiguration — an audience that is not
  the relay's exact origin, a CLI-and-relay ops-version skew, a `ref` that is not a pull
  request's — that the next run answers identically, so a fallback there posts the right verdict
  under the wrong byline forever. `/review`'s `403` falls back with a warning instead, because it
  is ambiguous with a comment-id race the relay refuses without detail. See
  [ADR 0037](../../docs/adr/0037-a-deterministic-relay-misconfiguration-fails-the-step-not-the-fallback.md).
- **`/status` falls back to the bot token only on `409`.** A `403` for a job that is not
  allowlisted is deterministic and fails the step. A relay `5xx` or `000` fails the step too,
  unlike the comment ladder above, because an App-authored `pending` followed by a bot-authored
  `success` is the mixed record the App identity exists to end. Only the reusable workflows call
  the relay for statuses; a repository that has not adopted them never calls it and keeps the
  direct post.
- **The reusable workflows build lydite from a pinned commit.** They check out `lydite/lydite` at
  a commit SHA pinned inside the callee YAML, so no pull-request input chooses the binary and no
  release or tag is needed. The cost is a Go build per run, a pin bump whenever lydite changes what
  the workflows call, and allowlisting that `lydite/actions` commit's exact SHA ref.
- **What stays open.** The `referral` job's artifact still carries a claimed-clean result that is
  not independently verified (see [`ci.md`](ci.md)). A pull request can also swap the pinned ref
  for any other allowlisted ref, so refs of superseded commits and tags must be pruned.
- **Release checklist: prune the allowlists.** On each release, remove the refs of superseded
  `lydite/actions` commits and tags from `REFERRAL_WORKFLOW_REFS`, `CLEARANCE_WORKFLOW_REFS` and
  `MERGE_GROUP_WORKFLOW_REFS`.
- **The relay is deployed and live.** `pr-relay` runs at `pr.lydite.org`, its secrets are synced,
  `vars.LYDITE_RELAY_URL` is set on `lydite/lydite`, and the lydite App is installed on this
  repository. The `github-token` fallback above stays a supported path, not a temporary one, for
  any consumer without the relay configured or the App installed. No finding appears in both
  surfaces regardless of which path is live.
- **`POST /status` is code, not yet a live route.** The deployed Worker predates it, so the
  referral status is still published by the job's own token. **The grant comes before the
  deploy**: an installation token can only narrow permissions the App already holds, so
  `statuses: write` has to be granted to the `lydite` App in its own settings — in GitHub's UI,
  outside this repository — before a Worker that asks for it can mint a token at all, comment
  included. *Requiring* the check is a different grant again and gt's side of
  [#34](https://github.com/lydite/lydite/issues/34): lydite makes the check attributable to the
  App, and decides nothing about whether a repository requires it.

## The threads

**`lydite threads` runs as a flow.** Its stages live in `internal/stages/threads`, declared by
`internal/flows/threads`; the CLI in `internal/app/threads.go` renders what the flow's `Result`
carries and reads no credential itself. Trust and the repository are declared first, before the
findings are even read — see [`architecture.md`](architecture.md)'s "The threads flow" section
and [ADR 0073](../../docs/adr/0073-threads-declares-trust-first-and-writes-only-what-it-listed.md).

**`lydite threads` owns the fetch, the delta and the apply.** It reads `--reports` (repeatable),
lists the threads already standing on the pull request, computes what reconciles them with this
run's located findings, and **always** writes that to `--ops <file>`. It applies it only under
`--apply`. The relay's `POST /review` applies the identical document, so there is one
implementation of what a fingerprint matches and what may be deleted, and two transports that
decide nothing — the argument that keeps the comment's renderer in the CLI, applied to the
threads.

**The ops document is not a report document.** It goes to `--ops <file>` and never into
`.lydite-reports/`: nothing about it is promised to a consumer, and `lydite test plan` is the
precedent for a command that reaches no verdict writing none. It is versioned, and a reader that
does not recognise the version refuses the whole of it rather than applying the half it
understands.

**Reading the prior state uses the job's own token on both paths.** The delta has to be computed
somewhere that can read the pull request, and the publish job already holds
`pull-requests: write` for the comment's fallback — so this costs no new credential. What the
relay takes over is the *write*, which is the half ADR 0022 is about.

**`lydite publish` stays pure.** Nothing about a hosting platform enters it, which is why the
threads are a separate command rather than a flag on that one.

**The marker is `<!-- lydite:finding:<fingerprint> -->`**, and the token after the prefix *is*
the fingerprint, version prefix included. The parser accepts any token and returns it verbatim,
so a thread written under a formula this binary never emitted is simply one matching no current
finding — which is what makes a formula bump self-heal in one round of delete-and-repost. Every
comment lydite writes into a thread carries the marker, including its replies, which is what
lets the sole-participant rule read the marker rather than an author. **The marker has to open
the body**: the platform's quote-reply copies the raw markdown of the comment it answers, HTML
comment included, so a marker read from anywhere would make a reviewer who quoted a thread
invisible to that rule and have their words deleted with it. The standing comment is upserted
by the same rule in all three implementations of it — `forge.FindComment`, the relay's
`findComment`, and the `github-token` fallback's `jq` in `.github/actions/lydite-comment` — so
a person quoting lydite's verdict is not the comment the next run replaces.

**`lydite is the only participant` governs both branches of a thread's life.** A claim that is
gone deletes its thread where lydite is alone in it, and is replied to and left standing where
anyone else spoke. A thread the change has made outdated is deleted and reopened at the current
line under the same rule — because the platform collapses an outdated thread behind its "show
outdated" toggle, so a thread that blocks the merge becomes one the author cannot see, which is
worse than the notification a repost costs. Outdated is a null `position` read together with
`subject_type`: a comment on a whole file has no position by construction rather than by the
change having moved, and the null alone would churn every file-level thread on every push. A delete the platform refuses takes the
someone-else-spoke path, which is why the root's delete carries the body to post instead — one
per thread, because a refusal is refused for the whole thread at once.

**Whatever lydite says in a thread it leaves standing, it says once.** Nothing ever takes such a
thread down, so a reply that did not check for itself would land on every run for as long as the
pull request is open.

**Reading the threads already standing is capped at ten pages, and reaching the cap is a
refusal.** Comments come back in creation order, so a truncated listing can hand back a thread
whose root is inside the window and whose replies are past it — which the sole-participant rule
would read as lydite's own.

**A review the platform refuses fails the publish job**, naming how many located findings
reached no surface. The findings still reach the terminal, the job log and the uploaded
`.lydite-reports/` artifact; a run that quietly posted nothing would read as a change with
nothing wrong with it.

**A review comment must anchor inside the diff's own `@@` hunks.** The web UI lets a human
comment anywhere in a changed file and the API answers `422 line must be part of the diff`.
Hunks carry three lines of context and `coverage.ChangedLines` is `--unified=0`, so lydite's set
is a strict subset — *"lydite says anchorable" implies "the platform accepts it"*, never the
reverse.

**One review per run for the line-anchored claims**, `POST /pulls/{n}/reviews` with `comments[]`,
event **COMMENT** — never REQUEST_CHANGES or APPROVE, because review approval is a different
mechanism with different rules about who may give one. The review carries no body of its own: a
summary above the threads would be a second standing verdict beside the comment that already
holds one, and a review with `comments[]`, `event: COMMENT` and no `body` is accepted (verified
against the platform).

**A file-anchored claim cannot travel in that review.** A review's comments are
`DraftPullRequestReviewComment`, which has no `subjectType` field and requires a position, and
the API answers 422 for both — verified. `subject_type: file` is accepted on
`POST /pulls/{n}/comments` instead, with an explicit `commit_id`. So a run is one review plus a
call per file-level thread, plus the replies and deletions.

**A delete the platform will not do answers 403 or 404**, and both take the answering path: 403
where the identity can see the comment it did not author, 404 where it cannot (verified against
a read-scoped identity). A reply that is itself unfound settles which of the two a 404 was — the
comment is simply gone, which is the state the delete was asking for.

**lydite can never resolve a thread.** `resolveReviewThread` needs `Contents: write`, which is
exactly what ADR 0022's two-App split forbids. A thread is therefore a *soft gate*: it blocks
the merge, and any writer clears it without touching the code.

**`lydite threads` dedups by fingerprint on read**, first occurrence wins, the drop named on
stderr. It reaches `finding.Dedup`, the same primitive every report collects through. It keeps
its own call because it consumes documents a local run wrote with no fold at all, where several
commands' documents land in one directory and no report ever saw them together.

## The dashboard's sign-in

`source/cloud-services/oauth-exchange` serves the dashboard's sign-in on `app.lydite.org`. The
`lydite-dashboard` App's user-to-server flow needs a client secret, which a static bundle cannot
hold, so the Worker drives the whole OAuth round trip. It holds that one secret and nothing else:
no private key, no `libs/github-app`, no storage, and no `console` output. It reads no repository;
the dashboard reads the ledger with the viewer's own credentials
([ADR 0009](../../docs/adr/0009-quality-history-storage-and-access.md)). The two-App split is
[ADR 0022](../../docs/adr/0022-a-vendor-operated-app-and-an-oidc-relay.md); the sign-in's design
is [ADR 0080](../../docs/adr/0080-the-dashboard-signs-in-through-a-worker-that-keeps-the-refresh-token-in-a-cookie.md).

**Four routes, and 404 for everything else.**

| Route | Outcome |
|---|---|
| `GET /auth/login` | Redirects to GitHub's authorize URL with a fresh `state` and a PKCE S256 challenge, both bound to the browser by the login cookie. |
| `GET /auth/callback` | Clears the login cookie on every outcome. No login cookie redirects to `/auth/login` without exchanging the code; a `state` mismatch is 400; an `error` parameter or a missing `code` redirects to `/`; a failed exchange is 502; a refused grant (GitHub answers 200 with an error body) is 400. On success it sets the refresh cookie and redirects to `/`. The first access token is discarded, so no token appears in a URL. |
| `POST /auth/refresh` | Trades the refresh cookie for an access token and rotates the cookie. The body is `{access_token, expires_in, token_type}`, `no-store`. A missing cookie or a refused grant is 401. |
| `POST /auth/logout` | Clears the refresh cookie and answers 204. The token is not revoked at GitHub; it expires on its own. |

**Two cookies, and why their `SameSite` differs.** `__Host-lydite_refresh` holds the refresh token:
`HttpOnly`, `Secure`, `Path=/`, `SameSite=Strict`, `Max-Age` equal to GitHub's
`refresh_token_expires_in`. No script can read it and no other site can have the browser present
it. It is the only place the refresh token exists; it is never in a response body. A GitHub reply
missing the token or its lifetime is 502 with no cookie, because that session could never be
renewed. `__Host-lydite_login` carries the `state` and PKCE verifier for ten minutes and is
`SameSite=Lax`: GitHub's redirect back is a cross-site top-level GET, which a `Strict` cookie would
not accompany. Every `__Host-` clear carries `Secure; Path=/; HttpOnly; Max-Age=0`, since a browser
ignores the deletion of a `__Host-` cookie otherwise.

**Refresh and logout answer only their own origin.** Both act on a cookie the browser attaches by
itself, so both answer 403 unless `Origin` equals the request URL's origin; a request with no
`Origin` is refused. That check does not depend on the browser honouring `SameSite`. The Worker
sends no CORS header, so no other origin can read either answer.

**A refused refresh leaves the cookie.** GitHub rotates the refresh token on every grant, so under
concurrent tabs a refused grant is most often a token a sibling tab has just spent, whose response
has already set the successor. Clearing the cookie would sign every tab out.

**Nothing is stored or logged.** Every rejection carries a generic body that echoes no code, state
or token, so none can reach a log or a proxy cache. The access token appears only in the
`/auth/refresh` body.

**The dashboard must coordinate its tabs** ([#331](https://github.com/lydite/lydite/issues/331)).
A refresh invalidates the previous access token, so two tabs refreshing independently each kill the
other's. The dashboard takes one refresh at a time across tabs under a Web Lock, shares the result
over a `BroadcastChannel`, and retries a 401 once before sending the viewer to `/auth/login`. The
Worker holds no state a tab could coordinate through, so none of this lives there.
