# The data lydite writes is one published schema, generated from one contract package

[ADR 0082](0082-the-report-renders-shared-widgets-over-a-data-source-and-the-console-leaves-lydite.md)
makes the format a published contract: a JSON Schema generated from the Go types that write it, from
which `@lydite/sdk`'s types are generated. It leaves open which documents are in it, where their types
live, how the schema is laid out and versioned, and what makes a stale one fail the build.

## Decision

**Every document lydite serialises is in the contract**: the ledger's records, the daily projection, the
findings snapshot, each command's report document, `measurements.json`, `mutants.json`, and the
hand-offs between lydite's own CI jobs (the threads ops and the review surfaces). One rule — what lydite
writes is contract — replaces a judgement about which hand-off a reader might one day want, and makes
changing any wire format a compatibility decision.

**The wire types live in one package, `internal/contract`, that imports only the standard library.**
A type with a method that is a pure function of its data (`LineCount.Percent`, `Finding.Fingerprint`)
keeps it there; a method that needs another package becomes a function in the package that owns that
logic. The packages that used a type refer to it as `contract.X`; none keeps an alias, so a type has one
name. `ui.Row` and `ui.Document`, which are never written, stay in `ui`, but a row's status and a report's
verdict are the wire's closed sets, so `ui.Row` carries `contract.Status` and the report carries
`contract.Verdict`: the presentation reads the contract's type and does not keep a twin of it.

**One schema, through an aggregate root.** A struct in the package with one field per document is the
single type the generator is given, so the schema is one file with shared definitions: one version, and
one TypeScript definition of each type the documents share. A consumer validates a record against its
definition inside it; the aggregate's own required fields are never validated against.

**The generator is `go.vipengele.org/jsonschema`**, a dependency of the Go module, driven by a Go test
that asserts the committed schema byte for byte. There is no generator command, so the freshness check
is the test suite CI already runs. The SDK's TypeScript types are generated from the schema by
`json-schema-to-typescript`, committed, and checked by a test that regenerates them.

**The schema lives inside the Go module, in `source/cli/schema/`, and the directory is its version**:
`v0/` until the 1.0.0 release ADR 0082 names, `v1/` from it. It sits inside the module because Go's
test cache does not re-check a file outside the module root, so a schema edited by hand and not
regenerated could pass from cache. A document carries no version field; a reader knows what it has
from the path it read it by, as the ledger's own `history/v1` already says.

**Go is the oracle for the derivations.** The ledger's read-side rules — a gap is a break, a first-parent
mismatch is a break, absent is not zero, replay of finding events — are written once in Go, and their
answers are committed beside each golden scenario. The SDK's derivations must produce the same JSON from
the same trees.

## Considered options

- **Cover only the documents the Report reads.** Fewer documents to hold stable, but the hand-offs
  between jobs would then change without a compatibility decision, and a later reader of one of them
  would find it already drifted.
- **Leave the types where they are and generate from each package.** Nothing moves, but nothing says
  where the contract ends, and the types that sit in `internal/app` cannot be imported at all.
- **A schema per document.** Each could be versioned alone, but the shared types are defined once per
  file and generated once per file.
- **A version field in every document.** Lets a single file say what it is, at the price of changing
  every document and every record already written to the ledger.
- **A schema emitter written in this repository, or a new library.** `go.vipengele.org/jsonschema` is
  the repository owner's own and already encodes the rules this contract needs: required unless a
  pointer or `omitempty`, declared enums, dynamic-key maps as `additionalProperties`, byte-stable output.

## Consequences

Moving the types changes every package that reads or writes a document, and supersedes the premise in
[ADR 0069](0069-a-recordings-history-is-a-deferred-closure-and-its-inputs-cross-a-boundary-type.md)
that a report document sits in `package main`. Its boundary types stay: a stage typed on a document
changes whenever the document does, and the document is now a published contract. The wire types
cannot use a custom marshaler or `,string`, because the generator refuses both.
