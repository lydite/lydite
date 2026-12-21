import { describe, expect, it } from "vitest";
import type { Measurements, Record as LedgerRecord } from "../generated/types.ts";
import {
  componentCovered,
  componentCrapAbove,
  componentNames,
  componentTrend,
  crapView,
  defaultComponent,
  mutationView,
} from "./components.ts";
import { history } from "./index.ts";

function entry(at: string, commit: string, extra: Partial<LedgerRecord> = {}): LedgerRecord {
  return { kind: "entry", at, commit, branch: "main", ...extra };
}

function read(...records: LedgerRecord[]) {
  return history([{ values: records, skipped: 0 }], "main");
}

const mut = { killed: 3, timed_out: 1, out_of_memory: 0, survived: 2, unviable: 0, acknowledged: 1 };
const fn = (name: string, score: number) => ({ name, file: "f.go", line: 1, complexity: 5, covered: 1, total: 4, score });

describe("componentNames and defaultComponent", () => {
  const h = read(
    entry("2026-09-01T09:00:00Z", "a", { components: { b: { coverage: { covered: 1, total: 2 } } } }),
    entry("2026-09-02T09:00:00Z", "c", { components: { z: { coverage: { covered: 1, total: 2 } }, m: { coverage: { covered: 1, total: 2 } } } }),
  );
  const run: Measurements = { tree: "t", components: { r: { covered: 1, total: 2 } } };

  it("lists the union of history and run, sorted", () => {
    expect(componentNames(h, run)).toEqual(["b", "m", "r", "z"]);
  });

  it("defaults to the first component of the latest entry", () => {
    expect(defaultComponent(h, run)).toBe("m");
  });

  it("skips a latest entry that names no component", () => {
    const h2 = read(entry("2026-09-01T09:00:00Z", "a", { components: { b: { tests: { total: 1, failed: 0, skipped: 0 } } } }), entry("2026-09-02T09:00:00Z", "c"));
    expect(defaultComponent(h2)).toBe("b");
  });

  it("falls back to the run's first component when the ledger is empty", () => {
    expect(defaultComponent(read(), { tree: "t", components: { y: { covered: 0, total: 0 }, x: { covered: 0, total: 0 } } })).toBe("x");
  });

  it("lists a component that has test counts and no coverage", () => {
    const counts = { total: 1, failed: 1, skipped: 0 };
    const r: Measurements = { tree: "t", components: { api: { covered: 1, total: 2 } }, tests: { api: counts, cli: counts } };
    expect(componentNames(read(), r)).toEqual(["api", "cli"]);
  });

  it("defaults to a run component that has test counts and no coverage", () => {
    const r: Measurements = { tree: "t", components: {}, tests: { cli: { total: 1, failed: 1, skipped: 0 } } };
    expect(defaultComponent(read(), r)).toBe("cli");
  });

  it("is undefined when nothing names a component", () => {
    expect(defaultComponent(read())).toBeUndefined();
  });
});

describe("componentTrend", () => {
  it("reads one component's metric and null where it did not measure it", () => {
    const h = read(
      entry("2026-09-01T09:00:00Z", "a", { components: { a: { coverage: { covered: 0, total: 4 } }, b: { coverage: { covered: 9, total: 9 } } } }),
      entry("2026-09-02T09:00:00Z", "b", { components: { b: { coverage: { covered: 9, total: 9 } } } }),
    );
    expect(componentTrend(h, "a", componentCovered).points.map((p) => p.value)).toEqual([0, null]);
    expect(componentTrend(h, "a", componentCrapAbove).points.map((p) => p.value)).toEqual([null, null]);
  });

  it("reads a component named like an inherited member as absent", () => {
    const h = read(entry("2026-09-01T09:00:00Z", "a", { components: { a: { crap: { above: 2, worst: 1 } } } }));
    expect(componentTrend(h, "constructor", componentCrapAbove).points[0]?.value).toBeNull();
  });
});

describe("mutationView", () => {
  it("gives a bar to each entry that recorded mutation, at its trend ordinal", () => {
    const h = read(
      entry("2026-09-01T09:00:00Z", "a", { components: { a: { mutation: mut } } }),
      entry("2026-09-02T09:00:00Z", "b", { components: { a: { coverage: { covered: 1, total: 2 } } } }),
      entry("2026-09-03T09:00:00Z", "c", { components: { a: { mutation: { ...mut, survived: 0 } } } }),
    );
    const v = mutationView(h, "a");
    expect(v.state).toBe("recorded");
    expect(v.bars.map((b) => [b.x, b.commit, b.counts.survived])).toEqual([[0, "a", 2], [2, "c", 0]]);
  });

  it("is none, with no bars, when no entry recorded mutation", () => {
    const h = read(entry("2026-09-01T09:00:00Z", "a", { components: { a: { coverage: { covered: 1, total: 2 } } } }));
    expect(mutationView(h, "a")).toEqual({ state: "none", bars: [] });
    expect(mutationView(read(), "a")).toEqual({ state: "none", bars: [] });
  });

  it("keeps an all-zero recorded run as a bar", () => {
    const zero = { killed: 0, timed_out: 0, out_of_memory: 0, survived: 0, unviable: 0, acknowledged: 0 };
    const h = read(entry("2026-09-01T09:00:00Z", "a", { components: { a: { mutation: zero } } }));
    expect(mutationView(h, "a").bars).toHaveLength(1);
  });
});

describe("crapView", () => {
  const crap = { above: 2, worst: 31.5 };

  it("lists a measured component's functions, highest score first", () => {
    const run: Measurements = { tree: "t", components: { a: { covered: 1, total: 2, crap, crap_functions: [fn("low", 20), fn("high", 31.5)] } } };
    const v = crapView(run, "a", undefined);
    expect(v.state === "measured" && v.functions.map((f) => f.name)).toEqual(["high", "low"]);
  });

  it("is clean when the run scored the component and none is above the gate", () => {
    const run: Measurements = { tree: "t", components: { a: { covered: 1, total: 2, crap: { above: 0, worst: 4 } } } };
    expect(crapView(run, "a", undefined)).toEqual({ state: "clean", above: 0, worst: 4 });
  });

  it("is carried with the recorded count, listing no functions", () => {
    const run: Measurements = { tree: "t", components: { a: { covered: 1, total: 2, carried: true, crap_functions: [fn("x", 40)] } } };
    const base = entry("2026-09-01T09:00:00Z", "a", { components: { a: { crap: { above: 7, worst: 50 } } } });
    expect(crapView(run, "a", base)).toEqual({ state: "carried", recorded: 7 });
  });

  it("is carried with no count when neither the run nor the base holds one", () => {
    const run: Measurements = { tree: "t", components: { a: { covered: 1, total: 2, carried: true } } };
    expect(crapView(run, "a", undefined)).toEqual({ state: "carried", recorded: undefined });
  });

  it("is unmeasured when the run has no CRAP figure or no such component", () => {
    const run: Measurements = { tree: "t", components: { a: { covered: 1, total: 2 } } };
    expect(crapView(run, "a", undefined)).toEqual({ state: "unmeasured" });
    expect(crapView(run, "b", undefined)).toEqual({ state: "unmeasured" });
    expect(crapView(undefined, "a", undefined)).toEqual({ state: "unmeasured" });
  });
});
