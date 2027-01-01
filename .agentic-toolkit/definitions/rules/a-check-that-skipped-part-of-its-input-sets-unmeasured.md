---
description: A scan check that covers only part of its input sets Result.Unmeasured, and no consumer reads it as clean.
---

# Set `executil.Result.Unmeasured` on a check that covers only part of its input

`Result.Ok` does not read `Unmeasured`, so a consumer that tests `Ok` alone renders a pass, and a
recording that seeds a nought counts the unread part as clean.

## Applies to

Any check under `lydite scan` that can leave part of a component unread for a gap the repository
closes, and every consumer of its result: the row (`resultRows`), the scan document's `crashed`
list (`crashesOf`) and the recorded finding counts (`internal/stages/record/findings.go`).

## Example

```go
// wrong: an unlocked module reads as one with no advisories
if !r.Ok() { status = contract.StatusFail } // otherwise pass

// right: a failure stays a failure, and a partial read is never a pass
switch {
case !r.Ok():
    status = contract.StatusFail
case r.Unmeasured != "":
    status = contract.StatusUnmeasured
}
```

Reasoning: [`agentic/references/scanning.md`](../references/scanning.md).
