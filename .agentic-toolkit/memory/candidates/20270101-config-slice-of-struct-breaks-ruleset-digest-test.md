---
about: "A new config.Config field of a kind perturb does not handle fails the ruleset digest test"
saw:
  - source/cli/internal/app/ruleset_test.go
  - source/cli/internal/config/config.go
---

`perturb` in `source/cli/internal/app/ruleset_test.go` changes each field of `config.Config` by its
reflect kind. Adding a config field whose type holds a kind it has no case for fails that test even
though the config package's own tests pass; add the case to `perturb`.
