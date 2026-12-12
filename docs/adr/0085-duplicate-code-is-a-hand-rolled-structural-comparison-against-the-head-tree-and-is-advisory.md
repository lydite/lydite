# Duplicate code is found by a hand-rolled structural comparison against the head tree, and the signal is advisory

An agent asked to add behaviour tends to write a new helper beside an existing one that already does
the job, with a renamed variable or one changed line. Nothing lydite measures notices: coverage,
CRAP and mutation each ask a question about the code a change adds and none asks whether the repository
already has it. This records how lydite answers that, what it compares against, what it refuses to
claim, and why the answer is a measurement and not a gate.

## Decision

### What a duplicate is

A duplicate is a function a change adds or modifies that structurally resembles another function in
the same language: one in the tree the change did not touch, or another the change adds. Two functions
in different languages are never compared.

A function is *added* or *modified* when a changed line (`coverage.ChangedLines`) falls inside it, so a
function changed only by deleted lines is not examined. An added function is compared with no further
check. A modified function is reported only when it did not already resemble the same candidate at the
merge-base: the finding is about what the change introduced, as CRAP gates a delta and never the
absolute count. Without that, a one-line fix to a function that has always resembled another, or a
body edit across twenty of them, would open a thread each.

A modified function's counterpart at the merge-base is the function with the same qualified name in the
same file, following the renames git detects. Rename detection is requested explicitly in lydite's own
invocation and never read from the caller's git configuration, so a local run and a CI run agree. A
function with no counterpart, because it was renamed, because its file was missing at the merge-base, or
because that file could not be parsed there, counts as added. A rename is a new identity here, so a
sweep that renames the functions themselves opens the threads their resemblances give them.

The comparison is over normalised syntax subtrees. Local variable names and literals are normalised
away, so a renamed copy still matches. The names of what a function calls and the fields or selectors
it reads are **kept**, so two struct-literal mappers that copy different fields, or two constructors
that call different things, do not match. A pair is reported only when its subtree similarity clears
a threshold and the two share something to corroborate it: an overlapping callee set or the same
signature shape. A function below a minimum size is never compared, so a getter or a one-line wrapper
matches nothing.

The threshold and the size floor are `.lydite/config.yml` knobs, read from the tree under scan like
every other scan knob, and both are part of the [ruleset identity](0083-a-ruleset-identity-hashes-what-lydite-declares-and-is-carried-from-the-run-that-measured.md).
Their defaults are per language, because a `go/ast` tree and a tree-sitter tree differ in node
granularity and one number would not transfer: Go's are calibrated against a committed corpus of known
true and false positives drawn from replaying this repository's history, Rust's and TypeScript's against
the proving ground, which holds the shapes this repository cannot.

### What it compares against

The candidates are every function in the **head tree** that sits in a file of a declared component and
that the change did not add or modify. Files under no component are not candidates: the orphan gate
already reports them. A function the change modifies counts as new, and the new functions are also
compared with each other. A function moved to a new path leaves its old location absent from the head
tree, so a move cannot match itself.

Test code is excluded from both sides: Rust and TypeScript through `Grammar.TestFile` and
`Grammar.TestModule`, Go by the `_test.go` rule, which the tree-sitter classification does not cover.
Generated files are excluded by the header marker the coverage gates already honour, and testdata by
path.

When a finding's new function resembles several candidates, the one named is the highest similarity,
ties broken by path and then name, so the message is deterministic.

### How it is built

It is hand-rolled, with no external tool, no model and no network, the way
[ADR 0036](0036-crap-scores-rust-and-typescript-from-a-hand-rolled-walk.md) builds CRAP. Go is read
through `go/ast`, and Rust and TypeScript/TSX through `internal/treesitter`; both feed one
language-neutral normalised tree and one similarity core. Each front end names the grammars it handles
and refuses the rest, rather than letting a grammar fall through to another's rule. Python is not
covered, because `scan` has no Python checks and a Python component renders as unscanned.

### Where it runs

As a stage of the `scan` flow, which makes twelve where
[ADR 0067](0067-scan-runs-as-eleven-single-responsibility-stages-walking-components-in-their-own-body.md)
counts eleven. The gate is named `duplication`, because `duplicate` already names a twin component in
the scan's plan. It needs the changed lines, the diff base, the configuration and the component plan,
and no other stage's findings. `flow.Run` is deliberately sequential and stays so; any parallelism is
inside the stage, across files.

- **One row per component.** A component whose language has no front end renders `unmeasured` naming
  the language, never a clean row over code nothing compared.
- **No diff base.** There is nothing new to compare, so the row renders `unmeasured` naming
  `--diff-base`, with no findings and no counts. That is the ordinary case for a bare local `lydite scan`
  and for a default-branch scan, so the row reads amber there.
- **Switched off.** With the stage disabled in configuration it contributes no row, as a switched-off
  Semgrep or secrets stage contributes none.
- **A file that cannot be parsed.** It is skipped and named in the row's detail and on the diagnostics
  stream, and it contributes neither candidates nor new functions. The signal loses candidates and
  never invents findings, and a standing thread is not deleted and re-posted because one file stopped
  parsing. Nothing is marked crashed: the one reader of a crash is the ledger's record stage, which does
  not read this gate.

### Identity and surface

One finding per new function that has a match, however many existing functions it resembles. The
`Site` is the new function's qualified name, so a finding survives edits to its body and a rename is a
new finding. The component is the one the scan reports the file under, which for a file two twin
components share is the first. The reuse candidate, its path and the similarity are in the finding's
message and never in the fingerprint, so refactoring or moving the candidate cannot make a standing
finding look new. A new function that resembles no existing candidate but resembles another new function
is one finding for that pair, on the one that sorts later by path and then qualified name, so
reordering the two in a file moves nothing. A new function that already has an existing candidate is
reported against that candidate and not again against its sibling. No source text is carried in the
`Site`.

The anchor is the first changed line inside the new function, never the function's own first line: a
body-only edit leaves that line outside the diff, and a review thread on a line the platform does not
hold is refused, which fails the publish job.

### Advisory

The row is `context`: it votes on nothing, never refers, is not a disqualifier, and is not an input to
any quality index. It does carry findings, which departs from the rule in `findings.md` that a gate
emits findings where its row fails, because a duplicate is a located claim one edit clears and the
thread is the only place it can be read beside the code. A `context` row with located findings shows a
count line pointing at the threads, as a failing row does, so the comment is never silent about
findings whose thread could not be posted.

Each finding is a review thread ([ADR 0031](0031-a-located-finding-is-a-review-thread.md)), and a thread
is a soft gate wherever a repository requires conversation resolution. A push that removes the
duplication removes the thread where lydite is its only participant, and otherwise answers it and
leaves it standing. lydite reads no resolution state, so a thread a person resolved without a reply
and whose anchor line a later push touches is posted again, exactly as for every other finding.

No in-code marker silences a duplicate. An author's claim may only add a referral and never remove
one ([ADR 0014](0014-evidence-only-referral-matching.md)); this signal removes nothing, but a marker
would let whoever wrote the duplicate silence the finding about it and would blind the measurement of
how often the signal is right.

### Not recorded in the ledger

A duplicate is relative to a change. `lydite test record` runs on the default branch, whose `scan` has
no diff base, so the gate is `unmeasured` on the only run that writes the ledger and the open-findings
snapshot. The gate is absent from every language's findings-gate list, which prevents a seeded zero that
would read as a clean measurement of something never measured, and the record stage drops it explicitly,
so a recording fed a scan that did have a diff base writes neither counts nor transitions for it.
Duplicates reach the Report from the run's own `scan.json`.

## Rejected

**Wrapping dupehound.** Its token 10-gram windows fail on small functions: a one-condition change in a
14-line helper dropped similarity to 50% and a one-statement addition to 44%, below its default, so
neither was reported. It also adds a pinned Rust binary with a single maintainer and its own manifest,
and it matched moved functions against their old locations.

**Wrapping jscpd's structural mode.** Its subtree comparison kept the same edits near 0.78, which is
why the comparison here is over subtrees, but it is a Node tool needing its own pin and manifest.
Its semantic mode downloads a 548 MB embedding model, which a single static binary that behaves
identically locally and in CI cannot carry.

**A semantic or model-based comparison.** Embeddings and an LLM can find a function that does the same
job in a different shape. They are non-deterministic, cost money and need a model or the network, and
lydite's gates are deterministic. That case is not detected, and is left to a step that happens before
the code is written.

**Comparing against the merge-base tree.** A function moved with edits matches its own deleted
location, which produced nearly every false positive in the evaluation.

**Counting every modified function as new.** It turns resemblances a function has always had into
threads on unrelated work.

**Marking a gate crashed on an unparsable file.** Nothing reads the mark for this gate, and the
alternative reading of a zero-finding run deletes every standing thread and posts it again on the next
good run.

**A gate or a referral.** Whether a resemblance is a defect is a judgement. The signal's precision is
unmeasured, an author has no honest way to clear a heuristic, and a gate here teaches an agent to
perturb a line until the detector is quiet instead of reusing the helper.

**A concurrent stage, or a command of its own.** Concurrent stages reverse the engine's written
position. A command of its own costs a report document with pinned keys, an upload, a publish
expectation, a reader on the record stage and a step in the external `lydite/actions` workflow. The
`scan` job runs beside the build and the tests and finishes well before them.

**Recording duplicates in the ledger.** See above: the run that writes it has nothing to compare.

## Consequences

- A function that reinvents an existing one in a different shape is invisible to this signal, and a
  green row says nothing about it.
- Struct mappers or constructors that share both shape and the names they use are still reported; the
  calibration measures how often.
- A repository that requires conversation resolution has a soft gate per finding. A false positive
  costs one resolution, and a resolved thread is not a recorded state, so it can return.
- A standing thread keeps the reuse candidate it first named, because a standing fingerprint is never
  re-posted, so it can name a path that has since moved.
- A repository with Python components gets nothing from the signal until `scan` checks Python.
- Duplicates have no history: no trend and no first-seen date, since nothing is written to the ledger.
- A bare local `lydite scan` and a default-branch scan show an `unmeasured` duplication row.
- The ruleset identity hashes the parsed configuration with defaults applied, so each language's
  calibrated defaults, and the default for whether the stage runs, move the identity of every
  repository that did not set them. Every coverage, CRAP and mutation series it stamps is therefore
  compared across a changed identity at that point.
- A file the parser cannot read silently narrows the corpus, visible only in the row's detail.
- The `lydite/actions` workflow is untouched, because the stage runs inside the existing `scan` job.
