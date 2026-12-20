import { history, type Record as LedgerRecord } from "@lydite/sdk";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { OverviewCharts } from "./OverviewCharts.tsx";

type Props = { data: { x: number; value: number | null }[]; series: { label: string }[]; referenceLines?: unknown[]; formatY?: (value: number) => string; renderTooltipDetail: () => ReactNode };
const seen: Props[] = [];

vi.mock("@vipengele/react-charts", () => ({
  LineChart: (props: Props) => {
    seen.push(props);
    return <div data-testid="line-chart" />;
  },
}));

afterEach(() => {
  cleanup();
  seen.length = 0;
});

const entry: LedgerRecord = {
  kind: "entry",
  at: "2026-01-01T00:00:00Z",
  commit: "c1",
  branch: "main",
  root_findings: { semgrep: 1 },
  components: {
    app: { coverage: { covered: 50, total: 100 }, tests: { total: 4, failed: 1, skipped: 0 }, crap: { above: 2, worst: 40 }, mutation: { killed: 3, timed_out: 0, out_of_memory: 0, survived: 1, unviable: 0, acknowledged: 0 }, findings: { gosec: 2 } },
  },
};
const show = (skipped: number, props: Partial<Parameters<typeof OverviewCharts>[0]> = {}, record: LedgerRecord = entry) =>
  render(<OverviewCharts history={history([{ values: [record], skipped }], "main")} {...props} />);
const chart = (label: string) => seen.find((p) => p.series[0]?.label === label);
const section = (container: HTMLElement, id: string) => container.querySelector(`[data-chart="${id}"]`);

describe("OverviewCharts", () => {
  it("draws coverage per component with its gate, tests, findings per gate, CRAP and kill rate", async () => {
    show(0, { coverageGate: 80 });
    await waitFor(() => expect(seen.length).toBe(7));
    expect(chart("Coverage: app")?.data).toEqual([{ x: 0, value: 50 }]);
    expect(chart("Coverage: app")?.referenceLines).toEqual([{ y: 80, label: "gate" }]);
    expect(chart("Tests passed")?.data[0]?.value).toBe(3);
    expect(chart("Tests failed")?.data[0]?.value).toBe(1);
    expect(chart("Open findings: gosec")?.data[0]?.value).toBe(2);
    expect(chart("Open findings: semgrep")?.data[0]?.value).toBe(1);
    expect(chart("Functions above the CRAP threshold")?.data[0]?.value).toBe(2);
    expect(chart("Mutation kill rate")?.data[0]?.value).toBe(75);
    expect(chart("Coverage: app")?.formatY?.(50)).toBe("50.0%");
    expect(chart("Mutation kill rate")?.formatY?.(75)).toBe("75.0%");
    expect(chart("Tests passed")).not.toHaveProperty("formatY");
    expect(screen.queryByRole("note")).toBeNull();
  });

  it("draws no gate line without a gate", async () => {
    show(0);
    await waitFor(() => expect(seen.length).toBeGreaterThan(0));
    expect(chart("Coverage: app")).not.toHaveProperty("referenceLines");
  });

  it("caps the chart track minimum at the container width so a narrow viewport does not overflow", async () => {
    const { container } = show(0);
    await waitFor(() => expect(seen.length).toBeGreaterThan(0));
    const grid = [...container.querySelectorAll<HTMLElement>("div")].find((d) => d.style.gridTemplateColumns !== "");
    expect(grid?.style.gridTemplateColumns).toContain("min(100%, 22rem)");
  });

  it("notes ledger lines that would not parse", async () => {
    show(2);
    await waitFor(() => expect(screen.getByRole("note").textContent).toContain("2 ledger lines would not parse and are left out"));
  });

  it("notes a single unparsed line in the singular", async () => {
    show(1);
    await waitFor(() => expect(screen.getByRole("note").textContent).toContain("1 ledger line would not parse and is left out"));
  });

  it("shows the did-not-run state for a metric nothing measured", async () => {
    show(0, {}, { ...entry, components: undefined, root_findings: undefined });
    await waitFor(() => expect(document.querySelector('[data-state="did-not-run"]')).not.toBeNull());
  });

  it("shows the no-rate panel, not did-not-run, for a kill rate whose only mutants are unviable or acknowledged", async () => {
    const mutation = { killed: 0, timed_out: 0, out_of_memory: 0, survived: 0, unviable: 3, acknowledged: 1 };
    const { container } = show(0, {}, { ...entry, components: { app: { mutation } } });
    await waitFor(() => expect(section(container, "mutation")).not.toBeNull());
    expect(section(container, "mutation")?.querySelector('[data-state="did-not-run"]')).toBeNull();
    expect(section(container, "mutation")?.querySelector('[data-state="empty"]')?.textContent).toContain("No rate available in this history");
  });

  it("shows the no-rate panel for a coverage chart whose component recorded zero total lines", async () => {
    const { container } = show(0, {}, { ...entry, components: { app: { coverage: { covered: 0, total: 0 } } } });
    await waitFor(() => expect(section(container, "coverage-app")).not.toBeNull());
    expect(section(container, "coverage-app")?.querySelector('[data-state="did-not-run"]')).toBeNull();
    expect(section(container, "coverage-app")?.querySelector('[data-state="empty"]')?.textContent).toContain("No rate available in this history");
  });
});
