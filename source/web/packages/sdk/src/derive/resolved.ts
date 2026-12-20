import type { FindingEvent } from "../generated/types.ts";
import type { Ledger } from "../source/types.ts";

// Transition is one finding event's place in the history: the commit of the
// entry that carried it and that entry's instant.
export interface Transition {
  commit: string;
  at: string;
}

// FindingHistory is one fingerprint in one bucket, as the finding events
// inside the window tell it. Events carry no message, line or severity, so
// neither does this. path, pathCommit and rule are the latest appearance's: a
// resolution carries neither a path nor a rule.
export interface FindingHistory {
  fingerprint: string;
  gate: string;
  // component is absent for a root-scoped finding.
  component?: string;
  // path is absent when no appearance inside the window supplied it.
  path?: string;
  // pathCommit is the commit of the appearance that supplied path.
  pathCommit?: string;
  rule?: string;
  // open is whether the latest event inside the window is an appearance.
  open: boolean;
  appearances: Transition[];
  resolutions: Transition[];
  // openFor is how many entries, the appearing one included, the finding has
  // been open across. It is set only when open is true, and so only when the
  // appearance that opened it lies inside the window: a finding opened before
  // the window starts has no event here to count from.
  openFor?: number;
}

// ResolvedFinding is a fingerprint the window leaves resolved, with the entry
// that resolved it last.
export interface ResolvedFinding extends FindingHistory {
  resolvedIn: Transition;
}

// HistoryWindow is the part of the ledger the events were replayed over:
// where it starts and how many older records were left out of it. start is
// absent when the window holds no record.
export interface HistoryWindow {
  start?: string;
  truncated: boolean;
  dropped: number;
  // skipped is how many unreadable lines the ledger held; any resolution or
  // reappearance they carried is missing from the replay.
  skipped: number;
}

// ResolvedList is the window's resolved findings, newest resolution first, and
// every fingerprint the window holds an event for, sorted by gate, component
// and fingerprint.
export interface ResolvedList {
  window: HistoryWindow;
  resolved: ResolvedFinding[];
  findings: FindingHistory[];
}

// resolvedFindings replays the finding events of ledger's records, already in
// order, per gate-and-component bucket. A fingerprint whose latest event is a
// resolution is listed as resolved, including one whose appearance lies
// before the window. One that resolved and then appeared again is open, and
// keeps its earlier resolutions in its history. A ledger with no recorded
// window holds its whole history, so nothing was dropped from it.
export function resolvedFindings(ledger: Ledger): ResolvedList {
  const window: HistoryWindow = ledger.window
    ? { truncated: ledger.window.truncated, dropped: ledger.window.dropped, skipped: ledger.skipped }
    : { truncated: false, dropped: 0, skipped: ledger.skipped };
  const start = ledger.window ? ledger.window.start : ledger.records[0]?.at.text;
  if (start !== undefined) {
    window.start = start;
  }

  const byKey = new Map<string, { h: FindingHistory; openedAt: number; resolvedAt: number }>();
  let entries = 0;
  for (const { record, at } of ledger.records) {
    if (record.kind !== "entry") {
      continue;
    }
    entries++;
    const t: Transition = { commit: record.commit, at: at.text };
    for (const ev of record.finding_events ?? []) {
      // A transition other than the two replayed would leave a bucket with no
      // resolution to name, so it is ignored before any bucket exists.
      if (ev.transition !== "appeared" && ev.transition !== "resolved") {
        continue;
      }
      // Neither a gate nor a component name holds a NUL, so distinct buckets
      // never share a key.
      const key = `${ev.gate}\u0000${ev.component ?? ""}\u0000${ev.fingerprint}`;
      let found = byKey.get(key);
      if (found === undefined) {
        found = { h: { fingerprint: ev.fingerprint, gate: ev.gate, open: false, appearances: [], resolutions: [] }, openedAt: 0, resolvedAt: 0 };
        byKey.set(key, found);
      }
      describe(found.h, ev, t);
      if (ev.transition === "appeared") {
        found.h.open = true;
        found.h.appearances.push(t);
        found.openedAt = entries;
      } else if (ev.transition === "resolved") {
        found.h.open = false;
        found.h.resolutions.push(t);
        found.resolvedAt = entries;
      }
    }
  }

  const findings: FindingHistory[] = [];
  const resolved: { r: ResolvedFinding; at: number }[] = [];
  for (const { h, openedAt, resolvedAt } of byKey.values()) {
    if (h.open) {
      h.openFor = entries - openedAt + 1;
    } else {
      resolved.push({ r: { ...h, resolvedIn: h.resolutions[h.resolutions.length - 1] as Transition }, at: resolvedAt });
    }
    findings.push(h);
  }
  findings.sort(byBucket);
  resolved.sort((a, b) => b.at - a.at || byBucket(a.r, b.r));
  return { window, resolved: resolved.map((x) => x.r), findings };
}

// findingHistory is every bucket's history of fingerprint inside the window,
// empty when the window holds no event for it.
export function findingHistory(list: ResolvedList, fingerprint: string): FindingHistory[] {
  return list.findings.filter((h) => h.fingerprint === fingerprint);
}

function describe(h: FindingHistory, ev: FindingEvent, t: Transition): void {
  if (ev.component) {
    h.component = ev.component;
  }
  if (ev.transition !== "appeared") {
    return;
  }
  h.path = ev.path;
  h.pathCommit = t.commit;
  if (ev.rule) {
    h.rule = ev.rule;
  } else {
    delete h.rule;
  }
}

function byBucket(a: FindingHistory, b: FindingHistory): number {
  return compare(a.gate, b.gate) || compare(a.component ?? "", b.component ?? "") || compare(a.fingerprint, b.fingerprint);
}

function compare(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}
