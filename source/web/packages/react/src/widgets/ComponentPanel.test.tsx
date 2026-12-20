import { fakeSource, history, type Record as LedgerRecord, type Run } from "@lydite/sdk";
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderWithSource } from "../testing.tsx";
import { ComponentPanel } from "./ComponentPanel.tsx";

type Props = { series?: { label: string }[] } & Record<string, unknown>;
const lines: Props[] = [];

vi.mock("@vipengele/react-charts", () => ({
  LineChart: (props: Props) => {
    lines.push(props);
    return <div data-testid="line-chart" />;
  },
  StackedBarChart: (): ReactNode => <div data-testid="stacked-bar-chart" />,
}));

afterEach(() => {
  cleanup();
  lines.length = 0;
  window.location.hash = "";
});

const asOf = "2026-01-02T03:04:05Z";
const entry = (commit: string, components: Record<string, unknown>): LedgerRecord => ({ kind: "entry", at: "2026-01-01T00:00:00Z", commit, branch: "main", components }) as LedgerRecord;
const ledger = history(
  [
    {
      values: [
        entry("c1", { api: { coverage: { covered: 50, total: 100 }, tests: { total: 10, failed: 1, skipped: 2 }, crap: { above: 3, worst: 40 }, mutation: { killed: 5, timed_out: 0, out_of_memory: 0, survived: 1, unviable: 0, acknowledged: 0 } }, web: { coverage: { covered: 10, total: 20 } } }),
      ],
      skipped: 0,
    },
  ],
  "main",
);
const run: Run = {
  commit: "r1",
  measurements: { tree: "t", components: { api: { covered: 60, total: 100, crap: { above: 1, worst: 31.5 } } }, tests: { api: { total: 12, failed: 0, skipped: 3 } } },
};

const show = (data: { run?: Run; ledger?: typeof ledger } = { run, ledger }) =>
  renderWithSource(<ComponentPanel history={data.ledger ?? ledger} comparison={{ state: "recorded", base_commit: "c1" }} />, { source: fakeSource({ asOf, data: { ledger: { main: data.ledger ?? ledger }, ...(data.run === undefined ? {} : { run: data.run }) } }), branch: "main" });

describe("ComponentPanel", () => {
  it("opens on the first component by name and shows the run's figures", async () => {
    show();
    const figures = await screen.findByRole("group", { name: "api figures" });
    expect(screen.getByRole("combobox", { name: "Component" }).textContent).toBe("api");
    expect(figures.textContent).toContain("60.0%");
    expect(figures.textContent).toContain("+10 pp vs base");
    expect(figures.textContent).toContain("Tests passed");
    expect(figures.textContent).toContain("9");
    expect(figures.textContent).toContain("Tests skipped");
    expect(figures.textContent).toContain("3");
    expect(figures.textContent).toMatch(/Tests failed/);
    expect(screen.getByRole("region", { name: "Mutants by outcome" })).toBeTruthy();
    expect(screen.getByRole("region", { name: "Functions over the CRAP gate" })).toBeTruthy();
  });

  it("shows the component the fragment's c parameter names", async () => {
    window.location.hash = "#/components?c=web";
    show();
    await screen.findByRole("group", { name: "web figures" });
    expect(screen.getByText("No mutation figures recorded for web")).toBeTruthy();
  });

  it("falls back to the default component for a name nothing records", async () => {
    window.location.hash = "#/components?c=nope";
    show();
    await screen.findByRole("group", { name: "api figures" });
  });

  it("writes the picked component to the fragment", async () => {
    show();
    await screen.findByRole("group", { name: "api figures" });
    fireEvent.click(screen.getByRole("combobox", { name: "Component" }));
    fireEvent.click(screen.getByRole("option", { name: "web" }));
    expect(window.location.hash).toBe("#/components?c=web");
    await screen.findByRole("group", { name: "web figures" });
  });

  it("shows the base's figures when there is no run", async () => {
    show({ ledger });
    const figures = await screen.findByRole("group", { name: "api figures" });
    await waitFor(() => expect(figures.textContent).toContain("50.0%"));
    expect(figures.textContent).toContain("the base's latest record");
  });

  it("falls back to the run's components when the history names none", async () => {
    show({ run, ledger: history([{ values: [{ kind: "entry", at: "2026-01-01T00:00:00Z", commit: "c0", branch: "main" } as LedgerRecord], skipped: 0 }], "main") });
    await screen.findByRole("group", { name: "api figures" });
  });

  it("says so when nothing names a component", async () => {
    show({ ledger: history([{ values: [{ kind: "entry", at: "2026-01-01T00:00:00Z", commit: "c0", branch: "main" } as LedgerRecord], skipped: 0 }], "main") });
    expect(await screen.findByText("No component is named by the history or this run")).toBeTruthy();
  });
});
