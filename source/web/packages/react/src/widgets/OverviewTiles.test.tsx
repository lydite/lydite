import { fakeSource, history, type Record as LedgerRecord, type Run } from "@lydite/sdk";
import { cleanup, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderWithSource } from "../testing.tsx";
import { OverviewTiles, percentOf, sparkValues } from "./OverviewTiles.tsx";

vi.mock("@vipengele/react-ui", async (original) => ({
  ...(await original<object>()),
  Sparkline: ({ values }: { values: (number | null)[] }) => <div data-testid="spark">{values.join(",")}</div>,
}));

afterEach(cleanup);

const asOf = "2026-01-02T03:04:05Z";
const entry = (covered: number, failed: number): LedgerRecord => ({
  kind: "entry",
  at: "2026-01-01T00:00:00Z",
  commit: "c1",
  branch: "main",
  components: { app: { coverage: { covered, total: 100 }, tests: { total: 10, failed, skipped: 0 }, crap: { above: 2, worst: 40 }, findings: { gosec: 3 } } },
});
const entryAt = (commit: string, covered: number, rest: Partial<LedgerRecord> = {}): LedgerRecord => ({ ...entry(covered, 1), commit, ...rest });
const ledger = (...r: LedgerRecord[]) => history([{ values: r, skipped: 0 }], "main");
const run: Run = {
  commit: "c2",
  measurements: { tree: "t", components: { app: { covered: 85, total: 100, crap: { above: 1, worst: 31 } } }, tests: { app: { total: 12, failed: 0, skipped: 0 } } },
  documents: [{ command: "scan", verdict: "pass", exit: 0, duration_ms: 1, rows: [], findings: [{ gate: "gosec", path: "a", line: 1, message: "m", site: "s", ordinal: 1 }] }],
};
const show = (data: Parameters<typeof fakeSource>[0]["data"], props: Parameters<typeof OverviewTiles>[0] = {}, failures = {}) =>
  renderWithSource(<OverviewTiles {...props} />, { source: fakeSource({ asOf, data, failures }), branch: "main" });
const tile = (label: string) => screen.getByRole("group", { name: (name) => name.includes(label) });

describe("OverviewTiles", () => {
  it("shows the run's values against the base when the base was recorded", async () => {
    show({ run, ledger: { main: ledger(entry(80, 1)) } }, { comparison: { state: "recorded", base_commit: "c1" }, coverageGate: 80 });
    await waitFor(() => expect(tile("Coverage").textContent).toContain("85.0%"));
    expect(tile("Coverage").textContent).toContain("+5 pp vs base");
    expect(tile("Coverage").textContent).toContain("gate 80%");
    expect(tile("Tests passed").textContent).toContain("0 failed");
    expect(tile("Tests passed").textContent).toContain("+3 vs base");
    expect(tile("CRAP above 30").textContent).toContain("-1 vs base");
    expect(tile("Open findings").textContent).toContain("-2 vs base");
    expect(screen.getAllByTestId("spark")[0]?.textContent).toBe("80");
  });

  it("states an unchanged figure as an unsigned zero against the base", async () => {
    show({ run, ledger: { main: ledger(entry(85, 1)) } }, { comparison: { state: "recorded", base_commit: "c1" } });
    await waitFor(() => expect(tile("Coverage").textContent).toContain("0 pp vs base"));
    expect(tile("Coverage").textContent).not.toContain("+0");
  });

  it("compares with the entry named by base_commit, not the newest entry", async () => {
    show({ run, ledger: { main: ledger(entryAt("m", 80), entryAt("newer", 60)) } }, { comparison: { state: "recorded", base_commit: "m" } });
    await waitFor(() => expect(tile("Coverage").textContent).toContain("+5 pp vs base"));
  });

  it("derives no change when the base_commit entry is outside the history window", async () => {
    show({ run, ledger: { main: ledger(entryAt("newer", 60)) } }, { comparison: { state: "recorded", base_commit: "m" } });
    await waitFor(() => expect(tile("Coverage").textContent).toContain("85.0%"));
    expect(tile("Coverage").textContent).not.toMatch(/\d pp vs base/);
  });

  it.each(["no-record", "unresolved"] as const)("states there is no base record and no change for a %s comparison", async (state) => {
    show({ run, ledger: { main: ledger(entry(80, 1)) } }, { comparison: { state } });
    await waitFor(() => expect(tile("Coverage").textContent).toContain("85.0%"));
    expect(tile("Coverage").textContent).toContain("no base record");
    expect(tile("Coverage").textContent).not.toContain("vs base");
  });

  it("shows the base's latest record, saying so, when the report has no run", async () => {
    show({ ledger: { main: ledger(entry(80, 1)) } });
    await waitFor(() => expect(tile("Coverage").textContent).toContain("80.0%"));
    expect(tile("Coverage").textContent).toContain("the base's latest record");
    expect(tile("Tests passed").textContent).toContain("1 failed");
  });

  it("shows a figure nothing measured as not measured, never zero, and draws no sparkline without history", async () => {
    show({ run: { commit: "c2" } }, {}, { ledger: { kind: "no-history" } });
    await waitFor(() => expect(tile("Coverage").textContent).toContain("not measured"));
    expect(tile("Tests passed").textContent).toContain("not measured failed");
    expect(screen.queryByTestId("spark")).toBeNull();
  });

  it("says a recorded base that did not measure a figure did not", async () => {
    show({ run, ledger: { main: ledger({ kind: "entry", at: "2026-01-01T00:00:00Z", commit: "c1", branch: "main" }) } }, { comparison: { state: "recorded", base_commit: "c1" } });
    await waitFor(() => expect(tile("Coverage").textContent).toContain("not measured on the base"));
  });

  it("says a run that did not measure coverage did not, not that the base lacks it", async () => {
    show({ run: { commit: "c2" }, ledger: { main: ledger(entry(80, 1)) } }, { comparison: { state: "recorded", base_commit: "c1" } });
    await waitFor(() => expect(tile("Coverage").textContent).toContain("not measured in this run"));
    expect(tile("Coverage").textContent).not.toContain("not measured on the base");
  });

  it("says the base record was not inlined, not that the base lacks the figures, when the window inlined no records", async () => {
    show({ run, ledger: { main: history([{ values: [], skipped: 3 }], "main") } }, { comparison: { state: "recorded", base_commit: "c1" } });
    await waitFor(() => expect(tile("Coverage").textContent).toContain("85.0%"));
    expect(tile("Coverage").textContent).toContain("could not be read or was not inlined");
    expect(tile("Coverage").textContent).not.toContain("not measured on the base");
  });

  it("says the base record could not be read, not that the base lacks the figures, when the ledger failed", async () => {
    show({ run }, { comparison: { state: "recorded", base_commit: "c1" } }, { ledger: { kind: "unavailable" } });
    await waitFor(() => expect(tile("Coverage").textContent).toContain("85.0%"));
    expect(tile("Coverage").textContent).toContain("could not be read or was not inlined");
    expect(tile("Coverage").textContent).not.toContain("not measured on the base");
  });

  it.each([
    [[], "at least 0"],
    [run.documents![0]!.findings, "at least 1"],
  ] as const)("shows a crashed scan's findings as a floor naming the crash, never a bare count", async (findings, floor) => {
    const crashed: Run = { ...run, documents: [{ ...run.documents![0]!, findings: [...(findings ?? [])], crashed: [{ gate: "gitleaks" }] }] };
    show({ run: crashed, ledger: { main: ledger(entry(80, 1)) } }, { comparison: { state: "recorded", base_commit: "c1" } });
    await waitFor(() => expect(tile("Open findings").textContent).toContain(floor));
    expect(tile("Open findings").textContent).toContain("a scanner crashed");
    expect(tile("Open findings").textContent).not.toContain("vs base");
  });

  it("says it is reading while loading", () => {
    show({ run });
    expect(screen.getByRole("status").getAttribute("data-state")).toBe("loading");
  });

  it("shows an empty state with neither a run nor a base record", async () => {
    show({}, {}, {});
    await waitFor(() => expect(screen.getByRole("status").getAttribute("data-state")).toBe("empty"));
  });
});

describe("OverviewTiles layout", () => {
  it("lets a tile track shrink below its minimum width in a narrow container", async () => {
    const { container } = show({ run, ledger: { main: ledger(entry(80, 1)) } });
    await waitFor(() => expect(tile("Coverage").textContent).toContain("85.0%"));
    const grid = [...container.querySelectorAll<HTMLElement>("div")].find((d) => d.style.gridTemplateColumns !== "");
    expect(grid?.style.gridTemplateColumns).toContain("min(100%, 14rem)");
  });
});

describe("percentOf", () => {
  it.each([
    [1, 4, 25],
    [null, 4, null],
    [1, null, null],
    [0, 0, null],
  ])("%s of %s is %s", (part, whole, want) => expect(percentOf(part, whole)).toBe(want));
});

describe("sparkValues", () => {
  const points = [10, 20, 30].map((value, x) => ({ x, value, commit: `c${x}`, date: "d" }));
  it("puts a null before the point that follows a gap", () => {
    expect(sparkValues({ points, slots: [{ start: 0, end: 1, label: "2 commits missing" }] })).toEqual([10, null, 20, 30]);
  });
  it("leaves a history with no slot unchanged", () => {
    expect(sparkValues({ points, slots: [] })).toEqual([10, 20, 30]);
  });
  it("ignores a slot before the first point and breaks once per point", () => {
    const slot = { start: 0, end: 0, label: "x" };
    expect(sparkValues({ points, slots: [slot, { ...slot, end: 2 }, { ...slot, end: 2 }] })).toEqual([10, 20, null, 30]);
  });
});

describe("OverviewTiles sparkline", () => {
  const first = entryAt("a", 70, { at: "2026-01-01T00:00:00Z" });
  const second = entryAt("b", 80, { at: "2026-01-03T00:00:00Z", parent: "a" } as Partial<LedgerRecord>);
  const spark = () => screen.getAllByTestId("spark")[0]?.textContent;

  it("breaks the line between two entries with a gap record between them", async () => {
    const gap = { kind: "gap", at: "2026-01-02T00:00:00Z", commit: "g", branch: "main", gap: { missing: 2 } } as LedgerRecord;
    show({ run, ledger: { main: ledger(first, gap, second) } });
    await waitFor(() => expect(spark()).toBe("70,,80"));
  });

  it("sums every gate's findings across the root and the components into the findings line, and leaves a point with no gate unplotted", async () => {
    const scanned = entryAt("a", 70, { at: "2026-01-01T00:00:00Z", root_findings: { gitleaks: 2 } });
    const unscanned = { kind: "entry", at: "2026-01-03T00:00:00Z", commit: "b", branch: "main", parent: "a" } as LedgerRecord;
    show({ run, ledger: { main: ledger(scanned, unscanned) } });
    await waitFor(() => expect(screen.getAllByTestId("spark")[2]?.textContent).toBe("5,"));
  });

  it("draws no break between consecutive entries when no gap record lies between them", async () => {
    show({ run, ledger: { main: ledger(first, second) } });
    await waitFor(() => expect(spark()).toBe("70,80"));
  });
});
