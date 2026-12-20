import { describe, expect, it } from "vitest";
import type { Record as LedgerRecord } from "../generated/types.ts";
import { history } from "./index.ts";
import {
  coveredLines,
  crapAbove,
  killedMutants,
  openFindingsOf,
  scoredMutants,
  testsFailed,
  testsPassed,
  totalLines,
  trend,
} from "./trend.ts";

function entry(at: string, commit: string, parent: string, extra: Partial<LedgerRecord> = {}): LedgerRecord {
  return { kind: "entry", at, commit, parent, branch: "main", ...extra };
}

function gap(at: string, commit: string, missing?: number): LedgerRecord {
  return { kind: "gap", at, commit, branch: "main", gap: { reason: "r", ...(missing ? { missing } : {}) } };
}

function read(...records: LedgerRecord[]) {
  return history([{ values: records, skipped: 0 }], "main");
}

const cov = (covered: number, total: number) => ({ components: { a: { coverage: { covered, total } } } });

describe("trend", () => {
  it("gives each entry an ordinal x and its commit, date and ruleset", () => {
    const t = trend(read(entry("2026-09-01T09:00:00Z", "a", "0", { ruleset: { version: "1", hash: "h" } })), coveredLines);
    expect(t.points).toEqual([{ x: 0, value: null, commit: "a", date: "2026-09-01T09:00:00Z", ruleset: "h" }]);
  });

  it("reads an absent gate as null, never zero", () => {
    const t = trend(
      read(entry("2026-09-01T09:00:00Z", "a", "0", cov(0, 4)), entry("2026-09-02T09:00:00Z", "b", "a")),
      coveredLines,
    );
    expect(t.points.map((p) => p.value)).toEqual([0, null]);
  });

  it("labels a gap with its missing count", () => {
    const t = trend(read(entry("2026-09-01T09:00:00Z", "a", "0"), gap("2026-09-02T09:00:00Z", "b", 3), entry("2026-09-02T09:00:00Z", "b", "x")), coveredLines);
    expect(t.slots).toEqual([{ start: 0, end: 1, label: "3 commits missing" }]);
  });

  it("labels a gap with no missing count as width unknown", () => {
    const t = trend(read(entry("2026-09-01T09:00:00Z", "a", "0"), gap("2026-09-02T09:00:00Z", "b"), entry("2026-09-02T09:00:00Z", "b", "a")), coveredLines);
    expect(t.slots).toEqual([{ start: 0, end: 1, label: "width unknown" }]);
  });

  it("shades a parent mismatch that has no gap record", () => {
    const t = trend(read(entry("2026-09-01T09:00:00Z", "a", "0"), entry("2026-09-02T09:00:00Z", "c", "b")), coveredLines);
    expect(t.slots).toEqual([{ start: 0, end: 1, label: "width unknown" }]);
  });

  it("never reads the window's first record as a mismatch", () => {
    const t = trend(read(entry("2026-09-01T09:00:00Z", "b", "zzz"), entry("2026-09-02T09:00:00Z", "c", "b")), coveredLines);
    expect(t.slots).toEqual([]);
  });

  it("starts a leading gap's slot at the first point", () => {
    const t = trend(read(gap("2026-09-01T09:00:00Z", "a", 2), entry("2026-09-01T09:00:00Z", "a", "0")), coveredLines);
    expect(t.slots).toEqual([{ start: 0, end: 0, label: "2 commits missing" }]);
  });

  it("marks a ruleset hash change between two entries that both have one", () => {
    const r = (hash: string) => ({ ruleset: { version: "1", hash } });
    const t = trend(
      read(entry("2026-09-01T09:00:00Z", "a", "0", r("h1")), entry("2026-09-02T09:00:00Z", "b", "a", r("h2")), entry("2026-09-03T09:00:00Z", "c", "b", r("h2"))),
      coveredLines,
    );
    expect(t.markers).toEqual([{ x: 1, label: "ruleset changed" }]);
  });

  it("marks nothing when a ruleset is missing between two present ones", () => {
    const r = (hash: string) => ({ ruleset: { version: "1", hash } });
    const t = trend(
      read(entry("2026-09-01T09:00:00Z", "a", "0", r("h1")), entry("2026-09-02T09:00:00Z", "b", "a"), entry("2026-09-03T09:00:00Z", "c", "b", r("h2"))),
      coveredLines,
    );
    expect(t.markers).toEqual([]);
  });
});

describe("selectors", () => {
  const p = (extra: Partial<LedgerRecord>) => trend(read(entry("2026-09-01T09:00:00Z", "a", "0", extra)), (x) => x as never).points[0]?.value as never;
  const rich: Partial<LedgerRecord> = {
    root_findings: { gitleaks: 2 },
    components: {
      a: {
        coverage: { covered: 3, total: 4 },
        crap: { above: 1, worst: 40 },
        tests: { total: 10, failed: 2, skipped: 1 },
        mutation: { killed: 5, timed_out: 1, out_of_memory: 3, survived: 2, unviable: 0, acknowledged: 0 },
        findings: { gosec: 3 },
      },
      b: { coverage: { covered: 1, total: 2 }, findings: { gosec: 1 } },
    },
  };

  it("sums an integer over the components that measured it", () => {
    const run = (s: (x: never) => number | null) => s(p(rich));
    expect([coveredLines, totalLines, testsPassed, testsFailed, crapAbove, killedMutants, scoredMutants].map(run)).toEqual([4, 6, 7, 2, 1, 9, 11]);
  });

  it("adds the root's findings to the components' and is null when no scope ran the gate", () => {
    expect(openFindingsOf("gosec")(p(rich))).toBe(4);
    expect(openFindingsOf("gitleaks")(p(rich))).toBe(2);
    expect(openFindingsOf("semgrep")(p(rich))).toBeNull();
  });
});
