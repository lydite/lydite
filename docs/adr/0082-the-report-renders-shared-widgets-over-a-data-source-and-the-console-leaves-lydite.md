# The report renders shared widgets over a data source, and the hosted dashboard leaves lydite

[ADR 0009](0009-quality-history-storage-and-access.md) planned one dashboard rendered two ways:
hosted, signing a viewer in and reading every repository they can see, and offline, as a single
HTML file `lydite report` writes. The hosted half has since grown a scope of its own — open pull
requests, dependency updates waiting on a person, triggering agentic-toolkit workflows, a portfolio
across repositories — that is live repository state and repository operations rather than anything
computed from a tree or a diff. That is not lydite's question. lydite judges code: the same commit
gets the same answer locally and in CI, and every number it records traces to one.

## Decision

**The hosted dashboard becomes a separate product, the Console, outside this repository.** It
inherits ADR 0009's access model — a static bundle holding no data, reading with the viewer's own
GitHub credentials — and with it the sign-in Worker of
[ADR 0080](0080-the-dashboard-signs-in-through-a-worker-that-keeps-the-refresh-token-in-a-cookie.md)
and the `lydite-dashboard` App. Triggering a workflow needs `actions: write`; that belongs on the
Console's own App, so the `contents: read` grant ADR 0009 argues for stays exactly that narrow.

**lydite keeps the Report**: one self-contained HTML file `lydite report` writes for one run plus
its base branch's history, needing no credential and no network to open. CI uploads it as an
unzipped artifact (`actions/upload-artifact` with `archive: false`), which GitHub opens in the
browser, and the standing comment gains one link to it and nothing else. ADR 0009's
"Publishing stays out of the CLI" holds unchanged: `lydite report` writes a file and stops.

**The Report and the Console render the same widgets over the same reader**, so the Console's
per-repository view is the Report's screens and not a second implementation of them. Three
packages, kept in this repository as a workspace, the first two published to npm:

- `@lydite/sdk` — the typed model of the ledger, projection, findings snapshot and a run's
  report documents, the derivations every view needs (a gap is a break, a first-parent mismatch is
  a break, absent is not zero, replaying finding transitions), and a **`DataSource` interface**
  the widgets read through. The interface is asynchronous and returns typed failures — no history,
  no access, rate limited, unavailable — and the data's age, because the Console's source meets
  all of them even though the Report's inlined source meets almost none. Shaping it only to the
  inlined source would make the Console change it, and every widget with it.
- `@lydite/react` — lydite-specific widgets (the parity banner, coverage against its gate, the
  finding panel, mutants by outcome), built on `vipengele/react` primitives and reading through a
  provider over a `DataSource`. Generic widgets go to `vipengele/react`.
- the Report app — the screens, over a `DataSource` that reads data `lydite report` inlined.

The GitHub-backed `DataSource` is the Console's, never the Report's.

**The format is a published contract**: a JSON Schema generated from the Go types that write it,
from which `@lydite/sdk`'s types are generated, so the writer and the reader cannot drift silently.
Changing the format becomes a compatibility decision rather than an internal edit. `1.0.0`, which
[ADR 0010](0010-repo-topology.md) reserved for the dashboard, is the release that ships the Report,
and from it the schema is `v1`: before it, the schema and the `@lydite/*` packages are `0.x` and may
break, each break declared as lydite's other API breaks are; from it, an incompatible change bumps
the schema's major, and the packages carry lydite's own major.

## Considered options

- **Grow lydite into the Console.** Every panel the Console adds — and each needs more permission —
  would ship in the binary every consumer runs as a gate, and the dashboard App's read-only grant
  would widen to `actions: write`.
- **A Report rendered by Go templates, with no JavaScript.** It opens anywhere, including where a
  browser will not run inline script, but the Console could not reuse a line of it and the two would
  implement every rendering rule twice.
- **`@lydite/sdk` and `@lydite/react` in repositories of their own.** A format change moves the Go
  writer, the schema, the reader and the widgets together; across repositories that is a release
  sequence with a window of mismatched versions. They can leave once the format settles; moving out
  later is cheap and merging back is not.

## Consequences

The Report is React, and its bundle is embedded in the binary, so `lydite report` needs no Node at
run time. GitHub's documentation promises an unzipped artifact only for HTML "without linked CSS or
JS"; inline script was verified separately to run. GitHub serves the file `inline` as `text/html`
with no Content-Security-Policy, from a storage origin (`*.blob.core.windows.net`) rather than
`github.com`, so script in the Report cannot reach a viewer's GitHub session. The link a comment
carries is the run's artifact page on `github.com`, which needs a viewer who can read the
repository, and stops resolving when the artifact expires (90 days by default) — a comment linking
an expired report says nothing about the change it was posted on.
