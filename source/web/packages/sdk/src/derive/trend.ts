import type { Record as LedgerRecord } from "../generated/types.ts";
import { breaks } from "./breaks.ts";
import type { History, Recorded } from "./index.ts";
import { type Point, series } from "./series.ts";

// TrendPoint is one entry on a chart: its ordinal position, the metric's value
// there and which commit, instant and ruleset it was measured at.
export interface TrendPoint {
  x: number;
  // value is null where the entry did not measure the metric. An absent
  // measurement is never zero: a zero is a measurement.
  value: number | null;
  commit: string;
  date: string;
  // ruleset is the entry's ruleset hash, absent when it recorded none.
  ruleset?: string;
}

// TrendSlot is a shaded stretch between two points where records are missing.
export interface TrendSlot {
  start: number;
  end: number;
  label: string;
}

// TrendMarker is a vertical mark at one point where the ruleset changed.
export interface TrendMarker {
  x: number;
  label: string;
}

export interface Trend {
  points: TrendPoint[];
  slots: TrendSlot[];
  markers: TrendMarker[];
}

// Select reads one metric off a point, null where the point did not measure it.
export type Select = (p: Point) => number | null;

export const unknownWidth = "width unknown";

// trend lays h's entries out as one chart series for select's metric.
//
// A gap record, and an entry whose parent is not the previous entry's commit,
// are each a slot ending at the entry after the break. The first record of the
// window is never a mismatch, as breaks defines it. A gap's width is its
// `missing` count; the wire omits zero, so an absent count reads as unknown.
export function trend(h: History, select: Select): Trend {
  const entries = h.records.filter(({ record }) => record.kind === "entry");
  const points = series(h).map((p, x) => ({
    x,
    value: select(p),
    commit: p.commit,
    date: p.at,
    ...rulesetOf(entries[x]?.record),
  }));
  return { points, slots: slots(h), markers: markers(points) };
}

function rulesetOf(record: LedgerRecord | undefined): { ruleset?: string } {
  const hash = record?.ruleset?.hash;
  return hash ? { ruleset: hash } : {};
}

function slots(h: History): TrendSlot[] {
  const mismatched = new Set(breaks(h).filter((b) => b.mismatch && !b.recorded).map((b) => key(b.at, b.commit)));
  const out: TrendSlot[] = [];
  let entries = 0;
  for (const rec of h.records) {
    const label = slotLabel(rec, mismatched);
    if (label !== undefined) {
      out.push({ start: Math.max(entries - 1, 0), end: entries, label });
    }
    entries += rec.record.kind === "entry" ? 1 : 0;
  }
  return out;
}

function slotLabel({ record, at }: Recorded, mismatched: ReadonlySet<string>): string | undefined {
  if (record.kind === "gap") {
    return gapLabel(record.gap?.missing);
  }
  return mismatched.has(key(at.text, record.commit)) ? unknownWidth : undefined;
}

export function gapLabel(missing: number | undefined): string {
  return missing ? `${missing} commits missing` : unknownWidth;
}

export function key(at: string, commit: string): string {
  return `${at}\n${commit}`;
}

// markers is a mark at each point whose ruleset differs from the previous
// point's. A point with no ruleset on either side is no change.
function markers(points: readonly TrendPoint[]): TrendMarker[] {
  const out: TrendMarker[] = [];
  points.forEach((p, i) => {
    const before = points[i - 1]?.ruleset;
    if (before !== undefined && p.ruleset !== undefined && before !== p.ruleset) {
      out.push({ x: p.x, label: "ruleset changed" });
    }
  });
  return out;
}

// sumOver adds one integer per component, or is null when no component has it.
function sumOver(p: Point, read: (c: NonNullable<Point["components"]>[string]) => number | undefined): number | null {
  let total: number | null = null;
  for (const c of Object.values(p.components ?? {})) {
    const v = read(c);
    if (v !== undefined) {
      total = (total ?? 0) + v;
    }
  }
  return total;
}

// The selectors below return integers. A ratio's float text is computed by the
// renderer from a pair of them: coverage is coveredLines over totalLines, a
// mutation kill rate is killedMutants over scoredMutants.
export const coveredLines: Select = (p) => sumOver(p, (c) => c.coverage?.covered);
export const totalLines: Select = (p) => sumOver(p, (c) => c.coverage?.total);
export const testsPassed: Select = (p) => sumOver(p, (c) => (c.tests ? c.tests.total - c.tests.failed - c.tests.skipped : undefined));
export const testsFailed: Select = (p) => sumOver(p, (c) => c.tests?.failed);
export const crapAbove: Select = (p) => sumOver(p, (c) => c.crap_above);
export const killedMutants: Select = (p) =>
  sumOver(p, (c) => (c.mutation ? c.mutation.killed + c.mutation.timed_out + c.mutation.out_of_memory : undefined));
export const scoredMutants: Select = (p) =>
  sumOver(p, (c) => (c.mutation ? c.mutation.killed + c.mutation.timed_out + c.mutation.out_of_memory + c.mutation.survived : undefined));

// openFindings is the count a gate reported across the root and every
// component, null when no scope ran the gate.
export function openFindingsOf(gate: string): Select {
  return (p) => {
    const root = p.root_findings?.[gate];
    const parts = sumOver(p, (c) => c.findings?.[gate]);
    return root === undefined ? parts : (parts ?? 0) + root;
  };
}
