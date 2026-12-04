# A ruleset identity hashes what lydite declares, and is carried from the run that measured

Two numbers are comparable only if the same rules produced them, so every report document a run
writes and every ledger record carries a **Ruleset identity**: lydite's version, and a hash of the
effective ruleset. The hash covers exactly three inputs: `.lydite/config.yml` as lydite parsed it,
defaults applied, so an omitted key and its default spelled out hash alike; the component
declaration in `.lydite/components.yml`; and the tool **Pin**s compiled into the binary. None of
the three reads the environment, so one tree hashes identically locally and in CI.

`lydite test record` does not compute an identity of its own. It carries the one the measuring
run wrote into its documents. When those documents disagree, or any of them carries none, the
record carries none and the run says so: an identity is never guessed. A fold or merge of shard
documents follows the same rule and never computes one itself. Agreement compares the version as
well as the hash, because two lydite builds are two rulesets even when the declared inputs match:
a workflow that builds lydite separately in each job never agrees.

Every document a run saves carries the identity, along with `measurements.json` and
`mutants.json`. A report rendered without being saved, such as `test plan --json` or
`release check --json`, carries none, because it measures nothing. `review.json` carries it too,
but its referral turns on `.lydite/exemptions.yml`, which the identity does not cover. A gap record
carries no identity. A record's identity names the run that wrote it, so a component whose figure
was carried forward from the baseline was measured under the baseline's ruleset, not under the
record's.

## Considered options

- **Hash every input that can move a verdict.** Several inputs sit outside lydite's declaration:
  the configuration files a scanner discovers in the consumer's tree (`deny.toml`,
  `.gitleaks.toml`, `biome.json`, a golangci or clippy config), the toolchain versions read from
  `go.mod`, `rust-toolchain` or `.nvmrc`, and Semgrep's `auto` ruleset. Hashing them needs a
  discovery hook per scanner, and a scanner added without its hook goes silently stale, which is
  worse than an identity that states its scope. Semgrep's `auto` ruleset is resolved from the
  registry at run time and cannot be hashed at all. These inputs are outside the identity, and
  `quality-history.md` names them.
- **Include `.lydite/exemptions.yml`.** It decides a **Referral** and no measured number. A job
  that reads it from the default branch would also hash differently from a local run over the
  pull request's own tree.
- **Have the record job recompute the identity.** That names the record job's binary and
  configuration rather than those of the run that measured, and the two differ whenever a dev
  build or a pin bump sits between the jobs.
- **Fail the record when the documents disagree.** That opens a ledger **Gap** over metadata.
  Ledger writes are non-fatal, and a record with no identity is honest about what it does not
  know.

## Consequences

A record or document written without the field reads back as having no ruleset identity. The
ledger's `history/v1` directory does not change: the field starts a new series on the day it
lands. A dev build names itself `dev+<sha256 of its own executable>`, as the mutation state's
**Fingerprint** already does, so two different dev builds never read as the same version.
