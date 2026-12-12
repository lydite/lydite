---
name: a-stage-error-reaches-the-cli-framed-by-the-flow
kind: gotcha
description: flow.Run returns a FailFlow stage's error as *flow.StageError with a flow/stage prefix; a command must unwrap it, and only an exact-equality test catches a missing unwrap.
anchors:
  - path: source/cli/internal/flow/run.go
    blob: 0e4ecd236760
  - path: source/cli/internal/app/release.go
    blob: 09e6ac7fb6b3
  - path: source/cli/internal/app/clearance.go
    blob: 5ee8b972aca3
confidence: verified
---

`flow.Run` wraps a `FailFlow` stage's error in `*flow.StageError` (`source/cli/internal/flow/run.go:112`), whose text is `flow "<flow>": stage "<stage>": <the stage's own error>`. A command moved onto a flow must unwrap it — `errors.As(err, &failed)` then the inner `Err`, else `err` — before returning or comparing it, or every error it reports gains that prefix. `releaseError` (`internal/app/release.go:106`) and `clearanceError` (`internal/app/clearance.go:181`) both do this, applying sentinel translation (`ErrNoTag`, `ErrNoCredential`) only after the unwrap.

The prefix is invisible to a `strings.Contains` assertion because the stage's text is still a substring. Only exact comparison catches it: `TestReleaseCheckErrorsCarryNoFlowFraming` (`internal/app/release_test.go:341`) does so for the no-tag, shallow-checkout and unreadable-range errors.
