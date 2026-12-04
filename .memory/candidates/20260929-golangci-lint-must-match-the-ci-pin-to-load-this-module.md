---
about: "a golangci-lint built with an older Go than the module's go line refuses to load the config; CI pins v2.15.0, built with go1.27"
saw:
  - .github/workflows/ci-build.yml
  - source/cli/go.mod
---

`ci-build.yml` runs `golangci-lint-action` with `version: v2.15.0`, built with go1.27.0, which loads the module's `go 1.27.4`. A binary built with an older Go (v2.12.2 is built with go1.26) fails with "can't load config" against a newer module. A matching build comes from `GOTOOLCHAIN=go1.27.4 go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0` into `$(go env GOPATH)/bin`, which must precede any older one on PATH.
