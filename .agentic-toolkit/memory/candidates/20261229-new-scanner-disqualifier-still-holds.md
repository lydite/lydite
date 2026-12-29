---
about: "a new scanner still needs its own suppression directives and config-file veto in referral; nothing derives them from the scanner"
saw:
  - source/cli/internal/referral/disqualify.go
targets: a-new-scanner-needs-its-own-referral-disqualifier
verdict: still-true
---

disqualify.go holds the suppression spellings and the config-file vetoes by hand:
suppressionTokens, containsCommentDirective (the Go lint comment directives), and the path
switch in Disqualifications (lydite config, .gitattributes, gitleaks config, golangci
config, workflows). Also re-checks no-lydite-annotation-excludes-a-scanner-finding's
referral half: suppressionTokens still carries annotation.Prefix.
