import type { Record as LedgerRecord } from "../generated/types.ts";
import type { Parsed } from "../ledger/parse.ts";
import { compareInstants, type Instant, parseInstant, zeroInstant } from "./instant.ts";

// The read side of the ledger, ported from source/cli/internal/ledger's
// derive.go. The Go reader is the oracle: its answers over the golden trees in
// source/cli/internal/ledger/testdata are what every derivation here must
// reproduce exactly, so a dashboard and the CLI cannot disagree about what a
// history says.
//
// Every derived value carries integers, booleans and strings only. A ratio's
// float text differs between Go and JavaScript, so a percentage or a CRAP score
// is computed by whoever renders it, from the counts here.

// Recorded is one record of a history with the instant its `at` names.
export interface Recorded {
  record: LedgerRecord;
  at: Instant;
}

// History is one branch's records, in order, and how many lines of the
// partitions could not be read.
export interface History {
  branch: string;
  // records is every entry and gap recorded for branch, in the order
  // orderRecords defines.
  records: Recorded[];
  // skipped is how many lines, across every partition and every branch, would
  // not parse. A line that does not parse names no branch, so it cannot be
  // attributed to one.
  skipped: number;
}

// history keeps branch's records out of every parsed partition and orders them.
//
// A record whose `at` is not a timestamp is counted as skipped, beside the
// lines that did not parse at all, because Go's reader refuses to decode it and
// skips the line. A record with no `at`, or a literal `null`, is read at the zero
// instant, as Go decodes it. Every part of every month is read: a record not read is one a
// reader would report as absent.
export function history(partitions: readonly Parsed<LedgerRecord>[], branch: string): History {
  const h: History = { branch, records: [], skipped: 0 };
  for (const part of partitions) {
    h.skipped += part.skipped;
    for (const record of part.values) {
      const at = record.at == null ? zeroInstant : parseInstant(record.at);
      if (at === undefined) {
        h.skipped++;
        continue;
      }
      if (record.branch === branch) {
        h.records.push({ record, at });
      }
    }
  }
  orderRecords(h.records);
  return h;
}

// orderRecords sorts records by their own instant, then by commit, then a gap
// ahead of the entry it sits beside. The sort is stable, so records equal on
// all three keep the order they were read in.
//
// The instant and never the position in a file, because two recordings can
// land out of order. The commit breaks a tie at the same instant, so two
// commits recorded in the same nanosecond come out in one order wherever they
// are read. A gap names the very commit whose entry it sits beside and says the
// break lies before that entry, so it sorts first.
export function orderRecords(records: Recorded[]): void {
  records.sort((a, b) => {
    const byInstant = compareInstants(a.at, b.at);
    if (byInstant !== 0) {
      return byInstant;
    }
    if (a.record.commit !== b.record.commit) {
      return a.record.commit < b.record.commit ? -1 : 1; // [lydite:exclude_from_mutation][the guard above holds the commits unequal, so < and <= order every pair that reaches here the same]
    }
    return kindRank(a.record) - kindRank(b.record);
  });
}

function kindRank(record: LedgerRecord): number {
  return record.kind === "gap" ? 0 : 1;
}

export { type Comparison, type CRAPCount, type Pair, type Side, againstBase } from "./base.ts";
export { type Break, breaks } from "./breaks.ts";
export {
  type SeverityCounts,
  countBySeverity,
  type FindingRow,
  type FindingsView,
  type FirstSeen,
  findingsView,
  fingerprintOf,
  type OpenBase,
  type OpenClaim,
  openFindings,
  replay,
  snapshotBase,
  snapshotRow,
} from "./findings.ts";
export { compareInstants, type Instant, parseInstant } from "./instant.ts";
export { type Parity, parity, runIdentity } from "./parity.ts";
export {
  type FindingHistory,
  findingHistory,
  type HistoryWindow,
  type ResolvedFinding,
  type ResolvedList,
  resolvedFindings,
  type Transition,
} from "./resolved.ts";
export { type MutationCounts, type Point, type PointComponent, series } from "./series.ts";
export { type FeedEntry, feed } from "./feed.ts";
export {
  coveredLines,
  crapAbove,
  gapLabel,
  killedMutants,
  openFindingsOf,
  scoredMutants,
  type Select,
  testsFailed,
  testsPassed,
  totalLines,
  type Trend,
  type TrendMarker,
  type TrendPoint,
  type TrendSlot,
  trend,
  unknownWidth,
} from "./trend.ts";
export { type Tile, type Tiles, tiles } from "./tiles.ts";
export {
  componentCovered,
  componentCrapAbove,
  componentNames,
  componentTotal,
  componentTrend,
  type CrapView,
  crapView,
  defaultComponent,
  type MutationBar,
  type MutationView,
  mutationView,
} from "./components.ts";
