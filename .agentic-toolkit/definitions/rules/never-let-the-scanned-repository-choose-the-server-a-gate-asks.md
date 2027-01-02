---
description: The scanned repository never names the server whose answer decides a gate; only lydite's own constants and tests do.
---

# Never let the scanned repository choose the server whose answer decides a gate

A server the repository names can answer that nothing is vulnerable, or that every dependency
carries an allowed licence, and the gate passes on the change's own say-so.

## Applies to

Any check in `source/cli` that asks a remote service about the scanned tree, such as the OSV
advisory check and the POM licence gate. The address comes from no `.lydite` key, component
declaration or build file, and a redirect does not leave it.

## Example

```go
// wrong: config in the scanned tree picks who answers
client := maven.New(cfg.Kotlin.RepositoryURL, maven.DefaultGoogleURL)

// right: lydite's own constants, and only a test passes another
client := maven.New(maven.DefaultCentralURL, maven.DefaultGoogleURL)
```
