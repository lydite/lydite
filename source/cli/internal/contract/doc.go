// Package contract declares the wire types lydite writes: the shapes that
// cross a document, a ledger record or a process boundary.
//
// Every type here is data. It carries no custom marshaler, no `,string`
// option and no `any` field, so the document it encodes to is read off the
// declaration alone. Only methods that depend on nothing beyond the standard
// library live beside a type; logic that works over these types stays in the
// package that owns the concern.
//
// The package imports only the standard library, so any producer, reader or
// schema generator can import it without taking a dependency on a gate.
package contract
