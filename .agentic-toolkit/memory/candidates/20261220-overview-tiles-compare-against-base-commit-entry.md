---
about: "The Report's tiles compare a run with the ledger entry named by Inline.comparison.base_commit, never the newest entry, and the page's comparison and repository are read from #lydite-data in App.tsx because InlineSource does not expose them"
saw:
  - source/web/packages/react/src/widgets/OverviewTiles.tsx
  - source/web/packages/sdk/src/source/inline.ts
  - source/web/report/src/App.tsx
  - source/cli/internal/stages/report/history.go
---

`comparison.base_commit` is the merge-base of the head with the base branch, and the CLI marks the
comparison `recorded` only when the history holds an entry for exactly that commit
(`stages/report/history.go`). A branch behind its base has newer entries than that commit, so
`OverviewTiles` selects the entry whose `commit` equals `base_commit` when the report has a run and
the state is `recorded`; the newest entry is the base only in the no-run view. A `base_commit` entry
outside the inlined window leaves no base record, which the tiles word as unreadable or not
inlined, not as unmeasured.

`InlineSource` (`sdk/src/source/inline.ts`) exposes `branch` and the `DataSource` reads, not
`comparison` or `repository`, so `App.tsx` parses `#lydite-data` a second time for them and passes
them to the widgets as props.

The run's open-findings count comes from the `scan` document alone, because the base ledger counts
scanner-gate findings only; other commands' documents can carry findings of their own.
