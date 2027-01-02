---
about: "Four Go tests fail when the suite runs as root, because a file mode does not stop root reading or writing"
saw:
  - source/cli/internal/ledger
  - source/cli/internal/gitstate
  - source/cli/internal/app
---

`TestAnUnreadableExemptionsFileIsRefused` (`source/cli/internal/app`),
`TestAppendReportsAWriteItCouldNotMake` and `TestAnUnreadablePartitionIsAnErrorRatherThanAMiss`
(`source/cli/internal/ledger`) and `TestAWriteThatCannotBeStagedOrCommittedFails` (`source/cli/internal/gitstate`) fail as uid 0 and pass as an unprivileged user. A failure of only
these in a root container is not caused by the change under test.
