---
about: "A run document's findings carry no fingerprint; the report derives it in the browser with its own SHA-256, which must stay byte-identical to Go's and cannot rely on crypto.subtle"
saw:
  - source/web/packages/sdk/src/derive/findings.ts
  - source/web/packages/sdk/src/derive/sha256.ts
  - source/web/packages/sdk/src/derive/derive.test.ts
---

A `Finding` in a run document has `gate`, `component`, `path`, `site` and `ordinal` but no
fingerprint, so the Findings tab matches a run against the base snapshot (whose findings do carry
one) by deriving it: `fingerprintOf` in `findings.ts` hashes those five fields, each followed by a
NUL, and keeps `v1:` plus the first 16 hex digits, exactly as Go's `contract.Finding.Fingerprint`
does. `derive.test.ts` pins two vectors produced by the Go function; a change to either side
without the other silently turns every finding into "new in this change".

The hash is a hand-written synchronous SHA-256 (`sha256.ts`) and not `crypto.subtle`, which a
browser exposes only in a secure context: a `report.html` served over plain http from a
non-localhost host has no `crypto.subtle`, and the tab would list nothing. jsdom provides
`crypto.subtle`, so the ordinary suite cannot catch that regression; `report/src/findingsInsecureContext.test.tsx`
stubs it away.
