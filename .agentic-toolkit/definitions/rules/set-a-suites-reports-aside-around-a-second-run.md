---
description: "Set the suite's test and coverage reports aside before running a component a second time, and restore them afterwards."
---

# Set a suite's reports aside before a second run that can write to their paths

Gates measured after the second run read those paths. A filtered rerun left there reads as the
whole suite's tests and coverage.

## Applies to

Any code in `source/cli` that runs a component again while its first run's reports are still to be
read, through `runner.SetAsideReports` with both `JUnitReports` and `CoverageReports`. A restore
that fails never leaves the row passing, and neither coverage nor test counts are then read: the
paths hold part of the suite's reports, or the second run's. The same holds where setting them aside
fails with `runner.ErrReportsLost`.

## Example

```go
restore, err := runner.SetAsideReports(dir, slices.Concat(inv.JUnitReports, inv.CoverageReports))
if err != nil {
    return unexaminedRow(label, why), nil
}
defer func() { /* restore(), and report its error on the row and to what measures the reports */ }()
```
