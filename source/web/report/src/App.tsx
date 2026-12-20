import { ComponentPanel, Header, LedgerState, LyditeProvider, OverviewCharts, OverviewTiles, ParityBanner, Tabs, ThisRun, useLedger, WhatChanged } from "@lydite/react";
import { type History, type InlineData, type InlineSource, inlineSource } from "@lydite/sdk";
import { Stack } from "@vipengele/react-ui";
import { useMemo } from "react";
import { FindingsTab } from "./FindingsTab";
import { LyditeRoot } from "./theme/LyditeRoot";

export interface AppProps {
  /** The data the report reads; the page's own inlined `#lydite-data` element when absent. */
  source?: InlineSource;
  /** Overrides the base comparison and repository the source reads from the page's `#lydite-data` element. */
  inline?: InlineData;
}

export function App({ source, inline }: AppProps) {
  const data = useMemo(() => source ?? inlineSource(document), [source]);
  const comparison = inline ? inline.comparison : data.comparison;
  const repository = inline ? inline.repository : data.repository;
  const head = inline ? inline.head : data.head;
  return (
    <LyditeRoot>
      <LyditeProvider source={data} branch={data.branch ?? "main"}>
        <Stack as="main" gap="space-5">
          <Header />
          <Stack gap="space-5" style={{ padding: "0 var(--vpg-space-8) var(--vpg-space-8)" }}>
            <ParityBanner />
            <Tabs>
              {{
                overview: (
                  <Stack gap="space-5">
                    <ThisRun />
                    <OverviewTiles comparison={comparison} />
                    <LedgerState repository={repository}>
                      {(h) => (
                        <>
                          <OverviewCharts history={h} />
                          <WhatChanged history={h} repository={repository} gaps={false} />
                        </>
                      )}
                    </LedgerState>
                  </Stack>
                ),
                findings: <FindingsTab repository={repository} head={head} baseCommit={comparison?.base_commit} />,
                components: <ComponentsTab repository={repository} branch={data.branch ?? "main"} comparison={comparison} />,
              }}
            </Tabs>
          </Stack>
        </Stack>
      </LyditeProvider>
    </LyditeRoot>
  );
}

interface ComponentsTabProps {
  repository: string | undefined;
  branch: string;
  comparison: InlineData["comparison"];
}

// ComponentsTab shows the panel over a ledger that has records. A ledger that
// failed to read, or holds none, still gets the panel over an empty history,
// because the run's own tiles and CRAP functions do not come from the ledger;
// the ledger's notice renders above it. One LedgerState stays mounted at the
// same position in every state, so a settling ledger never remounts it and
// reads the ledger again.
function ComponentsTab({ repository, branch, comparison }: ComponentsTabProps) {
  const ledger = useLedger();
  const panel = (history: History) => <ComponentPanel history={history} {...(comparison === undefined ? {} : { comparison })} />;
  const fallback =
    ledger.status === "failed" || (ledger.status === "ready" && ledger.data.records.length === 0)
      ? panel(ledger.status === "ready" ? ledger.data : { branch, records: [], skipped: 0 })
      : null;
  return (
    <Stack gap="space-5">
      <LedgerState repository={repository}>{panel}</LedgerState>
      {fallback}
    </Stack>
  );
}
