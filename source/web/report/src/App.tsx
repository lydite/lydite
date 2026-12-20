import { Header, LedgerState, LyditeProvider, OverviewCharts, OverviewTiles, ParityBanner, Tabs, ThisRun, WhatChanged } from "@lydite/react";
import { type InlineData, InlineElementId, type InlineSource, inlineSource } from "@lydite/sdk";
import { Stack } from "@vipengele/react-ui";
import { useMemo } from "react";
import { LyditeRoot } from "./theme/LyditeRoot";

export interface AppProps {
  /** The data the report reads; the page's own inlined `#lydite-data` element when absent. */
  source?: InlineSource;
  /** The inlined document's own fields the source does not expose (the base comparison and repository); the page's `#lydite-data` element when absent. */
  inline?: InlineData;
}

// pageInline is the page's inlined document, or none when the element is absent
// or not JSON; the source reports that failure itself.
function pageInline(): InlineData | undefined {
  try {
    return JSON.parse(document.getElementById(InlineElementId)?.textContent ?? "") as InlineData;
  } catch {
    return undefined;
  }
}

export function App({ source, inline }: AppProps) {
  const data = useMemo(() => source ?? inlineSource(document), [source]);
  const extra = useMemo(() => inline ?? pageInline(), [inline]);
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
                    <OverviewTiles comparison={extra?.comparison} />
                    <LedgerState>
                      {(h) => (
                        <>
                          <OverviewCharts history={h} />
                          <WhatChanged history={h} repository={extra?.repository} />
                        </>
                      )}
                    </LedgerState>
                  </Stack>
                ),
              }}
            </Tabs>
          </Stack>
        </Stack>
      </LyditeProvider>
    </LyditeRoot>
  );
}
