---
about: "encoding/xml never calls CharsetReader for a real UTF-16 document"
saw:
  - source/cli/internal/maven/maven.go
---

`encoding/xml` parses the `<?xml` prolog as single-byte text before it calls `CharsetReader`, so a
UTF-16 document fails with a syntax error first. `decode` in `source/cli/internal/maven/maven.go`
detects UTF-16 from the leading bytes, which is what makes such a POM unreadable rather than a
failed fetch.
