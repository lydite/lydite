import type { Record as LedgerRecord, OpenDocument, Rollup } from "../generated/types.ts";

// Parsed is what a partition read yields: every line that parsed, in file
// order, and how many lines did not.
export interface Parsed<T> {
  values: T[];
  skipped: number;
}

// isObject reports whether a parsed JSON value is an object, the only shape a
// ledger line or snapshot document can take. A line holding an array, a
// string, a number or null parses as JSON and is still not a record.
function isObject(value: unknown): value is { [key: string]: unknown } {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// parseLines reads NDJSON the way the Go ledger reads a partition: a blank
// line, whitespace included, is no line at all, and a line that does not parse
// as a JSON object is skipped and counted, except a bare null, which Go reads as
// a zero record and which is therefore neither a value nor skipped rather than failing the read. A
// partition is append-only, so an unparseable line is one a future version
// wrote or one somebody hand-edited, and refusing the whole file over it would
// hide every record around it.
function parseLines<T>(text: string): Parsed<T> {
  const values: T[] = [];
  let skipped = 0;
  for (const raw of text.split("\n")) {
    const line = raw.trim();
    if (line === "") {
      continue;
    }
    let value: unknown;
    try {
      value = JSON.parse(line);
    } catch {
      skipped++;
      continue;
    }
    if (value === null) {
      // Go decodes a literal null into a zero record without an error, so it
      // is not skipped, and a zero record names no kind and contributes
      // nothing to a derivation.
      continue;
    }
    if (!isObject(value)) {
      skipped++;
      continue;
    }
    values.push(value as T);
  }
  return { values, skipped };
}

// parseRecords reads a monthly history partition
// (history/v1/<yyyy-mm>[.<n>].ndjson), one Record per line. Its skipped count
// is the one the derivations report.
export function parseRecords(text: string): Parsed<LedgerRecord> {
  return parseLines<LedgerRecord>(text);
}

// parseRollups reads a daily projection
// (history/v1/daily/<branch>/<yyyy>.ndjson), one Rollup per line. A projection
// is derived from the records, so a line skipped here is rebuilt from them and
// nothing is lost.
export function parseRollups(text: string): Parsed<Rollup> {
  return parseLines<Rollup>(text);
}

// parseSnapshot reads one part of an open-findings snapshot
// (snapshot/v1/<branch>/findings[.<n>].json). A snapshot is a cache, so a part
// that does not parse as a JSON object is undefined — the same answer as a part
// that is absent — never an error.
export function parseSnapshot(text: string): OpenDocument | undefined {
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return undefined;
  }
  return isObject(value) ? (value as unknown as OpenDocument) : undefined;
}
