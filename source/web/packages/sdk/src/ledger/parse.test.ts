import { describe, expect, it } from "vitest";
import { breaks, history, series } from "../derive/index.ts";
import { parseRecords, parseRollups, parseSnapshot } from "./parse.ts";

const entry = '{"kind":"entry","at":"2026-09-01T09:00:00Z","commit":"a","branch":"main"}';
const later = '{"kind":"entry","at":"2026-09-02T09:00:00Z","commit":"b","branch":"main"}';

describe("parseRecords", () => {
  it("reads one record per line, in file order", () => {
    const { values, skipped } = parseRecords(`${entry}\n${later}\n`);
    expect(values.map((r) => r.commit)).toEqual(["a", "b"]);
    expect(skipped).toBe(0);
  });

  it("skips and counts a line that does not parse, keeping the lines around it", () => {
    const { values, skipped } = parseRecords(`${entry}\n{"kind":"entry","commit":"not a complete reco\n${later}\n`);
    expect(values.map((r) => r.commit)).toEqual(["a", "b"]);
    expect(skipped).toBe(1);
  });

  it("counts a line holding JSON that is not an object as skipped", () => {
    const { values, skipped } = parseRecords(`[]\n42\n"entry"\n${entry}\n`);
    expect(values).toHaveLength(1);
    expect(skipped).toBe(3);
  });

  it("skips and counts a line whose typed field holds the wrong type", () => {
    const wrong = [
      '{"kind":"entry","at":"2026-09-01T09:00:00Z","commit":5,"branch":"main"}',
      '{"kind":7,"at":"2026-09-01T09:00:00Z","commit":"a","branch":"main"}',
      '{"kind":"entry","at":"x","commit":"a","branch":"main","parent":1}',
      '{"kind":"entry","at":"x","commit":"a","branch":"main","components":{"c":{"coverage":{"covered":"1"}}}}',
    ];
    const { values, skipped } = parseRecords(`${wrong.join("\n")}\n${entry}\n`);
    expect(values.map((r) => r.commit)).toEqual(["a"]);
    expect(skipped).toBe(4);
  });

  it("reads a bare null line as neither a record nor a skipped line", () => {
    const { values, skipped } = parseRecords(`null\n${entry}\n`);
    expect(values).toHaveLength(1);
    expect(skipped).toBe(0);
  });

  it("ignores blank and whitespace-only lines without counting them", () => {
    const { values, skipped } = parseRecords(`\n  \n${entry}\r\n\t\n${later}`);
    expect(values.map((r) => r.commit)).toEqual(["a", "b"]);
    expect(skipped).toBe(0);
  });

  it("reads empty text as no records", () => {
    expect(parseRecords("")).toEqual({ values: [], skipped: 0 });
  });
});

describe("parseRollups", () => {
  it("reads one rollup per line and counts what does not parse", () => {
    const row = '{"day":"2026-09-01","branch":"main","at":"2026-09-01T09:00:00Z","entries":1}';
    const { values, skipped } = parseRollups(`${row}\n{oops\n`);
    expect(values.map((r) => r.day)).toEqual(["2026-09-01"]);
    expect(skipped).toBe(1);
  });
});

describe("parseSnapshot", () => {
  it("reads a snapshot part", () => {
    const doc = parseSnapshot('{"branch":"main","commit":"a","at":"2026-09-01T09:00:00Z","part":0,"parts":1,"findings":[]}');
    expect(doc?.parts).toBe(1);
    expect(doc?.findings).toEqual([]);
  });

  it("answers undefined for a part that does not parse", () => {
    expect(parseSnapshot('{"branch":"main",')).toBeUndefined();
  });

  it("answers undefined for a part holding JSON that is not an object", () => {
    expect(parseSnapshot("[]")).toBeUndefined();
    expect(parseSnapshot("null")).toBeUndefined();
  });
});

describe("a JSON null where the shape names a string, integer or float", () => {
  const at = '"at":"2026-09-01T09:00:00Z"';

  it("reads as the zero value Go leaves, for kind, commit and branch", () => {
    const { values, skipped } = parseRecords(`{"kind":null,${at},"commit":null,"branch":null}\n`);
    expect(skipped).toBe(0);
    expect(values[0]).toMatchObject({ kind: "", commit: "", branch: "" });
  });

  it("reads a null finding-event gate, path and fingerprint as empty strings", () => {
    const line = `{"kind":"entry",${at},"commit":"a","branch":"main","finding_events":[{"transition":"opened","gate":null,"path":null,"fingerprint":null}]}`;
    const event = parseRecords(`${line}\n`).values[0]?.finding_events?.[0];
    expect(event).toMatchObject({ gate: "", path: "", fingerprint: "" });
  });

  it("reads a null number as 0, in a nested object, a map and an array element", () => {
    const line = `{"kind":"entry",${at},"commit":"a","branch":"main","components":{"c":{"coverage":{"covered":null,"total":3},"findings":{"x":null}}},"root_findings":{"y":null}}`;
    const record = parseRecords(`${line}\n`).values[0];
    expect(record?.components?.c?.coverage).toEqual({ covered: 0, total: 3 });
    expect(record?.components?.c?.findings).toEqual({ x: 0 });
    expect(record?.root_findings).toEqual({ y: 0 });
    expect(parseRollups('{"day":"d","branch":"b","at":"x","entries":null,"gaps":null}\n').values[0]).toMatchObject({
      entries: 0,
      gaps: 0,
    });
  });

  it("leaves a null object, map or array as null", () => {
    const line = `{"kind":"entry",${at},"commit":"a","branch":"main","components":null,"ruleset":null,"finding_events":null,"gap":null}`;
    const record = parseRecords(`${line}\n`).values[0] as unknown as { [key: string]: unknown };
    expect(record.components).toBeNull();
    expect(record.ruleset).toBeNull();
    expect(record.finding_events).toBeNull();
    expect(record.gap).toBeNull();
  });

  it("derives an empty commit for a Break and a Point, as the Go reader does", () => {
    const text = [
      `{"kind":"entry",${at},"commit":"a","branch":"main"}`,
      '{"kind":"entry","at":"2026-09-02T09:00:00Z","commit":null,"branch":"main","parent":"zzz"}',
    ].join("\n");
    const h = history([parseRecords(text)], "main");
    expect(breaks(h).map((b) => b.commit)).toEqual([""]);
    expect(series(h).map((p) => p.commit)).toEqual(["a", ""]);
  });
});

describe("a record whose at is null", () => {
  it("is kept at the zero instant and not counted as skipped", () => {
    const parsed = parseRecords('{"kind":"entry","at":null,"commit":"a","branch":"main"}\n');
    expect(parsed.skipped).toBe(0);
    const h = history([parsed], "main");
    expect(h.skipped).toBe(0);
    expect(h.records.map(({ record }) => record.commit)).toEqual(["a"]);
  });
});

describe("parseSnapshot reads a null where Go leaves a zero value", () => {
  it("zeroes a null string and a null integer of a finding, and of the document", () => {
    const doc = parseSnapshot(
      '{"branch":null,"commit":"a","at":"2026-09-01T09:00:00Z","part":null,"parts":1,"findings":[{"gate":"semgrep","path":null,"line":null}]}',
    );
    expect(doc?.branch).toBe("");
    expect(doc?.part).toBe(0);
    expect(doc?.findings?.[0]?.path).toBe("");
    expect(doc?.findings?.[0]?.line).toBe(0);
  });
});
