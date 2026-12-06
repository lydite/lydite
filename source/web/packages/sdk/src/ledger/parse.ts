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

// Shape describes the primitive type of a decoded field the way Go's
// json.Unmarshal checks it: a string, an integer, a float, a nested object, a
// map of one value shape, or an array of one element shape. A JSON null is
// accepted anywhere, since Go leaves the field at its zero value; zeroNulls
// then writes that zero value into a null string, integer or float. A "time"
// is a string on the wire that Go decodes into a time.Time, so a null there is
// the zero instant and stays null for the reader to place.
type Shape =
  | "string"
  | "time"
  | "int"
  | "float"
  | { fields: { [key: string]: Shape } }
  | { map: Shape }
  | { array: Shape };

const counts: Shape = { map: "int" };
const identity: Shape = { fields: { version: "string", hash: "string" } };
const lines: Shape = { fields: { covered: "int", total: "int" } };
const component: Shape = {
  fields: {
    coverage: lines,
    crap: { fields: { above: "int", worst: "float" } },
    tests: { fields: { total: "int", failed: "int", skipped: "int" } },
    findings: counts,
    mutation: {
      fields: {
        killed: "int",
        timed_out: "int",
        out_of_memory: "int",
        survived: "int",
        unviable: "int",
        acknowledged: "int",
        elapsed_seconds: "float",
      },
    },
    producer: "string",
  },
};

const recordShape: Shape = {
  fields: {
    kind: "string",
    at: "time",
    commit: "string",
    parent: "string",
    tree: "string",
    branch: "string",
    ruleset: identity,
    components: { map: component },
    root_findings: counts,
    finding_events: {
      array: {
        fields: {
          transition: "string",
          fingerprint: "string",
          gate: "string",
          component: "string",
          path: "string",
          rule: "string",
        },
      },
    },
    gap: { fields: { from: "string", missing: "int", reason: "string" } },
  },
};

const rollupShape: Shape = {
  fields: {
    day: "string",
    branch: "string",
    at: "time",
    commit: "string",
    components: { map: component },
    root_findings: counts,
    entries: "int",
    gaps: "int",
  },
};

const openDocumentShape: Shape = {
  fields: {
    branch: "string",
    commit: "string",
    at: "time",
    part: "int",
    parts: "int",
    findings: {
      array: {
        fields: {
          gate: "string",
          component: "string",
          path: "string",
          line: "int",
          end_line: "int",
          rule: "string",
          severity: "string",
          message: "string",
          ordinal: "int",
          fix: "string",
          fingerprint: "string",
        },
      },
    },
  },
};

// conforms reports whether a decoded JSON value could be unmarshalled into the
// Go type the shape describes. A key the shape does not name is ignored, as Go
// ignores an unknown field.
function conforms(value: unknown, shape: Shape): boolean {
  if (value === null) {
    return true;
  }
  if (shape === "string" || shape === "time") {
    return typeof value === "string";
  }
  if (shape === "int") {
    return typeof value === "number" && Number.isInteger(value);
  }
  if (shape === "float") {
    return typeof value === "number";
  }
  if ("array" in shape) {
    return Array.isArray(value) && value.every((v) => conforms(v, shape.array));
  }
  if (!isObject(value)) {
    return false;
  }
  if ("map" in shape) {
    return Object.values(value).every((v) => conforms(v, shape.map));
  }
  return Object.entries(shape.fields).every(([key, sub]) => !(key in value) || conforms(value[key], sub));
}

// zeroNulls replaces, in place, every JSON null that sits where the shape names
// a string, an integer or a float with that type's zero value, as Go's
// json.Unmarshal leaves such a field. A null where the shape names an object,
// map or array stays null. The value must already conform to the shape.
function zeroNulls(value: unknown, shape: Shape): void {
  const leaf = (v: unknown, sub: Shape): unknown => {
    if (v === null && (sub === "string" || sub === "int" || sub === "float")) {
      return sub === "string" ? "" : 0;
    }
    zeroNulls(v, sub);
    return v;
  };
  if (typeof shape === "string") {
    return;
  }
  if ("array" in shape) {
    if (Array.isArray(value)) {
      value.forEach((v, i) => {
        value[i] = leaf(v, shape.array);
      });
    }
    return;
  }
  if (!isObject(value)) {
    return;
  }
  if ("map" in shape) {
    for (const key of Object.keys(value)) {
      value[key] = leaf(value[key], shape.map);
    }
    return;
  }
  for (const [key, sub] of Object.entries(shape.fields)) {
    if (key in value) {
      value[key] = leaf(value[key], sub);
    }
  }
}

// parseLines reads NDJSON the way the Go ledger reads a partition: a blank
// line, whitespace included, is no line at all, and a line that does not parse
// as a JSON object is skipped and counted, as is one whose typed fields hold the wrong type, except a bare null, which Go reads as
// a zero record and which is therefore neither a value nor skipped rather than failing the read. A
// partition is append-only, so an unparseable line is one a future version
// wrote or one somebody hand-edited, and refusing the whole file over it would
// hide every record around it.
function parseLines<T>(text: string, shape: Shape): Parsed<T> {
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
    if (!isObject(value) || !conforms(value, shape)) {
      skipped++;
      continue;
    }
    zeroNulls(value, shape);
    values.push(value as T);
  }
  return { values, skipped };
}

// parseRecords reads a monthly history partition
// (history/v1/<yyyy-mm>[.<n>].ndjson), one Record per line. Its skipped count
// is the one the derivations report.
export function parseRecords(text: string): Parsed<LedgerRecord> {
  return parseLines<LedgerRecord>(text, recordShape);
}

// parseRollups reads a daily projection
// (history/v1/daily/<branch>/<yyyy>.ndjson), one Rollup per line. A projection
// is derived from the records, so a line skipped here is rebuilt from them and
// nothing is lost.
export function parseRollups(text: string): Parsed<Rollup> {
  return parseLines<Rollup>(text, rollupShape);
}

// parseSnapshot reads one part of an open-findings snapshot
// (snapshot/v1/<branch>/findings[.<n>].json). A snapshot is a cache, so a part
// that does not parse as a JSON object, or whose typed fields hold the wrong
// type, is undefined — the same answer as a part that is absent — never an
// error. Go treats a document it cannot unmarshal the same way.
export function parseSnapshot(text: string): OpenDocument | undefined {
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return undefined;
  }
  if (!isObject(value) || !conforms(value, openDocumentShape)) {
    return undefined;
  }
  zeroNulls(value, openDocumentShape);
  return value as unknown as OpenDocument;
}
