import type { Trend } from "@lydite/sdk";
import { cleanup, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderWithSource } from "../testing.tsx";
import { fakeSource } from "@lydite/sdk";
import { TrendChart } from "./TrendChart.tsx";

type Props = { data: unknown[]; renderTooltipDetail: (p: { x: number; row: undefined }) => ReactNode } & Record<string, unknown>;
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

const trend: Trend = {
  points: [
    { x: 0, value: 4, commit: "aaaaaaa1", date: "2026-01-01T00:00:00Z", ruleset: "r1" },
    { x: 1, value: null, commit: "bbbbbbb2", date: "2026-01-02T00:00:00Z" },
    { x: 2, value: 6, commit: "ccccccc3", date: "2026-01-03T00:00:00Z", ruleset: "r2" },
  ],
  slots: [{ start: 0, end: 1, label: "2 commits missing" }],
  markers: [{ x: 2, label: "ruleset changed" }],
};

describe("TrendChart", () => {
  it("maps a trend onto the line chart's props", () => {
    render(<TrendChart trend={trend} label="Open findings" command="lydite scan" gate={5} />);
    const props = seen[0];
    expect(props?.data).toEqual([
      { x: 0, value: 4 },
      { x: 1, value: null },
      { x: 2, value: 6 },
    ]);
    expect(props).toMatchObject({
      xKey: "x",
      series: [{ key: "value", label: "Open findings" }],
      connectGaps: false,
      gaps: trend.slots,
      markers: trend.markers,
      referenceLines: [{ y: 5, label: "gate" }],
    });
  });

  it("draws no reference line without a gate", () => {
    render(<TrendChart trend={trend} label="x" command="lydite scan" />);
    expect(seen[0]).not.toHaveProperty("referenceLines");
  });

  it("shows commit, date and ruleset in the tooltip detail", () => {
    render(<TrendChart trend={trend} label="x" command="lydite scan" />);
    render(<>{seen[0]?.renderTooltipDetail({ x: 0, row: undefined })}</>);
    const text = screen.getByTestId("trend-detail").textContent ?? "";
    expect(text).toContain("aaaaaaa");
    expect(text).toContain("2026-01-01T00:00:00Z");
    expect(text).toContain("ruleset r1");
    expect(seen[0]?.renderTooltipDetail({ x: 9, row: undefined })).toBeNull();
  });

  it("renders GateDidNotRun, not a chart, when no point measured the metric", () => {
    const none: Trend = { ...trend, points: trend.points.map((p) => ({ ...p, value: null })) };
    renderWithSource(<TrendChart trend={none} label="x" command="lydite scan" />, { source: fakeSource({ asOf: "2026-01-01T00:00:00Z" }), branch: "main" });
    expect(screen.queryByTestId("line-chart")).toBeNull();
    expect(document.querySelector('[data-state="did-not-run"]')?.getAttribute("data-command")).toBe("lydite scan");
  });

  it("renders the no-rate panel, not GateDidNotRun, when a measurement was recorded but no point has a value", () => {
    const none: Trend = { ...trend, points: trend.points.map((p) => ({ ...p, value: null })) };
    render(<TrendChart trend={none} label="x" command="lydite mutation" measured />);
    expect(screen.queryByTestId("line-chart")).toBeNull();
    expect(document.querySelector('[data-state="did-not-run"]')).toBeNull();
    expect(document.querySelector('[data-state="empty"]')?.textContent).toContain("No rate available in this history");
  });

  it("draws the chart when a point has a value, whether or not a measurement is flagged", () => {
    render(<TrendChart trend={trend} label="x" command="lydite scan" measured />);
    expect(screen.getByTestId("line-chart")).not.toBeNull();
  });
});
