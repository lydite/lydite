import type { Counts, Lines, Measurements, Record as LedgerRecord } from "../generated/types.ts";

// Side is one side of a comparison: whether it was measured, and its counts.
// The counts are zero when present is false, and mean nothing then — a reader
// asks present before it reads a count, so an unmeasured side never reads as a
// measured zero.
export interface Side<T> {
  present: boolean;
  counts: T;
}

// Pair is a recorded base beside a run.
export interface Pair<T> {
  base: Side<T>;
  run: Side<T>;
}

// CRAPCount is how many functions sit above the CRAP threshold.
export interface CRAPCount {
  above: number;
}

// Comparison is one component's run measured against a recorded base.
export interface Comparison {
  coverage: Pair<Lines>;
  crap: Pair<CRAPCount>;
  tests: Pair<Counts>;
}

function absent<T>(counts: T): Side<T> {
  return { present: false, counts };
}

function emptyComparison(): Comparison {
  return {
    coverage: { base: absent({ covered: 0, total: 0 }), run: absent({ covered: 0, total: 0 }) },
    crap: { base: absent({ above: 0 }), run: absent({ above: 0 }) },
    tests: {
      base: absent({ total: 0, failed: 0, skipped: 0 }),
      run: absent({ total: 0, failed: 0, skipped: 0 }),
    },
  };
}

// againstBase compares a run's measurements with a recorded entry, for every
// component either names.
//
// The run's side is what a recording of it would hold: coverage is the
// unanchored count when the run anchored a dip, and present only when the
// report counted a line; CRAP is present when the run scored the component;
// tests when its suite reported counts.
export function againstBase(run: Measurements, base: LedgerRecord): { [component: string]: Comparison } {
  // A Map keeps a component named "constructor" or "__proto__" an ordinary key:
  // a plain object's lookup would answer an inherited member for the first and
  // its assignment would replace the prototype for the second.
  const out = new Map<string, Comparison>();
  const at = (name: string): Comparison => {
    const existing = out.get(name);
    if (existing !== undefined) {
      return existing;
    }
    const c = emptyComparison();
    out.set(name, c);
    return c;
  };
  for (const [name, m] of Object.entries(run.components ?? {})) {
    const c = at(name);
    const lines = m.unanchored ?? { covered: m.covered, total: m.total };
    if (lines.total > 0) {
      c.coverage.run = { present: true, counts: { covered: lines.covered, total: lines.total } };
    }
    if (m.crap) {
      c.crap.run = { present: true, counts: { above: m.crap.above } };
    }
  }
  for (const [name, t] of Object.entries(run.tests ?? {})) {
    at(name).tests.run = { present: true, counts: { total: t.total, failed: t.failed, skipped: t.skipped } };
  }
  for (const [name, b] of Object.entries(base.components ?? {})) {
    const c = at(name);
    if (b.coverage) {
      c.coverage.base = { present: true, counts: { covered: b.coverage.covered, total: b.coverage.total } };
    }
    if (b.crap) {
      c.crap.base = { present: true, counts: { above: b.crap.above } };
    }
    if (b.tests) {
      c.tests.base = { present: true, counts: { total: b.tests.total, failed: b.tests.failed, skipped: b.tests.skipped } };
    }
  }
  // fromEntries defines own properties, so "__proto__" survives as a key.
  return Object.fromEntries(out);
}
