---
about: "the scan still runs no node install for licences"
saw:
  - source/cli/internal/stages/scan/licences.go
targets: scan-never-installs-nodejs-dependencies
verdict: still-true
---

`grep -rn internal/nodedeps internal/stages/scan internal/flows/scan` is empty, and
`typescriptLicence` (`licences.go:202-236`) runs no install.
