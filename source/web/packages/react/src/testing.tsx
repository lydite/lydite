import { Vipengele } from "@vipengele/react";
import { render } from "@testing-library/react";
import type { DataSource } from "@lydite/sdk";
import type { ReactElement } from "react";
import { LyditeProvider } from "./provider.tsx";

// renderWithSource mounts ui under the app-root provider and a LyditeProvider
// reading source, so a widget renders as it does in the Report. It is a test
// helper and is not part of the published package.
export function renderWithSource(ui: ReactElement, { source, branch }: { source: DataSource; branch: string }) {
  return render(
    <Vipengele scope={{ tag: "lydite-test" }}>
      <LyditeProvider source={source} branch={branch}>
        {ui}
      </LyditeProvider>
    </Vipengele>,
  );
}
