import type { CRAPFunction, Measurements, Record as LedgerRecord } from "../generated/types.ts";
import type { History } from "./index.ts";
import { type MutationCounts, type PointComponent, series } from "./series.ts";
import { type Select, type Trend, trend } from "./trend.ts";

// runComponents is every component a run's measurements name: one with a
// coverage entry or one with test counts. A component whose suite failed has
// counts and no coverage.
function runComponents(run?: Measurements): string[] {
  return [...new Set([...Object.keys(run?.components ?? {}), ...Object.keys(run?.tests ?? {})])];
}

// componentNames is every component a history's entries or a run's measurements
// name, sorted. An entry names a component it measured something for.
export function componentNames(h: History, run?: Measurements): string[] {
  const names = new Set<string>(runComponents(run));
  for (const { record } of h.records) {
    if (record.kind === "entry") {
      for (const name of Object.keys(record.components ?? {})) {
        names.add(name);
      }
    }
  }
  return [...names].sort();
}

// defaultComponent is the component a Components tab opens on: the first, by
// name, of the history's latest entry, or of the run's measurements when the
// history holds no entry that names one. It is undefined when neither names any.
export function defaultComponent(h: History, run?: Measurements): string | undefined {
  for (let i = h.records.length - 1; i >= 0; i--) {
    const record = h.records[i]?.record;
    if (record?.kind === "entry") {
      const first = Object.keys(record.components ?? {}).sort()[0];
      if (first !== undefined) {
        return first;
      }
    }
  }
  return runComponents(run).sort()[0];
}

// componentTrend lays out one metric of one component, one point per entry.
// An entry that did not measure the metric for the component is null, never
// zero. select reads a component's own metrics; trend's selectors read a sum
// over components, so a per-component chart cannot reuse them.
export function componentTrend(h: History, name: string, select: (c: PointComponent) => number | null): Trend {
  const of: Select = (p) => {
    const c = Object.hasOwn(p.components ?? {}, name) ? p.components?.[name] : undefined;
    return c === undefined ? null : select(c);
  };
  return trend(h, of);
}

export const componentCovered = (c: PointComponent): number | null => c.coverage?.covered ?? null;
export const componentTotal = (c: PointComponent): number | null => c.coverage?.total ?? null;
export const componentCrapAbove = (c: PointComponent): number | null => c.crap_above ?? null;

// MutationBar is one recorded run's outcomes for one component. x is the
// entry's ordinal, the same x a trend of the same history gives that entry.
export interface MutationBar {
  x: number;
  commit: string;
  date: string;
  counts: MutationCounts;
}

// MutationView is a component's mutation outcomes across a history.
//
// state is "none" when no entry recorded a mutation figure for the component:
// it was never mutated, or mutation is off for it. Entries that recorded none
// have no bar, because an absent figure is not a run with every count zero.
export interface MutationView {
  state: "recorded" | "none";
  bars: MutationBar[];
}

export function mutationView(h: History, name: string): MutationView {
  const bars: MutationBar[] = [];
  series(h).forEach((p, x) => {
    const counts = Object.hasOwn(p.components ?? {}, name) ? p.components?.[name]?.mutation : undefined;
    if (counts !== undefined) {
      bars.push({ x, commit: p.commit, date: p.at, counts });
    }
  });
  return { state: bars.length > 0 ? "recorded" : "none", bars };
}

// CrapView is what a run says about one component's functions over the CRAP gate.
//
// "measured" carries the functions above the gate, highest score first.
// "clean" is a run that scored the component and found none above it.
// "carried" is a run that did not measure the component and reused the base's
// figure: recorded is that figure's count, and no function list exists.
// "unmeasured" is a run with no CRAP figure for the component at all.
export type CrapView =
  | { state: "measured"; above: number; worst: number; functions: CRAPFunction[] }
  | { state: "clean"; above: number; worst: number }
  | { state: "carried"; recorded: number | undefined }
  | { state: "unmeasured" };

// crapView reads the run's functions for name. A carried component is checked
// first: its figure is the base's, so a list on it would show functions this
// run never scored.
export function crapView(run: Measurements | undefined, name: string, base: LedgerRecord | undefined): CrapView {
  const m = Object.hasOwn(run?.components ?? {}, name) ? run?.components?.[name] : undefined;
  if (m === undefined) {
    return { state: "unmeasured" };
  }
  if (m.carried) {
    const b = Object.hasOwn(base?.components ?? {}, name) ? base?.components?.[name]?.crap : undefined;
    return { state: "carried", recorded: m.crap?.above ?? b?.above };
  }
  if (m.crap === undefined) {
    return { state: "unmeasured" };
  }
  const functions = [...(m.crap_functions ?? [])].sort((a, b) => b.score - a.score);
  if (functions.length === 0) {
    return { state: "clean", above: m.crap.above, worst: m.crap.worst };
  }
  return { state: "measured", above: m.crap.above, worst: m.crap.worst, functions };
}
