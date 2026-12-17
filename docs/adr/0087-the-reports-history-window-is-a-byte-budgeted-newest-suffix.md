# The Report's history window is a byte-budgeted newest suffix

`lydite report` inlines a branch's quality history into the page it writes, and the page is a
single HTML file CI uploads and a person opens. The history has no upper bound of its own: a busy
repository records on every push to the default branch. Something has to bound the history that reaches the
page, and the bound has to leave the page truthful about what it holds.

## Decision

The history inlined for a branch is the newest suffix of its records that fits **400 KiB** of
encoded JSON. Whole records are dropped from the oldest end until the rest fit; a record is never
cut. The budget is a fixed constant (`reportstages.WindowBudget`), and it applies per branch to each
ledger only, so a page reading base and head can carry up to two windows. The open-findings
snapshot is inlined whole, like the run's own documents: they describe the one run the report is
about and a document cut short would describe nothing.

The page labels the window: where it starts and how many older records it left out. A window that
holds the whole history says nothing was dropped.

## Alternatives refused

- **A fixed record count or a time window.** A record's size varies with the number of
  components and findings it carries, so neither bounds the page. A repository with many
  components would produce a page over the size the bundle guard and the artifact viewer are
  sized for, and one with few would be cut short for nothing.
- **A flag.** The page depends on the bound to stay a single openable file, so a flag makes a
  second knob for a bound nobody should be tuning per invocation, and a page written with a
  larger value is a page that may not open.
- **Truncating a record.** A record with some of its components or findings removed is a
  well-formed record that states something false about that run. Dropping a whole record leaves
  a gap the page can name; cutting one leaves a figure nothing marks as partial.
