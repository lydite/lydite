# Layout

> **The annotated directory tree** — every package and top-level path, and which reference
> or rule governs it.

```
source/cli/                       # the Go module (module path lydite/lydite); every go command runs here
source/cli/cmd/lydite/            # main.go only: the binary's version stamp and a call to internal/app
source/cli/internal/app/          # the lydite CLI: every command, the App, and the exit codes
source/cli/internal/contract/     # the report documents lydite publishes (measurements, mutants, scan, ledger), as contract types
source/cli/schema/v0/             # the JSON Schema of the contract documents; the directory is the schema version (see its README)
source/cli/internal/selfupdate/   # lydite's releases as go.vipengele.org/update reads them (see ADR 0084)
source/cli/internal/flow/         # the flow engine: stages, bindings, conditions and policies
                                  #   (see architecture.md)
source/cli/internal/stages/       # per-concern stage packages a flow definition wires together,
                                  #   generic (trust, scm) and domain (clearance, scan, review) alike (see architecture.md)
source/cli/internal/flows/        # one package per command's flow declaration, e.g. clearance, scan, review
                                  #   (see architecture.md)
source/cli/internal/stages/report/ # read-run, locate, read-history, render, write: lydite
                                  #   report's five stages (see quality-history.md)
source/cli/internal/flows/report/ # the report flow declaration (see architecture.md)
source/cli/internal/reportbundle/ # the page the binary embeds: a placeholder, replaced by the release
                                  #   build with source/web/report/dist/index.html (ADR 0089)
source/cli/internal/stages/publish/ # gather-reports, build-comment, write-comment: lydite
                                  #   publish's three stages (see architecture.md and surface.md)
source/cli/internal/flows/publish/ # the publish flow declaration (see architecture.md)
source/cli/internal/stages/mutation/ # the stages lydite mutation and lydite mutation merge run
                                  #   (see architecture.md and mutation.md)
source/cli/internal/stages/shards/ # the generic shard-reading stage lydite test merge and
                                  #   lydite mutation merge both read through (see architecture.md)
source/cli/internal/flows/mutation/ # lydite mutation's, lydite mutation merge's and their
                                  #   record's flow declarations (see architecture.md)
source/cli/internal/shard/       # the shard domain value: one report directory's document for
                                  #   one command, or why it could not be read (see architecture.md)
source/cli/internal/stages/queue/ # load-event, resolve-base, recompute-decision, mint-token,
                                  #   submit-comparison: lydite clearance queue's five stages (see architecture.md)
source/cli/internal/flows/queue/  # the queue flow declaration (see architecture.md)
source/cli/internal/relay/        # the pr-relay client: minting an Actions OIDC token and
                                  #   submitting a merge-group comparison (see referral-and-clearance.md)
source/cli/internal/stages/threads/ # find, list, plan, write and apply a pull request's review
                                  #   threads (see architecture.md)
source/cli/internal/flows/threads/  # declares the threads flow (see architecture.md)
source/cli/internal/stages/release/ # resolve-tag, previous-tag, read-commits, judge: lydite
                                  #   release check's four stages (see architecture.md)
source/cli/internal/flows/release/  # the release flow declaration (see architecture.md)
source/cli/internal/trust/        # the sealed TrustedContext a run's identity and credential are
                                  #   decided into, once, from the environment (see architecture.md)
source/cli/internal/test/measure/ # coverage/CRAP figures and rows, shared by lydite test's own
                                  #   run and by test merge folding a matrix of shards (see architecture.md)
source/cli/internal/test/run/     # the scheduler, execution engine, flaky-gate engine and
                                  #   toolchain provisioning lydite test's Run stage composes (see architecture.md)
source/cli/internal/reviewdecision/ # the referral decision review, clearance and clearance queue
                                  #   all recompute (see referral-and-clearance.md)
source/cli/internal/ui/           # the output grammar every command renders through, plus --json
                                  #   and the standing PR comment (see surface.md)
source/cli/internal/referral/     # exemptions, disqualifiers, the referral decision (see referral-and-clearance.md)
source/cli/internal/clearance/    # the comment surface and the clearance decision (see referral-and-clearance.md)
source/cli/internal/apisurface/   # a Go module's exported API, compared between two trees (see referral-and-clearance.md)
source/cli/internal/rustapisurface/ # a Rust crate's public API, compared via cargo-semver-checks
                                  #   (see referral-and-clearance.md)
source/cli/internal/declaration/  # the breaking-change claim, read from a commit message or PR title (see referral-and-clearance.md)
source/cli/internal/threads/      # the review threads a located finding becomes: the marker, the
                                  #   delta, and the operations document two transports apply
                                  #   (see surface.md)
source/cli/internal/forge/        # the hosting platform: commit statuses, permission, comments,
                                  #   and the review calls a thread is made of
source/cli/internal/component/    # .lydite/components.yml: what a repo builds and tests (see components.md)
source/cli/internal/orphan/       # source files under no component and no exclude (see orphan-and-affected.md)
source/cli/internal/pathmatch/    # the anchored path-pattern syntax both declarations are written in
source/cli/internal/pins/         # a tool version stated twice: the mirrors, and the drift guard
source/cli/internal/ruleset/      # the ruleset identity: lydite's version plus a hash of the config, component
                                  #   declaration and tool pins, stamped on every saved document (see quality-history.md)
source/cli/tools/pinsync/         # writes those mirrors from the manifests Dependabot edits
source/cli/internal/runner/       # a runner name to its plain/instrumented/build-only invocations
source/cli/internal/nodedeps/     # how a JavaScript workspace's dependencies get installed
source/cli/internal/cargotool/    # pinned cargo subcommands: version parsing and the install
source/cli/internal/download/     # fetch, checksum-verify and unpack an archive safely
source/cli/internal/compose/      # the services a component's suite needs (see services-and-scheduling.md)
source/cli/internal/scheduler/    # port locks and the concurrency bound (see services-and-scheduling.md),
                                  #   and the conflict predicate the planner groups shards with
source/cli/internal/affected/     # which components a change could have broken (see orphan-and-affected.md)
source/cli/internal/gitdiff/      # the changed paths, and the tracked-file listing both gates read
source/cli/internal/config/       # .lydite/config.yml loading (opt-outs + pipeline shape — see configuration.md)
source/cli/internal/toolchain/    # ensures the Go/Rust/Node runtime each component needs (see toolchains.md)
source/cli/internal/rust/         # clippy, cargo-audit, cargo-deny
source/cli/internal/typescript/   # pinned Biome, the only TS linter (see linters.md)
source/cli/internal/golang/       # golangci-lint, gosec, govulncheck (installed into a
                                  #   version-keyed GOBIN dir)
source/cli/internal/gradle/       # Gradle's dependency lockfiles, which kotlin, depdelta and referral read
source/cli/internal/kotlin/       # the OSV advisory check and the licence gate over those lockfiles (see scanning.md)
source/cli/internal/maven/        # the licence a Maven artifact's POM declares (see scanning.md)
source/cli/internal/semgrep/      # pinned Semgrep, installed via pipx
source/cli/internal/shell/        # pinned ShellCheck (via shellcheck-py), installed via pipx —
                                  #   off by default, see configuration.md and scanning.md
source/cli/internal/coverage/     # reads a component's coverage report (see coverage.md)
source/cli/internal/crap/         # the CRAP index per function, Go, Rust, TypeScript, Python and Kotlin (see crap.md)
source/cli/internal/mutation/     # the mutants, the isolation strategies, and what became of each
                                  #   (see mutation.md)
source/cli/internal/treedigest/   # the content digest of a source tree, part of the fingerprint
                                  #   a resumable mutation run keys its state on (see mutation.md)
source/cli/internal/treesitter/   # the shared grammar tables crap, mutation and referral read: function
                                  #   spans, test-code classification, and which tests a file
                                  #   declares (see crap.md and mutation.md; coverage.md for
                                  #   exclusion resolution)
source/cli/internal/finding/      # the located claims a gate makes, as data: the fingerprint
                                  #   that identifies one and how precisely it reaches the
                                  #   change (see findings.md). A leaf, so the report
                                  #   document and every producer can both import it
source/cli/internal/annotation/   # the exclusion declaration: the [lydite:exclude_from_<gate>]
                                  #   token for mutation, crap and coverage, and how a comment
                                  #   carrying one is read. A leaf, so referral can link it
source/cli/internal/gitstate/     # the base branch, and lydite branch read/write; history.go reads a
                                  #   branch's records off the local ref without fetching
                                  #   (see coverage.md and quality-history.md)
source/cli/internal/ledger/       # the quality history: append-only NDJSON, the daily
                                  #   projection the Report reads, and the open-findings
                                  #   snapshot (see quality-history.md)
source/cli/internal/junit/        # the test counts every runner's JUnit report holds
source/cli/internal/flaky/        # which tests a change declares as new, and what two JUnit
                                  #   runs of them establish about each (see components.md)
source/cli/internal/gotool/       # the version-keyed `go install` internal/golang and
                                  #   internal/runner both provision through
source/cli/internal/executil/     # shared external-command runner every scanner package uses
source/cli/.golangci.yml          # lint config (v2 schema)
source/web/                       # the front-end pnpm workspace (see ADR 0021 for the source/ root);
                                  #   AGENTS.md there names what governs it
source/web/report/                # @lydite/report, the Report app and a `report` component; mounts
                                  #   through <Vipengele> (src/theme/LyditeRoot.tsx), dark-only tokens
                                  #   in src/theme
source/web/report/dist/           # the build output, not committed; the release copies its
                                  #   index.html into internal/reportbundle
source/web/packages/              # the workspace's library packages, one component each;
                                  #   sdk/ is @lydite/sdk, the TypeScript types of lydite's published
                                  #   documents, generated from source/cli/schema/v0;
                                  #   react/ is @lydite/react, a provider and hooks over a
                                  #   DataSource (both publishable; no workflow here publishes them)
source/cloud-services/            # the Workers lydite operates, as one npm workspace and so one
                                  #   component: pr-relay posts the PR comment on a consumer's
                                  #   behalf, oauth-exchange is the dashboard's (see surface.md)
assets/                           # the shipped logo set, plus the org avatar (see design.md)
docs/design/source/               # where the brand is authored; the only live <text> in the tree
docs/design/                      # tokens, surface specs, and the reference prototypes (see design.md)
docs/release-notes/               # one <tag>.md per release that needs one (see release-notes.md)
docs/adr/                         # the decision record
.lydite/                          # every file that configures lydite: config.yml, components.yml,
                                  #   exemptions.yml
.toleo.yaml                       # release pipeline config (toleo repo sync renders the toleo*.yml workflows)
.gt-repo.yaml                     # repo governance; renders .github/dependabot.yml and the gt workflows
.github/workflows/                # CI stages, the release, the Workers' deploy, lydite-pr.yml —
                                  #   everything lydite says about a PR, as one run (see surface.md) —
                                  #   and lydite-baseline.yml, which holds the one job that writes
                                  #   the coverage baseline, after a change has merged (see coverage.md)
.github/actions/                  # the local composites both lydite workflows use, which are the
                                  #   shapes lydite/actions packages (that repository is not here)
scripts/install.sh                # curl|sh installer shipped with every release
```
