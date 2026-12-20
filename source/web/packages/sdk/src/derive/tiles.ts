import type { ComparisonState, Inline, Record as LedgerRecord } from "../generated/types.ts";
import { againstBase, type Comparison, type Pair } from "./base.ts";

// Tile is one headline figure: this run's value, the base's, and how far the
// run moved from it. Every field is an integer or null. A side that was not
// measured is null, never zero, and change is present only when both sides are.
// A ratio's float text is computed by the renderer from a pair of tiles.
export interface Tile {
  run: number | null;
  base: number | null;
  change: number | null;
}

// Tiles is the overview's headline figures.
//
// source says whose values the tiles hold: "run" when the report carries a run,
// "base" when it carries none and the tiles show the base's latest record.
// comparison is the report's own state for the base. Anything but "recorded"
// leaves a run's tiles with no base value and no change. findingsComplete is
// false when a scanner in the run's scan crashed: findings.run is then a floor,
// not a count, and findings.change is null.
export interface Tiles {
  source: "run" | "base";
  comparison: ComparisonState;
  coveredLines: Tile;
  totalLines: Tile;
  testsPassed: Tile;
  testsFailed: Tile;
  crapAbove: Tile;
  findings: Tile;
  findingsComplete: boolean;
}

type Side = "run" | "base";

// sumOf adds one integer per component's side, or is null when no component
// measured it.
function sumOf<T>(cs: readonly Comparison[], pick: (c: Comparison) => Pair<T>, side: Side, read: (t: T) => number): number | null {
  let total: number | null = null;
  for (const c of cs) {
    const s = pick(c)[side];
    if (s.present) {
      total = (total ?? 0) + read(s.counts);
    }
  }
  return total;
}

function tile(run: number | null, base: number | null): Tile {
  return { run, base, change: run !== null && base !== null ? run - base : null };
}

// runFindings is the count of findings the run's scan document reported, null
// when the run has none or the scan ran nothing. The base counts scanner-gate
// findings only, and other commands' documents can carry findings of their own,
// so only scan is comparable. complete is false when a scanner crashed: the count
// is then a floor, and a change against the base would read as an improvement.
function runFindings(inline: Inline): { count: number | null; complete: boolean } {
  const scan = inline.run?.documents?.find((d) => d.command === "scan");
  if (scan === undefined || scan.rows?.some((r) => r.status === "unmeasured" && r.label === "scan")) {
    return { count: null, complete: true };
  }
  return { count: scan.findings?.length ?? 0, complete: (scan.crashed ?? []).length === 0 };
}

// baseFindings is the count a base record holds across the root and every
// component, null when it holds none.
function baseFindings(base: LedgerRecord | undefined): number | null {
  if (base === undefined) {
    return null;
  }
  const counts = [
    ...Object.values(base.root_findings ?? {}),
    ...Object.values(base.components ?? {}).flatMap((c) => Object.values(c.findings ?? {})),
  ];
  return counts.length === 0 ? null : counts.reduce((a, b) => a + b, 0);
}

// tiles reads the overview's figures off a report's inline data and the base's
// latest record.
export function tiles(inline: Inline, base: LedgerRecord | undefined): Tiles {
  const source: Side = inline.run === undefined ? "base" : "run";
  const comparison = inline.comparison?.state ?? "no-record";
  const useBase = source === "base" || comparison === "recorded";
  const cs = Object.values(againstBase(inline.run?.measurements ?? { tree: "" }, base ?? { kind: "entry", at: "", commit: "", branch: "" }));
  const pair = <T>(pick: (c: Comparison) => Pair<T>, read: (t: T) => number): Tile =>
    tile(sumOf(cs, pick, "run", read), useBase ? sumOf(cs, pick, "base", read) : null);
  const found = runFindings(inline);
  const findings = tile(found.count, useBase ? baseFindings(base) : null);
  return {
    source,
    comparison,
    coveredLines: pair((c) => c.coverage, (l) => l.covered),
    totalLines: pair((c) => c.coverage, (l) => l.total),
    testsPassed: pair((c) => c.tests, (t) => t.total - t.failed - t.skipped),
    testsFailed: pair((c) => c.tests, (t) => t.failed),
    crapAbove: pair((c) => c.crap, (k) => k.above),
    findings: found.complete ? findings : { ...findings, change: null },
    findingsComplete: found.complete,
  };
}
