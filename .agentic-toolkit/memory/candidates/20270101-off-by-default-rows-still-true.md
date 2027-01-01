---
about: "an off-by-default language still needs its own offByDefaultRows branch"
saw:
  - source/cli/internal/app/scan.go
targets: off-by-default-language-needs-its-own-unmeasured-rows
verdict: still-true
---

offByDefaultRows is in source/cli/internal/app/scan.go (the note's cmd/lydite/scan.go path does not
exist) and returns nil for every language but runner.Shell.
