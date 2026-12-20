import { describe, expect, it } from "vitest";
import type { ComparisonState, Inline, Record as LedgerRecord } from "../generated/types.ts";
import { tiles } from "./tiles.ts";

const base: LedgerRecord = {
  kind: "entry",
  at: "2026-09-01T09:00:00Z",
  commit: "b",
  branch: "main",
  root_findings: { gitleaks: 1 },
  components: {
    a: {
      coverage: { covered: 8, total: 10 },
      crap: { above: 2, worst: 30 },
      tests: { total: 10, failed: 1, skipped: 1 },
      findings: { gosec: 2 },
    },
    b: { coverage: { covered: 2, total: 10 } },
  },
};

function inline(state: ComparisonState, withRun = true): Inline {
  return {
    at: "2026-09-02T09:00:00Z",
    comparison: { state },
    ...(withRun
      ? {
          run: {
            measurements: {
              tree: "t",
              components: {
                a: { covered: 9, total: 10, crap: { above: 1, worst: 20 } },
                b: { covered: 5, total: 10 },
              },
              tests: { a: { total: 12, failed: 0, skipped: 0 } },
            },
            documents: [
              { command: "scan", verdict: "fail", exit: 1, duration_ms: 1, rows: null, findings: [{ gate: "g", path: "p", line: 1, message: "m", site: "s", ordinal: 0 }] },
              { command: "test", verdict: "pass", exit: 0, duration_ms: 1, rows: null },
            ],
          },
        }
      : {}),
  } as Inline;
}

describe("tiles", () => {
  it("compares a run with a recorded base", () => {
    const t = tiles(inline("recorded"), base);
    expect(t.source).toBe("run");
    expect(t.comparison).toBe("recorded");
    expect(t.coveredLines).toEqual({ run: 14, base: 10, change: 4 });
    expect(t.totalLines).toEqual({ run: 20, base: 20, change: 0 });
    expect(t.testsPassed).toEqual({ run: 12, base: 8, change: 4 });
    expect(t.testsFailed).toEqual({ run: 0, base: 1, change: -1 });
    expect(t.crapAbove).toEqual({ run: 1, base: 2, change: -1 });
    expect(t.findings).toEqual({ run: 1, base: 3, change: -2 });
  });

  it.each(["no-record", "unresolved"] as const)("carries the run alone when the base is %s", (state) => {
    const t = tiles(inline(state), base);
    expect(t.comparison).toBe(state);
    expect(t.coveredLines).toEqual({ run: 14, base: null, change: null });
    expect(t.findings).toEqual({ run: 1, base: null, change: null });
  });

  it("shows the base's values when the report has no run", () => {
    const t = tiles(inline("recorded", false), base);
    expect(t.source).toBe("base");
    expect(t.coveredLines).toEqual({ run: null, base: 10, change: null });
    expect(t.testsPassed).toEqual({ run: null, base: 8, change: null });
    expect(t.findings).toEqual({ run: null, base: 3, change: null });
  });

  it("shows base values with no run even when the comparison is unresolved", () => {
    expect(tiles(inline("unresolved", false), base).crapAbove.base).toBe(2);
  });

  it("keeps an unmeasured side null, never zero", () => {
    const bare: LedgerRecord = { kind: "entry", at: "", commit: "c", branch: "main", components: { a: { coverage: { covered: 1, total: 2 } } } };
    const t = tiles(inline("recorded"), bare);
    expect(t.crapAbove).toEqual({ run: 1, base: null, change: null });
    expect(t.testsFailed).toEqual({ run: 0, base: null, change: null });
    expect(t.findings).toEqual({ run: 1, base: null, change: null });
  });

  it("keeps everything null with no run and no base", () => {
    const t = tiles(inline("no-record", false), undefined);
    expect(t.coveredLines).toEqual({ run: null, base: null, change: null });
    expect(t.findings).toEqual({ run: null, base: null, change: null });
  });

  it("reads a run with no document as no findings measurement", () => {
    const i = inline("recorded");
    delete i.run?.documents;
    expect(tiles(i, base).findings).toEqual({ run: null, base: 3, change: null });
  });

  it("reads a run with no scan document as no findings measurement", () => {
    const i = inline("recorded");
    i.run!.documents = i.run!.documents!.filter((d) => d.command === "test");
    expect(tiles(i, base).findings).toEqual({ run: null, base: 3, change: null });
  });

  it("reads an unmeasured scan row as no findings measurement", () => {
    const i = inline("recorded");
    const scan = i.run!.documents!.find((d) => d.command === "scan")!;
    scan.findings = [];
    scan.rows = [{ status: "unmeasured", label: "scan", value: "nothing ran" }];
    expect(tiles(i, base).findings).toEqual({ run: null, base: 3, change: null });
  });

  it("keeps the count but drops the change when a scanner crashed", () => {
    const i = inline("recorded");
    i.run!.documents!.find((d) => d.command === "scan")!.crashed = [{ gate: "gosec" }];
    const t = tiles(i, base);
    expect(t.findings).toEqual({ run: 1, base: 3, change: null });
    expect(t.findingsComplete).toBe(false);
  });

  it("keeps a crashed scan with no findings as an incomplete zero, not a clean one", () => {
    const i = inline("recorded");
    const scan = i.run!.documents!.find((d) => d.command === "scan")!;
    scan.findings = [];
    scan.crashed = [{ gate: "gitleaks" }];
    const t = tiles(i, base);
    expect(t.findings).toEqual({ run: 0, base: 3, change: null });
    expect(t.findingsComplete).toBe(false);
  });

  it("reads a scan with no crashed scanner as complete", () => {
    expect(tiles(inline("recorded"), base).findingsComplete).toBe(true);
  });

  it("reads a comparison-less report as no record", () => {
    const i = inline("recorded");
    delete i.comparison;
    expect(tiles(i, base).comparison).toBe("no-record");
  });
});
