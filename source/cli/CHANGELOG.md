# Changelog

# v0.9.0 — `lydite scan` lints Go with golangci-lint

Every Go component gains a `golangci-lint` row in `lydite scan`, and any finding fails it. The
decision is in
[ADR 0092](https://github.com/lydite/lydite/blob/main/docs/adr/0092-go-is-linted-with-golangci-lint-under-the-repositorys-own-config.md).

## v0.9.0 - 2026-12-30

### Features

- **scan:** lint go components with golangci-lint (#881) (fd76fde)

### Fixes

- **cli:** keep toolchain output off stdout for review --json (#853) (d2efe01)

### Other changes

- **release:** source/cli@v0.9.0 (#886) (8c03fe9)
- **deps:** bump @microsoft/api-extractor from 7.61.1 to 7.61.2 in /source/cli/internal/typescript/api-extractor-pin (#883) (7f6ae91)
- correct what is said of a setup's credentials, output and ctrl-c (#878) (15546a3)
- **deps:** bump @biomejs/biome from 2.6.10 to 2.6.11 in the biome pin (#876) (c0e3708)

## A Go repository can turn red on this release

- The config is the nearest golangci config from the component's directory up to the scan root,
  used as written. With none, golangci's `standard` set applies.
- A repository with lint findings fails `scan` until they are fixed or its config excludes them.
- A config written for golangci-lint v1 has to be migrated to the v2 format.

## Before upgrading

- **The config runs as code.** It can load Go plugins and read and write files as the user running
  the scan. A job that scans a change from someone without write access must hold no secret or
  write credential.
- **A golangci config edit refers the change**, as do the `nolint` family of directives and
  `//gosec:disable`.

## v0.8.0 - 2026-12-29

### Features

- **cli:** run a component's setup before its scan when it asks (#871) (e433e4f)

### Other changes

- **deps:** bump go.vipengele.org/update from 0.2.1 to 0.2.4 in /source/cli (#856) (c194803)
- **deps:** bump shellcheck-py from 0.11.0.1 to 0.12.0.1 in /source/cli/internal/shell/shellcheck-pin (#858) (d08c2eb)
- **deps:** bump semgrep from 1.189.0 to 1.190.0 in /source/cli/internal/semgrep (#859) (874a2b0)
- **deps:** bump @microsoft/api-extractor from 7.61.0 to 7.61.1 in /source/cli/internal/typescript/api-extractor-pin (#860) (bf44f15)
- **deps:** bump go.vipengele.org/filelock from 0.1.0 to 0.1.2 in /source/cli (#861) (6b82cbf)
- **deps:** bump go.vipengele.org/cli/core from 0.4.0 to 0.7.0 in /source/cli (#863) (c6400d5)
- **deps:** bump go.vipengele.org/jsonschema from 0.1.0 to 0.2.1 in /source/cli (#865) (4645a96)
- **deps:** update cargo-nextest requirement from =0.9.152 to =0.9.154 in /source/cli/internal/runner/cargo-nextest-pin (#854) (f75cdc9)

## v0.7.0 - 2026-12-25

### Features

- explain an unmet version-bump exemption and scan dependencies alone (#712) (db9dbe3)
- **publish:** link the run's report from the standing comment (#550) (a705b57)

### Fixes

- **typescript:** run biome with its bundled config inside the scanned component (#556) (cd91579)
- **typescript:** read yarn lockfile format 10 and scope a workspace member by its closure (#555) (c702eab)

### Other changes

- **deps:** bump @biomejs/biome from 2.6.8 to 2.6.10 in /source/cli/internal/typescript/biome-pin (#500) (5fd650a)
- **deps:** bump cargo-deny from 0.22.2 to 0.22.3 in /source/cli/internal/rust/cargo-deny-pin (#494) (1be2544)

## v0.6.2 - 2026-12-20

### Fixes

- **toolchain:** lead PATH with the fetched Go toolchain instead of naming it in GOTOOLCHAIN alone (#542) (d671998)

## v0.6.1 - 2026-12-20

### Other changes

- **deps:** bump golang.org/x/vuln from 1.10.0 to 1.11.0 in /source/cli/internal/golang/go-pin (#523) (4f89e7d)

## v0.6.0 - 2026-12-20

### Breaking changes

- **cli:** move commands onto vipengele cli/core and exit 4 on a referral (#453) (ccc0682)

### Features

- **contract:** carry the run's crap functions, repository and head to the report (#535) (8286957)
- **report:** add lydite report writing the Report with its data inlined (#519) (e936124)
- **referral:** measure every ecosystem's dependency bump so a routine one clears (#513) (58c5c06)
- **ledger:** derive breaks, open findings and run-against-base on the read side (#471) (b74c5c0)
- **contract:** generate and guard a json schema for the data lydite writes (#470) (d0d5ff5)
- **finding:** a finding carries lydite's own fix per gate (#454) (092e3f1)
- **ruleset:** record the ruleset identity in every ledger record and report document (#443) (8c0df65)

### Fixes

- **mutation:** budget a go mutant's own package from its baseline and run it without race (#520) (956b451)

### Other changes

- **release:** source/cli@v0.6.0 (#534) (5d3b8b6)
- **deps:** update cargo-llvm-cov requirement from =0.9.2 to =0.9.4 in /source/cli/internal/runner/cargo-llvm-cov-pin (#496) (adea5d4)
- **deps:** bump golang.org/x/tools from 0.53.0 to 0.54.0 in /source/cli (#526) (6171711)
- **deps:** bump semgrep from 1.188.0 to 1.189.0 in /source/cli/internal/semgrep (#528) (14492ec)
- **release:** source/cli@v0.5.1 (#531) (78ca5bf)
- **deps:** bump @microsoft/api-extractor from 7.60.2 to 7.61.0 in /source/cli/internal/typescript/api-extractor-pin (#524) (8252508)
- **web:** build the report bundle in the release and embed a placeholder in the source tree (#522) (a5fe837)
- **deps:** bump cargo-semver-checks from 0.51.0 to 0.52.0 in /source/cli/internal/rust/cargo-semver-checks-pin (#497) (c95e456)
- **deps:** bump semgrep from 1.187.0 to 1.188.0 in /source/cli/internal/semgrep (#502) (f808a36)
- **deps:** bump github.com/odvcencio/gotreesitter from 0.58.0 to 0.59.0 in /source/cli (#498) (f0328d4)
- **deps:** bump golang.org/x/sys from 0.50.0 to 0.51.0 in /source/cli (#503) (4bacdcc)
- **deps:** bump go.vipengele.org/update from 0.2.0 to 0.2.1 in /source/cli (#504) (e4eeb77)
- **release:** adopt toleo as the release manager and drop goreleaser (#514) (e3eb853)
- **go:** bump the go toolchain to 1.27.5 (#515) (9cc928e)
- **deps:** bump cargo-deny from 0.22.1 to 0.22.2 in /source/cli/internal/rust/cargo-deny-pin (#473) (4c28fd5)
- **web:** make source/web a pnpm workspace with the report app in source/web/report (#472) (54bfaf0)
- **contract:** move the run document and its status and verdict sets into internal/contract (#467) (552dee9)
- **adr:** record that lydite's data is one published schema generated from one contract package (#459) (bee3fbd)
- **contract:** move the measurement, mutant, threads and surface wire types into internal/contract (#461) (6216685)
- **contract:** move the finding, ruleset, junit and ledger wire types into internal/contract (#460) (f7561c5)
- **deps:** bump semgrep from 1.186.0 to 1.187.0 in /source/cli/internal/semgrep (#445) (dbd34a0)
- **deps:** bump @microsoft/api-extractor from 7.60.1 to 7.60.2 in /source/cli/internal/typescript/api-extractor-pin (#447) (98b87a0)
- **release:** sign release checksums with minisign (#444) (a9764fb)
- **deps:** bump golang.org/x/vuln from 1.9.0 to 1.10.0 in /source/cli/internal/golang/go-pin (#409) (dbbcf95)
- move lydite to go 1.27 (#441) (00febd7)
- **deps:** bump cargo-deny from 0.20.2 to 0.22.1 in /source/cli/internal/rust/cargo-deny-pin (#405) (9696153)
- **deps:** bump golang.org/x/tools from 0.52.0 to 0.53.0 in /source/cli (#404) (03164a0)
- **deps:** update cargo-llvm-cov requirement from =0.9.1 to =0.9.2 in /source/cli/internal/runner/cargo-llvm-cov-pin (#406) (79d94ef)
- **deps:** bump github.com/odvcencio/gotreesitter from 0.57.0 to 0.58.0 in /source/cli (#408) (2f89414)
- **deps:** bump semgrep from 1.185.0 to 1.186.0 in /source/cli/internal/semgrep (#412) (c5f9ffe)
- **deps:** update cargo-nextest requirement from =0.9.151 to =0.9.152 in /source/cli/internal/runner/cargo-nextest-pin (#395) (db8fa3f)
- **deps:** bump @biomejs/biome from 2.6.6 to 2.6.8 in /source/cli/internal/typescript/biome-pin (#396) (2c03ea4)
- **deps:** bump cargo-audit from 0.22.2 to 0.23.0 in /source/cli/internal/rust/cargo-audit-pin (#397) (5e3ecfd)
- **deps:** bump semgrep from 1.184.0 to 1.185.0 in /source/cli/internal/semgrep (#398) (d4e6776)
- **deps:** bump golang.org/x/mod from 0.42.0 to 0.43.0 in /source/cli (#399) (5ca990f)
- **deps:** bump github.com/odvcencio/gotreesitter from 0.56.0 to 0.57.0 in /source/cli (#388) (4852498)
- **deps:** bump golang.org/x/sys from 0.49.0 to 0.50.0 in /source/cli (#389) (13f8355)
- **deps:** bump semgrep from 1.183.0 to 1.184.0 in /source/cli/internal/semgrep (#390) (14e0fd7)
- **deps:** bump @biomejs/biome from 2.6.4 to 2.6.6 in /source/cli/internal/typescript/biome-pin (#391) (54e265a)
- **deps:** update cargo-nextest requirement from =0.9.150 to =0.9.151 in /source/cli/internal/runner/cargo-nextest-pin (#384) (ce1ac43)

## v0.5.1 - 2026-12-19

### Breaking changes

- **cli:** move commands onto vipengele cli/core and exit 4 on a referral (#453) (ccc0682)

### Features

- **report:** add lydite report writing the Report with its data inlined (#519) (e936124)
- **referral:** measure every ecosystem's dependency bump so a routine one clears (#513) (58c5c06)
- **ledger:** derive breaks, open findings and run-against-base on the read side (#471) (b74c5c0)
- **contract:** generate and guard a json schema for the data lydite writes (#470) (d0d5ff5)
- **finding:** a finding carries lydite's own fix per gate (#454) (092e3f1)
- **ruleset:** record the ruleset identity in every ledger record and report document (#443) (8c0df65)

### Other changes

- **web:** build the report bundle in the release and embed a placeholder in the source tree (#522) (a5fe837)
- **deps:** bump cargo-semver-checks from 0.51.0 to 0.52.0 in /source/cli/internal/rust/cargo-semver-checks-pin (#497) (c95e456)
- **deps:** bump semgrep from 1.187.0 to 1.188.0 in /source/cli/internal/semgrep (#502) (f808a36)
- **deps:** bump github.com/odvcencio/gotreesitter from 0.58.0 to 0.59.0 in /source/cli (#498) (f0328d4)
- **deps:** bump golang.org/x/sys from 0.50.0 to 0.51.0 in /source/cli (#503) (4bacdcc)
- **deps:** bump go.vipengele.org/update from 0.2.0 to 0.2.1 in /source/cli (#504) (e4eeb77)
- **release:** adopt toleo as the release manager and drop goreleaser (#514) (e3eb853)
- **go:** bump the go toolchain to 1.27.5 (#515) (9cc928e)
- **deps:** bump cargo-deny from 0.22.1 to 0.22.2 in /source/cli/internal/rust/cargo-deny-pin (#473) (4c28fd5)
- **web:** make source/web a pnpm workspace with the report app in source/web/report (#472) (54bfaf0)
- **contract:** move the run document and its status and verdict sets into internal/contract (#467) (552dee9)
- **adr:** record that lydite's data is one published schema generated from one contract package (#459) (bee3fbd)
- **contract:** move the measurement, mutant, threads and surface wire types into internal/contract (#461) (6216685)
- **contract:** move the finding, ruleset, junit and ledger wire types into internal/contract (#460) (f7561c5)
- **deps:** bump semgrep from 1.186.0 to 1.187.0 in /source/cli/internal/semgrep (#445) (dbd34a0)
- **deps:** bump @microsoft/api-extractor from 7.60.1 to 7.60.2 in /source/cli/internal/typescript/api-extractor-pin (#447) (98b87a0)
- **release:** sign release checksums with minisign (#444) (a9764fb)
- **deps:** bump golang.org/x/vuln from 1.9.0 to 1.10.0 in /source/cli/internal/golang/go-pin (#409) (dbbcf95)
- move lydite to go 1.27 (#441) (00febd7)
- **deps:** bump cargo-deny from 0.20.2 to 0.22.1 in /source/cli/internal/rust/cargo-deny-pin (#405) (9696153)
- **deps:** bump golang.org/x/tools from 0.52.0 to 0.53.0 in /source/cli (#404) (03164a0)
- **deps:** update cargo-llvm-cov requirement from =0.9.1 to =0.9.2 in /source/cli/internal/runner/cargo-llvm-cov-pin (#406) (79d94ef)
- **deps:** bump github.com/odvcencio/gotreesitter from 0.57.0 to 0.58.0 in /source/cli (#408) (2f89414)
- **deps:** bump semgrep from 1.185.0 to 1.186.0 in /source/cli/internal/semgrep (#412) (c5f9ffe)
- **deps:** update cargo-nextest requirement from =0.9.151 to =0.9.152 in /source/cli/internal/runner/cargo-nextest-pin (#395) (db8fa3f)
- **deps:** bump @biomejs/biome from 2.6.6 to 2.6.8 in /source/cli/internal/typescript/biome-pin (#396) (2c03ea4)
- **deps:** bump cargo-audit from 0.22.2 to 0.23.0 in /source/cli/internal/rust/cargo-audit-pin (#397) (5e3ecfd)
- **deps:** bump semgrep from 1.184.0 to 1.185.0 in /source/cli/internal/semgrep (#398) (d4e6776)
- **deps:** bump golang.org/x/mod from 0.42.0 to 0.43.0 in /source/cli (#399) (5ca990f)
- **deps:** bump github.com/odvcencio/gotreesitter from 0.56.0 to 0.57.0 in /source/cli (#388) (4852498)
- **deps:** bump golang.org/x/sys from 0.49.0 to 0.50.0 in /source/cli (#389) (13f8355)
- **deps:** bump semgrep from 1.183.0 to 1.184.0 in /source/cli/internal/semgrep (#390) (14e0fd7)
- **deps:** bump @biomejs/biome from 2.6.4 to 2.6.6 in /source/cli/internal/typescript/biome-pin (#391) (54e265a)
- **deps:** update cargo-nextest requirement from =0.9.150 to =0.9.151 in /source/cli/internal/runner/cargo-nextest-pin (#384) (ce1ac43)
