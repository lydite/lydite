import { fakeSource, history, type Record as LedgerRecord } from "@lydite/sdk";
import { cleanup, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderWithSource } from "../testing.tsx";
import { OverviewCharts } from "./OverviewCharts.tsx";

type Props = { data: { x: number; value: number | null }[]; series: { label: string }[]; referenceLines?: unknown[]; renderTooltipDetail: () => ReactNode };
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

const asOf = "2026-01-02T03:04:05Z";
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
const show = (skipped: number, props: Parameters<typeof OverviewCharts>[0] = {}) =>
  renderWithSource(<OverviewCharts {...props} />, { source: fakeSource({ asOf, data: { ledger: { main: history([{ values: [entry], skipped }], "main") } } }), branch: "main" });
const chart = (label: string) => seen.find((p) => p.series[0]?.label === label);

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
    expect(screen.queryByRole("note")).toBeNull();
  });

  it("draws no gate line without a gate", async () => {
    show(0);
    await waitFor(() => expect(seen.length).toBeGreaterThan(0));
    expect(chart("Coverage: app")).not.toHaveProperty("referenceLines");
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
    renderWithSource(<OverviewCharts />, {
      source: fakeSource({ asOf, data: { ledger: { main: history([{ values: [{ ...entry, components: undefined, root_findings: undefined }], skipped: 0 }], "main") } } }),
      branch: "main",
    });
    await waitFor(() => expect(document.querySelector('[data-state="did-not-run"]')).not.toBeNull());
  });

  it("shows the base's failure state, not charts", async () => {
    renderWithSource(<OverviewCharts />, { source: fakeSource({ asOf, failures: { ledger: { kind: "no-access" } } }), branch: "main" });
    await waitFor(() => expect(document.querySelector('[data-state="no-access"]')).not.toBeNull());
    expect(seen.length).toBe(0);
  });
});
