---
about: "a new Go tool-pin directory under internal/ touches three places beyond its own go.mod: gt repo sync rewrites both dependabot.yml and exemptions.yml, and TestRulesetPinsCoverEveryDependabotDirectory demands a rulesetPins key or a named exemption"
saw:
  - .gt-repo.yaml
  - .lydite/exemptions.yml
  - source/cli/cmd/lydite/ruleset_test.go
  - source/cli/cmd/lydite/ruleset.go
  - source/cli/internal/stages/review/compose_status.go
---

Adding a pin entry to `.gt-repo.yaml` and running `gt repo sync` rewrites two generated files, not one:
`.github/dependabot.yml` gains the Dependabot entry, and `.lydite/exemptions.yml`'s
`dependency-version-bump` entry gains the pin's `go.mod` and `go.sum` in its `paths:`. Both are
generated and never hand-edited. The `exemptions.yml` change cannot ride in the same pull request as anything
else: a change that edits the exemption set may edit nothing else, and `lydite review` reports it as a
failure (`describe` in `internal/stages/review/compose_status.go`). The pin's pull request therefore leaves
`exemptions.yml` out, and the weekly `gt-sync` workflow opens the separate pull request that repairs it.

`ruleset_test.go`'s `TestRulesetPinsCoverEveryDependabotDirectory` then fails for any Dependabot
directory under `/source/cli/internal/` that no `rulesetPins()` key (the `PinnedInputs` of the
language packages, assembled in `ruleset.go`) names. A pin that no scan, test or mutation
measurement runs, such as the minisign release-signing pin, is listed by name in the test's
`notRulesetInputs` instead, because putting it in the ruleset identity would move every consumer's
ruleset digest for a tool that measures nothing. The test also fails when an exemption goes stale
or becomes redundant.
