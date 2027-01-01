---
description: "Build a component's invocation with Runner.BuildWith, run it with Invocation.Run, and ask Invocation.WritesCoverage whether it has coverage."
---

# Build and run a component's invocation through `BuildWith` and `Invocation.Run`

`Build` drops a component's `gradle:` keys, `executil.RunOutput` ignores `OwnProcessGroup` and so
leaves children running on cancel, and `CoverageReport == ""` reads a runner that names report
patterns as one that measures no coverage.

## Applies to

Any code in `source/cli` that builds, runs or inspects a component's `runner.Invocation`. A path
that refuses `gradle-kotlin` (mutation and flaky have no backend for it) may read the single-report
fields.

## Example

```go
// wrong
inv, ok := r.Build(variant, c.Args)
res := executil.RunOutput(ctx, dir, env, out, inv.Name, inv.Args...)

// right
inv, ok := r.BuildWith(variant, c.Args, c.Gradle)
res := inv.Run(ctx, dir, env, out)
```
