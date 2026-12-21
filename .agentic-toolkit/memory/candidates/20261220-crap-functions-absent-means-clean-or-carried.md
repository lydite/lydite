---
about: "A component's crap_functions list is absent both for 'none above the gate' and for 'carried from the baseline', so the report tells them apart by the carried flag, never by an empty list"
saw:
  - source/cli/internal/contract/measurements.go
  - source/web/packages/sdk/src/derive/components.ts
---

`contract.Component.CRAPFunctions` (`measurements.go`) holds only the functions scoring above the
CRAP threshold, worst first, and is `omitempty`: a measured component with none above the gate and
a component carried from the baseline both omit it. `crapView` in `derive/components.ts` therefore
checks `carried` first and answers `carried` (with the recorded `crap.above`, no list) before it
reads the list, and only then maps an empty list to `clean`. Reading the list first would show a
carried component's base figure as functions this run scored, or as a clean run.
