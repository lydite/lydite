---
about: "a new scanner still needs its own suppression tokens and config-file veto; //lint:ignore, //revive:disable and .golangci.yml have none"
saw:
  - source/cli/internal/referral/disqualify.go
targets: a-new-scanner-needs-its-own-referral-disqualifier
verdict: still-true
---

suppressionTokens (disqualify.go:76) holds //nolint, #nosec and annotation.Prefix. The
path switch (disqualify.go:~260) vetoes lydite config, .gitattributes, gitleaks config and
workflows only. Also re-checks no-lydite-annotation-excludes-a-scanner-finding's referral
half: the list still carries those tokens.
