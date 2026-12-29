---
description: A scanner added to lydite scan has its comment directives and config file names added to referral's disqualifiers in the same change.
---

# Veto a new scanner's suppression directives and config files in the same change that adds it

A directive or a config edit can turn a finding off, so one `internal/referral` does not match lets
a change silence the gate and merge unread. Match every spelling the tool honours, including those
of the linters it bundles; where no single line can be checked, the config file itself is the veto.

## Applies to

Any scanner or linter added to or upgraded in `lydite scan`, and
`source/cli/internal/referral/disqualify.go`.

## Example

golangci-lint brings `golangciConfigs` for its four config names and `commentDirectives` for
`nolint`, `revive:disable`, `lint:ignore` and the rest.

Reasoning: [`referral-and-clearance.md`](../../.agentic-toolkit/definitions/references/referral-and-clearance.md).
