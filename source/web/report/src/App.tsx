import { Header, LedgerState, LyditeProvider, ParityBanner, Tabs, ThisRun } from "@lydite/react";
import { type InlineSource, inlineSource } from "@lydite/sdk";
import { Stack } from "@vipengele/react-ui";
import { useMemo } from "react";
import { LyditeRoot } from "./theme/LyditeRoot";

export interface AppProps {
  /** The data the report reads; the page's own inlined `#lydite-data` element when absent. */
  source?: InlineSource;
}

export function App({ source }: AppProps) {
  const data = useMemo(() => source ?? inlineSource(document), [source]);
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
                    <LedgerState>{() => null}</LedgerState>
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
