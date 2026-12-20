import { Tabs as BaseTabs, Typography } from "@vipengele/react-ui";
import type { ReactNode } from "react";
import { useFragmentTab } from "../hooks.ts";

export const tabs = [
  { id: "overview", label: "Overview" },
  { id: "findings", label: "Findings" },
  { id: "components", label: "Components" },
] as const;

export type TabId = (typeof tabs)[number]["id"];

export interface TabsProps {
  children?: Partial<Record<TabId, ReactNode>>;
}

// Tabs lays out the report's three tabs. A tab whose content the caller does
// not supply shows an empty panel saying so, never a blank one. The selected tab
// is the URL fragment's (`#/overview`, `#/findings`, `#/components`), overview
// when it names none.
export function Tabs({ children = {} }: TabsProps) {
  const [selected, select] = useFragmentTab(tabs.map(({ id }) => id), "overview");
  return (
    <BaseTabs value={selected} onChange={(id) => select(id as TabId)}>
      <BaseTabs.List aria-label="Report sections">
        {tabs.map(({ id, label }) => (
          <BaseTabs.Tab key={id} value={id}>
            {label}
          </BaseTabs.Tab>
        ))}
      </BaseTabs.List>
      {tabs.map(({ id, label }) => (
        <BaseTabs.Panel key={id} value={id}>
          {children[id] ?? (
            <Typography variant="body-md" color="secondary">
              The {label} content comes with the next feature.
            </Typography>
          )}
        </BaseTabs.Panel>
      ))}
    </BaseTabs>
  );
}
