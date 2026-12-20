import { ComponentPanel, Header, LedgerState, LyditeProvider, OverviewCharts, OverviewTiles, ParityBanner, Tabs, ThisRun, WhatChanged } from "@lydite/react";
import { type InlineData, type InlineSource, inlineSource } from "@lydite/sdk";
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
                components: <LedgerState repository={repository}>{(h) => <ComponentPanel history={h} {...(comparison === undefined ? {} : { comparison })} />}</LedgerState>,
              }}
            </Tabs>
          </Stack>
        </Stack>
      </LyditeProvider>
    </LyditeRoot>
  );
}
