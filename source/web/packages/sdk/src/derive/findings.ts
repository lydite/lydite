import { rate, type Severity } from "../findings/severity.ts";
import type { Crash, Finding, FindingEvent, OpenDocument, OpenFinding } from "../generated/types.ts";
import type { Run } from "../source/types.ts";
import type { History, Recorded } from "./index.ts";
import { sha256Hex } from "./sha256.ts";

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

// fingerprintVersion prefixes every fingerprint, as the Go derivation's Version does.
const fingerprintVersion = "v1";

// fingerprintOf derives a run finding's identity exactly as Go's
// contract.Finding.Fingerprint does: SHA-256 over the gate, component, path,
// site and ordinal, each followed by a NUL, cut to 16 hex digits. A run
// document carries the ingredients and not the fingerprint, so a reader that
// matches a run against the open snapshot derives it.
export async function fingerprintOf(f: Finding): Promise<string> {
  const text = [f.gate, f.component ?? "", f.path, f.site, String(f.ordinal)].map((part) => `${part}\0`).join("");
  return `${fingerprintVersion}:${sha256Hex(text).slice(0, 16)}`;
}

// FirstSeen says whether a finding is one this change introduced (`new`), one
// the base branch already has open (`open`), or one whose standing on base
// cannot be told because base's open findings at the change's merge base were
// not read (`unknown`).
export type FirstSeen = "new" | "open" | "unknown";

// FindingRow is one finding of the findings view. Only what a run document or
// the open snapshot both say can be relied on; line, message, fix and detail
// are absent where the snapshot is the only source.
export interface FindingRow {
  fingerprint: string;
  gate: string;
  // component is absent for a root-scoped finding.
  component?: string;
  path: string;
  rule?: string;
  severity: Severity | "unrated";
  // word is the tool's own severity word, when it gave one.
  word?: string;
  firstSeen: FirstSeen;
  line?: number;
  message?: string;
  fix?: string;
  detail?: string[];
}

// FindingsView is the findings the Findings tab lists.
export interface FindingsView {
  // source is `run` when the rows are the run's findings, and `snapshot` when
  // the report holds no run and the base's open findings are listed instead.
  source: "run" | "snapshot";
  // incomplete is true when the snapshot is one part of several: its findings
  // are not merged, so a row marked `new` may be open on base in another part.
  incomplete: boolean;
  findings: FindingRow[];
  counts: SeverityCounts;
  // crashed is every scanner the run's documents report as crashed. A crashed
  // scanner's findings are not a complete answer; a snapshot view has none.
  crashed: Crash[];
  // firstSeenFrom is what the rows' first-seen was told from: the base's open
  // snapshot, the base's ledger replayed to the merge base, or nothing, when
  // every row is `unknown`.
  firstSeenFrom: OpenBase["from"] | "none";
}

// OpenBase is what the base branch has open at the commit a change is compared
// against.
export interface OpenBase {
  // snapshot is the base's open-findings snapshot, listed when the report holds no run.
  snapshot: OpenDocument;
  // open is every fingerprint open on base at the compared commit.
  open: ReadonlySet<string>;
  // from is `snapshot` when open is the snapshot's own findings, and `history`
  // when it is the base's ledger replayed up to the compared commit.
  from: "snapshot" | "history";
}

// snapshotBase is the base as its open snapshot records it.
export function snapshotBase(snapshot: OpenDocument): OpenBase {
  return { snapshot, open: new Set((snapshot.findings ?? []).map((f) => f.fingerprint)), from: "snapshot" };
}

// SeverityCounts is how many findings sit at each severity.
export type SeverityCounts = Record<Severity | "unrated", number>;

// countBySeverity counts rows at each level of lydite's severity scale.
export function countBySeverity(rows: readonly FindingRow[]): SeverityCounts {
  const counts: SeverityCounts = { critical: 0, high: 0, medium: 0, low: 0, info: 0, unrated: 0 };
  for (const row of rows) {
    counts[row.severity]++;
  }
  return counts;
}

function row(
  f: Finding | OpenFinding,
  fingerprint: string,
  firstSeen: FirstSeen,
): FindingRow {
  const { severity, word } = rate(f.gate, f.severity);
  const out: FindingRow = { fingerprint, gate: f.gate, path: f.path ?? "", severity, firstSeen };
  if (f.component) {
    out.component = f.component;
  }
  if (f.rule) {
    out.rule = f.rule;
  }
  if (word !== undefined) {
    out.word = word;
  }
  if (f.line) {
    out.line = f.line;
  }
  if (f.message) {
    out.message = f.message;
  }
  if (f.fix) {
    out.fix = f.fix;
  }
  if ("detail" in f && f.detail?.length) {
    out.detail = f.detail;
  }
  return out;
}

// snapshotRow is a base-open finding as a row: `open`, with only what the
// snapshot records.
export function snapshotRow(f: OpenFinding): FindingRow {
  return row(f, f.fingerprint, "open");
}

// findingsView joins a run's findings to what base has open by fingerprint: a
// finding base holds is `open`, any other is `new`. With no base every run
// finding is `unknown`. A fingerprint repeated across the run's documents is
// listed once, the first kept. With no run in the report the base snapshot's
// findings are listed, each `open`.
//
// Hashing is synchronous, so the run's findings are hashed hashBatch at a time
// with a macrotask yield between batches, which keeps the main thread
// responsive over a large run. An aborted signal stops the work between
// batches and rejects with the signal's reason.
export const hashBatch = 500;

export async function findingsView(
  run: Run | undefined,
  base: OpenBase | undefined,
  signal?: AbortSignal,
  batch: number = hashBatch,
): Promise<FindingsView> {
  signal?.throwIfAborted();
  // Only a snapshot's parts can be missing: a replayed ledger is whole.
  const incomplete = base?.from === "snapshot" && base.snapshot.parts > 1;
  let rows: FindingRow[];
  let source: FindingsView["source"];
  let firstSeenFrom: FindingsView["firstSeenFrom"];
  const crashed: Crash[] = [];
  if (run?.documents === undefined) {
    source = "snapshot";
    firstSeenFrom = "snapshot";
    rows = (base?.snapshot.findings ?? []).map((f) => row(f, f.fingerprint, "open"));
  } else {
    source = "run";
    firstSeenFrom = base?.from ?? "none";
    const seen = new Set<string>();
    rows = [];
    let hashed = 0;
    for (const doc of run.documents) {
      crashed.push(...(doc.crashed ?? []));
      for (const f of doc.findings ?? []) {
        if (hashed > 0 && hashed % batch === 0) {
          await new Promise((resolve) => setTimeout(resolve, 0));
          signal?.throwIfAborted();
        }
        hashed++;
        const fingerprint = await fingerprintOf(f);
        if (!seen.has(fingerprint)) {
          seen.add(fingerprint);
          rows.push(row(f, fingerprint, base === undefined ? "unknown" : base.open.has(fingerprint) ? "open" : "new"));
        }
      }
    }
  }
  return { source, incomplete, findings: rows, counts: countBySeverity(rows), crashed, firstSeenFrom };
}
