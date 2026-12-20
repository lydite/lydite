import { breaks } from "./breaks.ts";
import type { History, Recorded } from "./index.ts";
import { gapLabel, key } from "./trend.ts";

// FeedEntry is one thing worth listing about the history. The commit is the
// full SHA; rendering decides whether and how to link it.
export interface FeedEntry {
  kind: "findings" | "gap" | "break";
  commit: string;
  date: string;
  // appeared and resolved count the entry's finding events; set for "findings".
  appeared?: number;
  resolved?: number;
  // label says how wide a gap or a break is; set for "gap" and "break".
  label?: string;
  // reason is a gap record's own explanation, absent when none was recorded.
  reason?: string;
}

// feed is the history's notable records, in order: an entry that moved
// findings, a gap record, and an entry whose parent no record accounts for. A
// quiet record, with none of these, is not listed.
export function feed(h: History): FeedEntry[] {
  const unrecorded = new Set(breaks(h).filter((b) => b.mismatch && !b.recorded).map((b) => key(b.at, b.commit)));
  return h.records.flatMap((rec) => entriesOf(rec, unrecorded));
}

function entriesOf(rec: Recorded, unrecorded: ReadonlySet<string>): FeedEntry[] {
  const { record, at } = rec;
  const base = { commit: record.commit, date: at.text };
  if (record.kind === "gap") {
    return [{ ...base, kind: "gap", label: gapLabel(record.gap?.missing), ...(record.gap?.reason ? { reason: record.gap.reason } : {}) }];
  }
  const out: FeedEntry[] = [];
  if (unrecorded.has(key(at.text, record.commit))) {
    out.push({ ...base, kind: "break", label: "history break" });
  }
  const events = record.finding_events ?? [];
  if (events.length > 0) {
    const appeared = events.filter((e) => e.transition === "appeared").length;
    out.push({ ...base, kind: "findings", appeared, resolved: events.length - appeared });
  }
  return out;
}
