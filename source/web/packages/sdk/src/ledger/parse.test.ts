import { describe, expect, it } from "vitest";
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
