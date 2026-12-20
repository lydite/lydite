import type { MutationView } from "@lydite/sdk";
import { cleanup, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { MutantsByOutcome } from "./MutantsByOutcome.tsx";

type Props = { data: unknown[]; series: { key: string; label: string }[]; formatX: (x: number) => string; renderTooltipDetail: (p: { x: number; row: undefined }) => ReactNode } & Record<string, unknown>;
const seen: Props[] = [];

vi.mock("@vipengele/react-charts", () => ({
  StackedBarChart: (props: Props) => {
    seen.push(props);
    return <div data-testid="stacked-bar-chart" />;
  },
}));

afterEach(() => {
  cleanup();
  seen.length = 0;
});

const counts = { killed: 5, timed_out: 1, out_of_memory: 0, survived: 2, unviable: 3, acknowledged: 4 };
const view: MutationView = {
  state: "recorded",
  bars: [
    { x: 0, commit: "aaaaaaa1111", date: "2026-01-01T00:00:00Z", counts },
    { x: 2, commit: "ccccccc3333", date: "2026-01-03T00:00:00Z", counts: { ...counts, killed: 9 } },
  ],
};

describe("MutantsByOutcome", () => {
  it("draws one bar per recorded run with the six outcome series", () => {
    render(<MutantsByOutcome view={view} component="api" />);
    const props = seen[0];
    expect(props?.data).toEqual([
      { x: 0, ...counts },
      { x: 2, ...counts, killed: 9 },
    ]);
    expect(props?.series.map((s) => s.label)).toEqual(["Killed", "Timed out", "Out of memory", "Survived", "Unviable", "Acknowledged"]);
    expect(props?.xKey).toBe("x");
  });

  it("labels a bar with its short commit and details it in the tooltip", () => {
    render(<MutantsByOutcome view={view} component="api" />);
    expect(seen[0]?.formatX(2)).toBe("ccccccc");
    render(<>{seen[0]?.renderTooltipDetail({ x: 0, row: undefined })}</>);
    expect(screen.getByTestId("mutants-detail").textContent).toContain("2026-01-01T00:00:00Z");
    expect(seen[0]?.renderTooltipDetail({ x: 1, row: undefined })).toBeNull();
  });

  it("renders a panel, not a chart, when no mutation figure was recorded", () => {
    render(<MutantsByOutcome view={{ state: "none", bars: [] }} component="api" />);
    expect(seen).toHaveLength(0);
    expect(screen.getByRole("status").textContent).toContain("No mutation figures recorded for api");
  });
});
