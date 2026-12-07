import type { Counts, Lines } from "../generated/types.ts";
import type { History } from "./index.ts";

// Point is one entry's measurements in the series.
export interface Point {
  at: string;
  commit: string;
  // components holds every component the entry measured something for, and is
  // absent when it measured nothing for any.
  components?: { [name: string]: PointComponent };
  // root_findings is the entry's root-scoped finding counts, by gate.
  root_findings?: { [gate: string]: number };
}

// PointComponent is one component's metrics at one point.
//
// Each metric is absent when the entry did not measure it, never zero: a zero
// is a measurement. A mutation run's elapsed time and a gap's width are not
// here, because the wire omits them at zero and a reader cannot tell a zero
// from an absence. CRAP's worst score is not here because it is a float.
export interface PointComponent {
  coverage?: Lines;
  crap_above?: number;
  tests?: Counts;
  mutation?: MutationCounts;
  // findings is each scanner gate's count; a gate that did not run is not a
  // key.
  findings?: { [gate: string]: number };
}

// MutationCounts is a mutation run's six outcomes.
export interface MutationCounts {
  killed: number;
  timed_out: number;
  out_of_memory: number;
  survived: number;
  unviable: number;
  acknowledged: number;
}

// series is one point per entry, in order. A gap measured nothing, so it is not
// a point; breaks is where a reader finds it.
export function series(h: History): Point[] {
  const out: Point[] = [];
  for (const { record, at } of h.records) {
    if (record.kind !== "entry") {
      continue;
    }
    const p: Point = { at: at.text, commit: record.commit };
    if (record.root_findings && Object.keys(record.root_findings).length > 0) {
      p.root_findings = { ...record.root_findings };
    }
    const components = new Map<string, PointComponent>();
    for (const [name, c] of Object.entries(record.components ?? {})) {
      const pc: PointComponent = {};
      if (c.coverage) {
        pc.coverage = { covered: c.coverage.covered, total: c.coverage.total };
      }
      if (c.crap) {
        pc.crap_above = c.crap.above;
      }
      if (c.tests) {
        pc.tests = { total: c.tests.total, failed: c.tests.failed, skipped: c.tests.skipped };
      }
      if (c.mutation) {
        const m = c.mutation;
        pc.mutation = {
          killed: m.killed,
          timed_out: m.timed_out,
          out_of_memory: m.out_of_memory,
          survived: m.survived,
          unviable: m.unviable,
          acknowledged: m.acknowledged,
        };
      }
      if (c.findings && Object.keys(c.findings).length > 0) {
        pc.findings = { ...c.findings };
      }
      if (Object.keys(pc).length === 0) {
        continue;
      }
      components.set(name, pc);
    }
    if (components.size > 0) {
      // fromEntries defines own properties, so "__proto__" survives as a key.
      p.components = Object.fromEntries(components);
    }
    out.push(p);
  }
  return out;
}
