import type { FindingEvent } from "../generated/types.ts";
import type { History, Recorded } from "./index.ts";

// OpenClaim is one fingerprint open at the end of the history, with what the
// event that opened it said about where it is.
export interface OpenClaim {
  gate: string;
  // component is absent for a root-scoped finding.
  component?: string;
  fingerprint: string;
  path: string;
  rule?: string;
}

// bucketKey joins a gate and a component into one key. Neither a gate nor a
// component name holds a NUL, so two distinct buckets never share a key.
function bucketKey(gate: string, component: string): string {
  return `${gate}\u0000${component}`;
}

// replay applies the finding events of records, already in order, and answers
// the fingerprints still open in each bucket, keyed by gate and component, each
// with the event that opened it. A bucket whose every fingerprint has resolved
// is absent.
export function replay(records: readonly Recorded[]): Map<string, Map<string, FindingEvent>> {
  const open = new Map<string, Map<string, FindingEvent>>();
  for (const { record } of records) {
    if (record.kind !== "entry") {
      continue;
    }
    for (const ev of record.finding_events ?? []) {
      const key = bucketKey(ev.gate, ev.component ?? "");
      if (ev.transition === "appeared") {
        let fps = open.get(key);
        if (fps === undefined) {
          fps = new Map();
          open.set(key, fps);
        }
        fps.set(ev.fingerprint, ev);
      } else if (ev.transition === "resolved") {
        const fps = open.get(key);
        fps?.delete(ev.fingerprint);
        if (fps !== undefined && fps.size === 0) {
          open.delete(key);
        }
      }
    }
  }
  return open;
}

// openFindings is every fingerprint the history's finding events leave open,
// replayed in order, sorted by gate, component and fingerprint.
export function openFindings(h: History): OpenClaim[] {
  const out: OpenClaim[] = [];
  for (const fps of replay(h.records).values()) {
    for (const [fingerprint, ev] of fps) {
      const claim: OpenClaim = { gate: ev.gate, fingerprint, path: ev.path };
      if (ev.component) {
        claim.component = ev.component;
      }
      if (ev.rule) {
        claim.rule = ev.rule;
      }
      out.push(claim);
    }
  }
  out.sort(
    (a, b) =>
      compare(a.gate, b.gate) || compare(a.component ?? "", b.component ?? "") || compare(a.fingerprint, b.fingerprint),
  );
  return out;
}

function compare(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}
