# lydite
lydite unifies SAST/SCA/lint/coverage gating for Rust, TypeScript, and Go projects into one CLI, run identically locally and in CI.

## Language

**Aggregate coverage**:
Coverage as a ratio of covered to coverable lines, reported at two altitudes and gated at both: per **Component**, and over the repository. Both are the same quantity — `Σ covered / Σ total` — derived from one stored measurement per component, so they cannot drift apart or disagree. It catches regressions in code the current change never touches, which is the class **Patch coverage** cannot see at all.
_Note_: a language is not an altitude. It is a grouping derived from each component's runner rather than a unit anybody declared, so gating one holds a repository to a number it never stated — and where a language holds a single component the figure restates that component's own. See [ADR 0024](docs/adr/0024-coverage-gates-the-component-and-the-repository.md).
_Note_: the language and global figures blend units that are not quite identical — a Go profile counts statements where lcov counts lines — and the global figure blends across languages. This is accepted and stated rather than hidden: the alternative is a mean of percentages, which ADR 0007 rejected for giving a 230-line unit the same vote as a 4,494-line one.
_Note_: under **Affected** selection a run measures only some components, so the language and global figures compose fresh counts with counts carried forward for components that did not run. A composed figure must say how many components it measured, because a gate that reports a number it mostly inherited is otherwise indistinguishable from one that measured everything.
_Avoid_: "total coverage", "overall coverage" for the global figure specifically — it is the global **Aggregate coverage**, and the other two altitudes are equally aggregate.

**Patch coverage**:
The coverage percentage of only the lines added or modified by the current change (HEAD vs. merge-base), gated per **Component** against that component's own aggregate **Baseline** (`patch% >= baseline%`). Catches untested new code even when the codebase is too large for it to move the aggregate percentage. Computed alongside **Aggregate coverage**, not instead of it — they catch disjoint regression classes.
_Note_: per component and not repository-wide, because a change to a well-tested component held to the repository's average is held to nothing, and one to a poorly tested component is failed for reaching the standard it already has.
_Avoid_: "diff coverage" (used interchangeably by other tools like Codecov, but this repo standardizes on "patch coverage").

**Baseline**:
The per-**Component** line counts, and the **Producer** that measured them, cached on the `lydite` branch for one **tree**, against which both **Aggregate coverage** and **Patch coverage** are gated — patch coverage has no baseline of its own.
Counts rather than percentages, because a percentage cannot be re-weighted: composing a language or global figure from components, or from a run that measured only some of them, needs each component's size and not only its ratio.
Keyed by tree rather than by commit, because coverage is a property of content and because the tree is the one identifier a pull request shares with the commit it becomes. A run measures the merged result; a squash merge lands a commit carrying that same tree, so the number the pull request already measured is the baseline for the commit it produces.
_Note_: the figures composed over the whole repository can be computed only where every component's counts are in one place. Under **Shard**s that is the fold and nowhere else, so a shard narrowed to part of the declaration reports its own components and leaves the repository-wide figures to the command that folds them.
_Note_: measuring a baseline and recording one are separate acts, and separate commands. Measuring runs the repository's own suites; recording writes to a shared branch. A repository that will not give a pull request's job a token that can push therefore records after the merge instead, and pays a measurement of the base tree for every change until it does.
_Note_: it is a **Cache**, so a miss costs time rather than information — the measurement is reproduced by checking the tree out and measuring it again. What must never happen is a miss that reads as a hit: an entry that is empty, partial, or recorded under a different quantity gates on nothing while every run reports success, which is the failure this repository has already shipped once.

**Coverable line**:
A source line that a language's own coverage tool (`go tool cover`, `cargo llvm-cov`, Istanbul) reports an entry for. Comments, blank lines, imports, and braces are never coverable — they simply never appear in a coverage report, so patch coverage's denominator (coverable changed lines) excludes them automatically, without lydite doing any language-aware filtering itself.

**Mutant**:
A single deliberate change to one line of the source under test — a negated condition, a shifted boundary, a deleted statement — introduced so the suite can be asked whether anything notices. Coverage measures execution; a mutant measures assertion, which is the thing a test that calls a function and asserts nothing does not have.
_Note_: mutants are generated only for lines in the current change, and only for lines already reported as executed, so their count is proportional to the diff rather than to the repository. A mutant on an uncovered line is skipped rather than reported: it cannot be killed, and reporting it would restate what **Patch coverage** already said about the same line.
_Avoid_: "mutation" for a single mutant — the mutation is the act, the mutant is the artefact.

**Survivor**:
A **Mutant** the suite did not notice: the code was changed and every test still passed. It is the only outcome that fails the mutation **Gate**, and it is cleared the way any gate is — by writing the assertion that kills it. A mutant whose run hangs is counted as killed rather than survived, since an infinite loop is a behaviour change something did notice.
_Note_: a **Component** whose suite was not already passing is unmeasured rather than zero-killed. Nothing can be concluded about tests that were failing before a single mutant ran, and a zero would read as a measured result rather than as a question that was never asked.
_Avoid_: "escaped mutant", "missed mutant" — other tools' vocabulary for the same thing. Also "uncaught", which reads as an exception.

**CRAP index**:
A per-function score, `comp² × (1 − cov)³ + comp`, pairing a function's cyclomatic complexity with the fraction of its statements a test executed. Coverage measures execution and nothing else, so a function nobody can follow scores full marks by being called once; the cubed term is what makes the pair a cliff rather than a slope — a complexity-12 function is 12 fully tested, 30 half tested and 156 untested. Scored in Go, Rust and TypeScript, each from a hand-rolled complexity walk rather than a pinned tool — see [ADR 0036](docs/adr/0036-crap-scores-rust-and-typescript-from-a-hand-rolled-walk.md).
_Note_: it is a **Gate**, cleared by testing the function or taking it apart. What is gated is the *delta* of how many functions sit above 30, per **Component** — never the absolute count, which would fail every repository on the day it upgrades over debt it has always had, and never scoped to the diff, which would miss a function pushed over the threshold by a change to its call site or by a deleted test.
_Note_: 30 is the threshold the definition names. It is not configurable and is not stored in the **Baseline**, so moving it is a change to what is measured rather than a knob — the reason the baseline's directory is keyed to its metric.
_Note_: the worst value is recorded beside the count and never gated. A change taking the worst function from 400 to 380 has improved nothing anybody can act on.

**Exclusion declaration**:
`[lydite:exclude_from_<gate>][<reason>]`, written as a line comment, saying one gate's finding is not evidence about this code. The gate is inside the token because the gates ask different questions of the same function: one whose coverage is taken in another process has not thereby become unmutable, and a score that is not evidence says nothing about whether the lines ran. `mutation` names an **Equivalent mutant**; `coverage` takes a function's lines out of both sides of every coverage figure; `crap` takes it out of the score alone.
_Note_: every one is a **Disqualifier**, so a change that adds one is referred and a human reads the claim. A reason is required, and a declaration that covers nothing is named rather than dropped.

**Equivalent mutant**:
A **Survivor** no test could ever kill, because the change it makes is unobservable — a deleted log line, an arithmetic rewrite with identical results over the reachable domain. Equivalence is undecidable in general, so lydite never tries to detect one: the author declares it, in a `[lydite:exclude_from_mutation][<reason>]` comment written on a line the mutant's replaced text spans, and the declaration clears the gate.
_Note_: the declaration is a suppression, and therefore a **Disqualifier**. Killing the mutant merges unattended; declaring it unkillable is referred. So the author always has a way forward and never a way around, and the annotation can add a referral but can never remove one — the rule ADR 0014 sets for anything an author asserts about their own change.
_Note_: it lives in the source rather than in a central list because any registry must key a mutant by file, line and operator, and every edit above the site would silently invalidate the claim or transfer it to a different mutant. A reason is required for the same reason an **Exemption** requires one: the annotation is the entire risk record for a mutant nobody can kill.
_Note_: a declaration covers the mutants whose replaced text contains the line it is written on, and of those the ones replacing the least. One line holds mutants at several scopes — beside `println(a < b)` sit two mutants of the comparison and one deleting the whole call — and the innermost is what somebody annotating that line is looking at, so a claim about an operator leaves the deletion still to be answered. It reaches no neighbouring statement, and a declaration covering no mutant at all is reported rather than passed over. Reaching further would let a declaration already in the tree acknowledge code a later change adds beneath it, which is excluded from the run and never counted while the change adds no line carrying the token, so nothing refers it and it merges unread.
_Avoid_: "false positive" — the mutant is real and really survived. What is claimed is that killing it is impossible, not that generating it was a mistake.

**Unviable mutant**:
A **Mutant** that does not compile. It is excluded from the denominator entirely and reported on its own, never counted as killed: a mutant nothing could build is evidence about the generator rather than about the tests, and scoring it as a kill inflates the score silently and permanently. Telling one from a kill is what the build-only variant of a **Component**'s runner exists for, since both exit non-zero.
_Avoid_: "invalid", "broken" — the mutant is well-formed as an edit; it is the resulting program that will not build.

**Linter**:
The engine backing a language's lint check: Biome for TypeScript, clippy for Rust, golangci-lint for Go. A linter fails on any finding, whether or not the change introduced it. Which rules run is Biome's from lydite, clippy's from the repository, and golangci-lint's from the repository where it has a golangci config and from lydite's default where it has none. `typescript.linter` in `.lydite/config.yml` accepts `biome` alone; the retired `eslint` value is rejected with an error rather than accepted and quietly run under Biome. See [ADR 0092](docs/adr/0092-go-is-linted-with-golangci-lint-under-the-repositorys-own-config.md).
_Note_: the TypeScript check gates on **correctness** as well as security, so it is not "security findings only" the way the other language checks are. The ESLint stack it replaced covered a different set of security rules — Node/backend heuristics with no Biome equivalent — so this is a change in what is gated, not only in what runs it. See [ADR 0008](docs/adr/0008-biome-as-the-only-typescript-linter.md).
_Avoid_: "linting mode", "the TS linter setting", describing Biome as opt-in.

**Producer**:
What actually wrote a coverage report: the Go toolchain, `cargo-llvm-cov` together with the Rust toolchain whose LLVM emits the line records, or a JavaScript workspace's own test runner and coverage provider. Recorded in the **Baseline** beside the counts, because two coverage figures are comparable only if the same instrument produced them — a runner or provider bump changes what counts as a line, and the difference then reads as a regression by whoever bumped it.
_Note_: it is deliberately not the same thing as a **Pin**. A pin is what lydite chose; a producer is what ran. They coincide for Rust, and for JavaScript they cannot: lydite will not install a test runner into the tree it is about to gate, so the producer there is the repository's own dependency, read back after the install. A producer lydite cannot identify is recorded as unknown and compares equal to unknown, which gates exactly as it did before producers existed.
_Avoid_: "instrument version", "tool version" alone — a producer is often two versions, and naming half of it compares equal across a change to the other half.

**Pin**:
The exact version of a tool lydite installs and runs, recorded in a real package-manager manifest (`package.json`, `Cargo.toml`, `go.mod`, `requirements.txt`) so Dependabot can see and bump it — never only in a Go constant. The distinguishing property of a pin is that something must be able to *age it out*: a pin nothing can bump is indistinguishable from a scanner that has silently stopped being current.
_Avoid_: "vendored version", "bundled version" (lydite vendors no tool source; it installs pinned releases).

**Quality history**:
The record of a project's quality measurements over time, accumulated across runs and rendered in the **Report** and the **Console**. Distinct from **Baseline**, which is a single cached measurement for one tree: a baseline answers "did this PR regress?", quality history answers "where has this project been trending?".
_Avoid_: "reporting" (already means uploading to Codecov/Semgrep in `action.yml`), "state" (conflates it with the cache).

**Ledger**:
A measurement record that cannot be recomputed after the fact — the toolchain **Pin**s that produced it may have moved, and the commit may no longer exist after a squash-merge. Ledger entries are append-only and are never deleted, only compacted. Contrast **Cache**.

**Cache**:
Derived data that can be regenerated on demand by re-running the tool that produced it. Losing a cache entry costs time, not information, so cache writes are best-effort and non-fatal. The per-tree **Baseline** is a cache; **Quality history** is a **Ledger**. The distinction is not stylistic: it dictates whether a failed write may be ignored.

**Node command**:
A **Component** declared with a raw `command:` and no runner whose own directory holds a `package.json`. It implies no language, yet it installs and runs through the workspace's Node and pinned package manager, so its toolchain is resolved as a TypeScript component's is.
_Avoid_: "TypeScript command" — the component declares no language, and the toolchain it needs is not one.

**Mutation state**:
One **Component**'s recorded **Mutant** verdicts and the baseline they were measured against, kept under a **Fingerprint** so a rerun measures only the mutants that have no verdict yet. It is a **Cache**: losing it costs the time spent measuring what it held, so a state that cannot be read or written is reported and the run measures everything. Only a verdict the run itself decided is recorded; a mutant its declaration acknowledges is answered from the declaration and never enters it.
_Avoid_: "checkpoint", "session" — nothing here is a place to return to, only verdicts a rerun does not need to reproduce.

**Fingerprint**:
The hash under which a **Mutation state** is valid: the contents of every file the mutants are built from, the component's runner, the provisioned toolchains, lydite's own version, the timeout and memory settings, the platform and the environment the suite runs under. Any other fingerprint discards the state. The base a change is diffed against is deliberately not part of it, because it decides which mutants are wanted and never what one of them answers.
_Note_: it covers file contents rather than a commit, so an uncommitted edit is part of what a local run measured.

**Incomplete run**:
A run that stopped before every mutant had a verdict. Nothing about it is a pass: the mutants without a verdict were never asked about, so it renders as unmeasured rather than as a result.

**Projection**:
A pre-computed rollup derived from the **Ledger**, existing so a reader of history reads one small file instead of walking every partition. Regenerable by definition, so it is a **Cache** in every respect except that its source is the ledger rather than a scanner.

**Finding**:
A located claim about the code that one edit clears. That definition is what decides who may make one: a **Gate** that names a function above the **CRAP index** threshold, a surviving **Mutant**, a scanner's rule firing at a site, a stretch of new code no test reached. Per line is not a finding — a large untested addition is one thing to do rather than hundreds, and neighbouring lines have nothing to tell them apart — and neither is an **Orphan**, whose one edit is to the component declaration rather than to the file a reader would be pointed at.
A finding is identified by what it is about and never by where it sits: an edit above it moves its line while changing nothing it claims. That identity is content-derived, so a tool rewording its own diagnostic does not make a second finding of the first.
_Note_: a finding is descriptive and never a verdict. A **Gate** that failed has already voted, and counting its findings as well would count it twice.
_Avoid_: "issue", "violation" and "error" — the first is a ticket, the second asserts a rule was broken where several gates assert only a measurement, and the third is what a run returns when it cannot reach an answer at all.

**Finding snapshot**:
The full set of **Finding**s from the most recent run, overwritten on every run. A **Cache**, not a **Ledger**: it is fully regenerable by re-scanning, and only the latest one is ever of interest. It answers "what is wrong right now, and where?"; the ledger answers "is this getting better?". Keeping findings out of the ledger is what lets quality history stay small enough to retain forever.
_Note_: because snapshots are not retained, "when did this finding first appear?" is deliberately unanswerable today. Answering it later means promoting findings to a ledger of their own, keyed by the identity each one already carries — an additive change, which is why the split is the cheaper starting point.

**Duplicate**:
A **Finding** about a function a change adds or modifies that structurally resembles another function in the same language — one already in the tree that the change did not touch, or another the change adds. A modified function is a duplicate only of a candidate it did not already resemble before the change, because what is claimed is what the change introduced. Resemblance is a comparison of syntax shape with local names and literals set aside and the names of what the function calls and which fields it reads kept, so a renamed copy, or one with a small edit, is a duplicate and a different body of the same shape is not. It is located on the new function, and one edit clears it: calling the **Reuse candidate** instead.
_Note_: it is measured, not gated. Its row votes on nothing and never refers, because whether a resemblance is a defect is a judgement and not a measurement; its thread is a soft gate like any finding's, which is how a person says the resemblance is fine. A function that does the same job in a different shape is not a duplicate and is not found.
_Note_: the comparison is against the tree the change produces, never the one it started from, so a function moved to a new path is not a duplicate of its own old location.
_Avoid_: "clone", the detector literature's word for a textual relation between two fragments, and "copy-paste" — a renamed or edited copy counts, and the author need not have pasted anything. Also not the twin-component "duplicate" in `scan`'s plan, which is a component scanned once under another's name.

**Reuse candidate**:
The existing function a **Duplicate** resembles, named in the finding's message with its path and how closely it matches. It is what the author is pointed at, and it is deliberately not part of the finding's identity: refactoring or moving it must not make a standing finding look new.
_Avoid_: "original" — nothing says which of two similar functions came first or is the better one.

**Dependency advisory**:
A **Finding** whose subject is a package the project depends on rather than a line the project wrote — a vulnerability record against a crate or module, a licence a dependency carries, a version a policy bans. It is located at the manifest or lockfile line naming that package, because that is where the one edit which clears it goes: editing the call site clears nothing. So a change that bumps a dependency into an advisory carries the claim on the line it touched, and a change that touches no manifest finds it in the standing comment as pre-existing debt.
_Note_: its identity is the advisory's own identifier with the package and version, and not the text of the line it sits on. A lockfile line names a package and cannot tell two advisories against one package apart — the one place a scanner's identity is not read from the source it fired on.
_Avoid_: "vulnerability" as the general term — licence and ban advisories are neither vulnerabilities nor security claims, and a word that covers only the first leaves the other two unnamed.

**Dependency delta**:
The set difference between a manifest's base-side and head-side `{package, version}` pairs — read with `git show <merge-base>:<path>`, no worktree — classified into added packages, removed packages, and version pairs that changed. Covers `go.mod`/`go.sum`, `Cargo.lock` and `package-lock.json`; a change touching a yarn, pnpm or pip manifest is never measured, and neither is a manifest this reads fails to parse — both make the delta unmeasured, which **disqualifies** rather than exempts, the same "a gate that could not run never renders as one that passed" rule the licence gate follows.
_Note_: an added package is one whose name appears in the head-side set and not the base-side set, direct or transitive — never a version change on a name already present. It is a **Disqualifier**: #23's complaint is new untrusted code entering the tree, and a removed package is the opposite of that, so removal alone never disqualifies.
_Note_: a version pair's classification (patch, minor, major, not comparable) feeds the version-bump **Exemption**'s `versions: patch-and-minor` condition, never the disqualifier — a major bump on an already-present package is not an addition. A pre-1.0 package (`0.x`) that bumps its minor or patches within the `0.0` line classifies as not-exempt regardless of the raw semver arithmetic, because SemVer itself treats both as unstable.
_Avoid_: "dependency bump" alone for the disqualifier — a bump is a version change and never trips it; only a new name does.

**Ruleset identity**:
The lydite version and a hash of the effective ruleset — the configuration as lydite read it, the **Component** declaration, and the **Pin**s — carried by every report document and **Ledger** record, so a reader can tell whether two numbers were produced under the same rules. It is identical locally and in CI on one tree. A record measured before it existed, or folded from documents that disagree, has none, and is never given a guessed one.
_Note_: it covers what lydite declares and nothing a scanner discovers in the tree on its own — a `deny.toml`, a Biome config, a toolchain read from a manifest, Semgrep's registry ruleset. A matching identity says lydite's rules were the same, not that every tool saw identical input. See [ADR 0083](docs/adr/0083-a-ruleset-identity-hashes-what-lydite-declares-and-is-carried-from-the-run-that-measured.md).
_Avoid_: "ruleset version" for the hash — the version is lydite's own; "config hash" — the hash covers more than the configuration.

**Gap**:
An interval in the **Quality history** where a run happened but its ledger append did not land (a push race, a token scope, a branch-protection rule). Because ledger writes are non-fatal, gaps are possible by design — so they are recorded explicitly and rendered as a break in the trend line. The governing invariant is not "there are no gaps" but *the ledger never lies about its own completeness*: a chart that shows where data is missing is trustworthy, one that interpolates across a hole is not.

**Component**:
The unit lydite schedules, builds, tests, scans and gates: one language rooted at one directory, declared in `.lydite/components.yml`. Components are what run in parallel, grouped into **Shard**s — one shard locally, one per CI matrix job — and a component carries its runner, the services that runner needs, and its per-component opt-outs.
A component is **the unit that language's own build tool treats as a whole**: a Cargo workspace, a Go module, a JavaScript workspace. It is not a deployable, and the two come apart routinely — eleven crates behind one `cargo --workspace` invocation are one component, because splitting them means compiling eleven times and provisioning eleven copies of everything the suite needs. Splitting below the build unit costs far more than the parallelism it buys.
_Note_: the declaration is the only thing lydite reads to decide what a repository contains. Nothing walks the tree for manifests: a component's `dir` is where its language's checks run, and its runner is what says which those are. A vendored `Cargo.toml` no component builds is not a crate lydite audits, and a repository declaring nothing is one `lydite scan` refuses to run over rather than one it reports as clean.
_Note_: components are declared rather than derived, so the declaration is reviewable and its history records every change to what gets tested. A source file under no component's directory and under no declared exclude is an **Orphan**, and reporting one is a **Gate** — the author clears it by declaring a component or excluding the path. Without that check a declared list fails open: nothing breaks when it goes stale, so new code is simply never tested and the build stays green.
_Avoid_: "package", "module", "project", "workspace" — each already names something specific in one language's tooling, and a component is the thing that spans all three. Avoid "service" for a component: a component may contain several services, and `services` names what its tests depend on.

**Orphan**:
A source file under no **Component**'s directory and under no declared exclude. Orphans are what keep a declared component list from failing open: without the check, a directory nobody declared is tested by nobody while every run reports green. Reporting one is a **Gate** — the author clears it by declaring a component or by writing the exclude, and the exclude is the reviewable statement that this code is tested by nobody and somebody decided that.
_Note_: it is a question about paths alone, deliberately. It reads no manifest and parses no source, which is what lets it catch a whole undeclared directory that has no manifest in it yet — the case detection cannot see at all. A file counts only if it is written in a language lydite has a runner for: a `README.md` or a shell script is not code any component could claim, so requiring an exclude for one would be paperwork for a question lydite cannot act on.
_Avoid_: "untracked" (git's word, and an orphan is usually tracked), "uncovered" (that is coverage's), "unowned" — ownership is a people question and this is a testing one.

**Shard**:
A set of **Component**s lydite runs in one process. Locally there is exactly one shard holding every selected component; in CI there is one shard per matrix job, and the grouping is lydite's to compute rather than the workflow author's to maintain by hand. A shard is the unit of *distribution*; the **Scheduler** inside it is the unit of *concurrency*.
_Note_: a shard holding several components is the case that keeps the scheduler honest. If a matrix job only ever held one, the port lock would never be contended anywhere automated and every test of it would pass vacuously — so the grouping is deliberately produced, not merely tolerated.
_Note_: the grouping is forced rather than tuned. A shard is a **conflict group** — components sharing a published host port, or rooted at overlapping directories, together with everything transitively in conflict with them — so a conflicting pair is always serialised by the **Scheduler** inside one shard rather than split across two jobs that a runner may place on one host.
_Note_: a shard reports exactly the components it is **responsible** for and nothing about any other, so every declared component appears exactly once across the shards. That is what makes a dead shard detectable: completeness is a question about the declaration, asked once when the shards' documents are folded, and never about any single shard. A shard's own document is partial by construction and is not a defect. See [ADR 0026](docs/adr/0026-a-shard-reports-what-it-owns-and-the-fold-decides-completeness.md).
_Avoid_: "pod" (Kubernetes' word, and lydite touches none of it), "batch" (suggests sequential processing), "job" — a matrix job *runs* a shard, and conflating the two loses the local case, where there are shards and no jobs at all.

**Scheduler**:
What runs a **Shard**'s components concurrently, bounded by `--concurrency` and by a lock on each host port a component's compose services publish. Its only ordering constraints are physical: two components publishing the same host port run one after the other, and nothing else serialises anything.
_Note_: the lock is keyed on ports rather than service names because the conflict is physical — two components each calling a service `db` on different ports do not conflict, and a `db` and a `postgres` on the same port do. `depends_on` is an invalidation edge and never a build-order one: the scheduler does not read it, because lydite passes no artifact between components and ordering them would cost parallelism to express a claim their author never made.
_Avoid_: "queue" (the constraint is a resource lock, not arrival order), "pipeline", "dependency graph" — there is no execution graph, deliberately.

**Affected**:
The set of **Component**s a change could have broken, and therefore the set a pull request runs. A component is affected when the change touches its directory, touches one of its `watch` paths, touches a component it `depends_on` transitively, or touches an **Invalidator**. Pushes to the default branch run every component regardless, which is what makes selecting an optimisation with a bounded failure rather than a correctness mechanism: a forgotten `depends_on` edge surfaces one merge late instead of never.
_Note_: the default on ignorance is to widen, never to narrow. A changed path matching no component, no `watch` and no invalidator selects **every** component, mirroring the way a change matching no **Exemption** is referred. This is what keeps the invalidator list from being a safety mechanism that rots — a gap in it costs a slower run, never a missed one.
_Note_: a component rooted at `.` is selected by containment like any other, but does not count as having matched a path. `dir: .` says where a component is rooted, not that it tests every file in the tree; treating it as a match would let one declaration switch the widening rule off for a whole repository.
_Avoid_: "impacted", "dirty", "changed components" — the change touches files, not components, and the whole point is the inference between the two. Avoid "affected selection" as a noun for the mechanism; the components are affected, and selecting them is what lydite does.

**Invalidator**:
A path that makes every **Component** affected, whatever else the change touches. Its purpose is to override a **Component** `dir` match that is too narrow — a lockfile inside one component's directory decides what every component in the tree resolves to, so a match on that directory alone understates what the change can break.
_Note_: the set is built in and cannot be removed or added to. Lockfiles, manifests and toolchain files are matched at any depth, because one matters wherever it sits; `.lydite/` stays anchored to the scan root, because that is the only place lydite reads its configuration from — the same floor argument as the built-in **Disqualifier** set, since a repository able to drop `.lydite/**` from its invalidators could make a change to its own component declaration run nothing. There is no declarable form because `watch` already says "this outside file invalidates me", one level down, and a second mechanism for it would be surface bought with nothing.
_Avoid_: "global watch" (`watch` is per component and this is not declarable), "trigger", "wildcard".

**Proving ground**:
A repository that exists only to be run against, holding the shapes lydite must handle rather than code anyone deploys. It is the ground truth for behaviour that is not a function and so cannot be unit-tested — a CI matrix fanning out, affected selection over a real diff, two components contending for a port — and for the languages lydite's own repository cannot exercise. Its correct verdict is not all-green: a gate that never fires against it is a gate nothing has observed.
_Note_: it is deliberately awkward. Every shape in it is one that changed a design decision, so tidying one removes the evidence for that decision. What keeps it honest is being run on a schedule by the tool it validates — a proving ground nothing exercises drifts silently, and a stale one is worse than none because it still reports success.
_Avoid_: "fixture" and "test data" for the repository as a whole — both suggest something living inside the tree under test, and the point is that lydite runs against it as a foreign repository. Avoid "example" and "demo": nothing here is meant to be copied or shown.

**Gate**:
A check a change must satisfy to merge, which the change's author clears by doing more work — adding an assertion that kills a surviving mutant, raising patch coverage. Gates are meant to be iterated against, including by an agent, because every way of satisfying one improves the code. Contrast **Referral**.
_Note_: a gate that could not run must never render as one that passed, and a measurement taken without being gated must not render as one either. Both are distinct statuses in the report and in `--json`, because a workflow that forgot to ask for a gate otherwise reports the same green as one that ran it.
_Note_: a review thread on a **Finding** is a *soft gate*. It blocks the merge while it is unresolved, and any writer can clear it without touching the code — which is what makes a false positive survivable rather than an argument about whether to switch the gate off. lydite opens and closes its own threads and can never resolve one: resolving needs a permission the **Relay** deliberately does not hold.
_Avoid_: using "gate" for the whole of lydite's verdict — a referral is not a gate.

**Declined**:
A concern the repository chose not to run at all, stated by the run itself rather than inferred
from an absent artifact — the command still writes its report document, carrying one row that
says the run was declined. It is its own status: distinct from `unmeasured` (an input that went
missing — no tooling, no report, a path-filtered job) and from a **Gate** that ran and passed. A
declined section renders as a section saying so, votes on nothing, and does not make the
**Surface**'s headline claim no verdict came from it.
_Note_: contrast a per-component opt-out (`mutation: false` in a component's declaration), which
is a **Gate**'s own row inside a section that still ran for every other component — that stays
`context`, because the amber a gate that could not run wears is not what a decision the
repository stated deliberately should cost.
_Avoid_: "opted-out", "skipped" — both describe the CI job rather than what the report says;
"unmeasured" — that word is reserved for an input that went missing, not one the repository
refused on purpose.

**Referral**:
lydite's decision that a change needs human review before it merges. A referral names no defect and is not an accusation: most referrals mean only that no **Exemption** matched. It makes no demand, so unlike a **Gate** there is no work that satisfies it — the author can still change the change until it matches a declared shape, but nothing they can do to *this* change clears it. It is also the only lydite verdict that is pending rather than terminal: it is resolved by a **Clearance**, which lives outside the repository.
_Avoid_: "escalation", "block" (a referral asserts nothing is wrong), "warning" (a referral is not advisory — nothing merges past it), "failure" (a **Gate** fails; a referral does not).

**Exemption**:
A declared shape of change that merges without a **Referral** — a README-only edit, a dependency bump with a clean SCA run. Exemptions are an allowlist: a change matching none of them is referred, so the set states positively what may merge unattended rather than trying to enumerate what may not. The set is therefore the whole risk model; there is no separate score or threshold.
_Avoid_: "rule", "ignore", and especially "suppression" — a suppression is a finding-level annotation in the scanned code, and an *input* to referral rather than a way around one.
_Note_: a change that alters the exemption set may alter nothing else. That isolation is a **Gate**, not a **Referral** — the author clears it by splitting the change — and it exists so the exemption set's history is the complete record of what may merge unread, rather than something a reviewer has to notice inside a larger change.

**Disqualifier**:
Evidence in a change that vetoes any **Exemption** match, so the change is referred however boring its shape. Disqualifiers are not measurements of the code: they are signs that something tried to make a verdict go away — a net-new suppression annotation, a newly skipped test, an edit to lydite's own configuration or to CI. They live in their own list rather than as conditions inside each exemption, because otherwise every future exemption would have to remember every disqualifier and forgetting one would be silent. The built-in set cannot be switched off; a repo's own list only adds to it.
_Note_: a disqualifier must be readable off the diff. Anything the author merely *asserts* about their own change — a commit-message marker, an "equivalent mutant" annotation — may add a referral but may never remove one, since an agent can simply decline to assert it. See [ADR 0014](docs/adr/0014-evidence-only-referral-matching.md).
_Avoid_: "veto rule", "blocker", and using it for a **Gate** failure — a failing gate is the author's to clear, a disqualifier is not.

**Clearance**:
A human's resolution of a **Referral**, bound to the exact revision it was given for. The revision is one commit, not the tree it produces and not the shape of the verdict: a clearance carries no notion of two revisions being "the same change", so any further change to the branch — a rebase that alters nothing, included — voids it. A clearance is never standing permission for a pull request.
The human is someone with write access to the repository, established from the hosting platform rather than from anything the commenter says about themselves. That is a floor and not the whole of the trust: whoever holds the repository's credentials can give a clearance, which is what makes it conventional today.
_Avoid_: "approval" — GitHub's review approval is a different mechanism, with different rules about who may give one.

**Surface**:
Where lydite's verdict is put in front of the person whose change it is about. There are two, and one rule separates them: **the comment carries what is true of the change; the review carries what is true of a line.** The comment is a standing one on the pull request, carrying every concern lydite has — the **Referral**, the scan, the suites and coverage — as one collapsible section each, replaced in place on every push rather than appended to. The review is one thread per **Finding** that reaches the change, sitting on the line or the file it is about. Both are rendered from the report documents the runs wrote, so neither can disagree with what the terminal printed.
_Note_: no finding appears in both. Which surface a finding belongs to is decided by how precisely it reaches the change, which the **Gate** that made it already recorded — so the two renderers need no knowledge of each other. A finding that reaches the change nowhere is the comment's.
_Note_: a concern the surface could not read renders as a section saying so. A section that quietly disappears is indistinguishable from a concern that passed, which is the one way a surface lies — the same rule a **Gate** that could not run follows.
_Note_: the **Clearance** status is not part of the surface and does not wait for it. A commit status is published as soon as the referral is decided, so a human can begin resolving one while the suites are still running.
_Note_: the comment links to the **Report** a run uploaded, and carries nothing of it but the link. A report the workflow expected and did not get renders as one line saying so, never as a section: the Report is not a **Gate**, so its absence is stated and moves no verdict.
_Avoid_: "report" for the surface — the **Report** is the file `lydite report` writes, and a run's JSON outputs are its report documents. Also "the surface" for `docs/design/`'s surface *specifications*, which are the drawings rather than the thing.

**Relay**:
The vendor-operated service that posts the **Surface** on a consumer's behalf, so a CI job needs no credential of its own. The job presents the identity token its platform minted for that run; the relay establishes from that token alone which repository and which pull request may be written to, borrows the narrowest possible permission for exactly that, writes, and discards it. It stores nothing.
_Note_: what makes it worth having is what a job does not hold. Running a suite and writing a verdict in one job otherwise needs a token that can push, in a job executing the change's own code; a job holding no such token cannot write anywhere, whatever it runs.
_Note_: it is optional, and a consumer who has not installed lydite's app still gets the surface — posted by their own workflow, under their platform's generic identity. What they lose is whose name is on it.
_Avoid_: "server", "backend", or "the lydite service" — each suggests something that holds your data, and holding none of it is the point. See [ADR 0022](docs/adr/0022-a-vendor-operated-app-and-an-oidc-relay.md).

**Report**:
The single self-contained HTML file `lydite report` writes: one run's results, and the history of the branch it is compared against. It needs no credential and no network to open, and its history is whatever of the **Ledger** is already on disk. The standing comment links to it; nothing else of it reaches a **Surface**.
_Avoid_: "dashboard" — that is the **Console**; "report document" — the JSON a run writes, which the Report reads.

**Console**:
The separate, hosted product that looks across many repositories and their live state — pull requests, dependency updates, workflows — signing a viewer in with GitHub. Its per-repository view renders the same widgets as the **Report** over a different **Data source**. It is not part of lydite.
_Avoid_: "the dashboard" without saying which; "lydite" for the Console.

**Data source**:
What the **Report**'s and the **Console**'s widgets read through. The two products differ only in theirs: the Report's reads data `lydite report` inlined into the file; the Console's reads repositories through GitHub. A data source can answer that there is no history, no access, or that it is rate limited, and says how old its answer is.

**Contract**:
The published, versioned description of every JSON document lydite serialises — the **Ledger**'s records, its **Projection**, the **Finding snapshot**, each run's report documents and the hand-offs between lydite's own CI jobs. It is generated from the Go types that write those documents and held in one schema, so a reader built from it and the writer cannot drift: a change to either fails CI until the schema is regenerated. Changing it is a compatibility decision rather than an internal edit.
_Note_: the schema's version is the name of the directory that holds it, never a field inside a document; a document carries no version of its own.
_Avoid_: "format" for the published description — a format is what is on disk, a contract is what readers may rely on; "API".

## Flagged ambiguities
**"Threshold"** for referral — there is none, deliberately (the **CRAP index**'s 30 is a **Gate**'s threshold and says nothing about referral). Because **Exemption**s are an allowlist and the default is to refer, lydite computes no riskiness score and has nothing to tune. `coverage.tolerance` and `coverage.patch.tolerance` are **Gate** knobs and say nothing about whether a change is referred.

**"Threshold"** — the original patch-coverage feature request proposed a `coverage.patch.threshold` config (an arbitrary fixed percentage per language). This was superseded: patch coverage has no independent threshold — it always gates against the component's aggregate baseline (see **Patch coverage**). Only an `enabled: bool` (default `true`, opt-out) remains in config.

## Example dialogue
> **Dev:** If a PR adds 9 new lines with 0% patch coverage, does lydite fail it?
> **Domain expert:** Only if the baseline for the **Component** those lines are in is above 0% — patch coverage gates against that component's own baseline, not a fixed number. If the component has no baseline yet (first time seen), it's reported informationally and doesn't fail, same as aggregate coverage's new case.
> **Dev:** What about a changed comment line — does that count against patch coverage?
> **Domain expert:** No — it's never a coverable line, so it's excluded automatically once we intersect changed lines with what the coverage tool actually reports.
