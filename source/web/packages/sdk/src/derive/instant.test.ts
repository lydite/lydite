import { describe, expect, it } from "vitest";
import { compareInstants, parseInstant } from "./instant.ts";

function nanos(text: string): bigint {
  const at = parseInstant(text);
  if (at === undefined) {
    throw new Error(`${text} did not parse`);
  }
  return at.nanos;
}

describe("parseInstant", () => {
  it("reads the epoch as zero nanoseconds", () => {
    expect(nanos("1970-01-01T00:00:00Z")).toBe(0n);
  });

  it("reads a fraction to the nanosecond, whatever its length", () => {
    expect(nanos("1970-01-01T00:00:01.5Z")).toBe(1_500_000_000n);
    expect(nanos("1970-01-01T00:00:00.000000001Z")).toBe(1n);
    expect(nanos("1970-01-01T00:00:00.0000000019Z")).toBe(1n);
  });

  it("reads one moment written with two offsets as one instant", () => {
    expect(nanos("2026-09-01T11:30:00+02:30")).toBe(nanos("2026-09-01T09:00:00Z"));
    expect(nanos("2026-08-31T23:00:00-10:00")).toBe(nanos("2026-09-01T09:00:00Z"));
  });

  it("reads a year below 100 as that year, not one in the twentieth century", () => {
    expect(nanos("0001-01-01T00:00:00Z")).toBe(-62_135_596_800n * 1_000_000_000n);
  });

  it("writes the text Go writes for a time it parsed", () => {
    expect(parseInstant("2026-09-01T09:00:00.500000000Z")?.text).toBe("2026-09-01T09:00:00.5Z");
    expect(parseInstant("2026-09-01T09:00:00.000Z")?.text).toBe("2026-09-01T09:00:00Z");
    expect(parseInstant("2026-09-01T09:00:00+00:00")?.text).toBe("2026-09-01T09:00:00Z");
    expect(parseInstant("2026-09-01T09:00:00.120-05:00")?.text).toBe("2026-09-01T09:00:00.12-05:00");
  });

  it("refuses text Go would not decode as a time", () => {
    for (const text of [
      "",
      "2026-09-01",
      "2026-09-01T09:00:00",
      "2026-09-01 09:00:00Z",
      "2026-13-01T09:00:00Z",
      "2026-02-29T09:00:00Z",
      "2026-09-31T09:00:00Z",
      "2026-09-01T24:00:00Z",
      "2026-09-01T09:60:00Z",
      "2026-09-01T09:00:60Z",
      "2026-09-01T09:00:00.Z",
      "2026-09-01T09:00:00+25:00",
      "2026-09-01T09:00:00+05:61",
    ]) {
      expect(parseInstant(text), text).toBeUndefined();
    }
    expect(parseInstant("2028-02-29T09:00:00Z")).toBeDefined();
    // Go accepts an offset up to +-24:00 and a minute part up to 60.
    expect(parseInstant("2026-09-01T09:00:00+24:00")).toBeDefined();
    expect(parseInstant("2026-09-01T09:00:00+05:60")).toBeDefined();
  });
});

describe("compareInstants", () => {
  it("orders sub-second instants by the moment, where their text sorts the other way", () => {
    const whole = parseInstant("2026-09-01T09:00:00Z");
    const half = parseInstant("2026-09-01T09:00:00.5Z");
    if (whole === undefined || half === undefined) {
      throw new Error("an instant did not parse");
    }
    expect(half.text < whole.text).toBe(true);
    expect(compareInstants(whole, half)).toBe(-1);
    expect(compareInstants(half, whole)).toBe(1);
    expect(compareInstants(half, half)).toBe(0);
  });
});

describe("parseInstant calendar and clock bounds", () => {
  it("places February and March of a leap year on the right days", () => {
    expect(nanos("2024-02-29T00:00:00Z")).toBe(1_709_164_800_000_000_000n);
    expect(nanos("2024-03-01T00:00:00Z")).toBe(1_709_251_200_000_000_000n);
  });

  it("applies the century rules of the Gregorian leap year", () => {
    expect(parseInstant("1900-02-29T00:00:00Z")).toBeUndefined();
    expect(parseInstant("2000-02-29T00:00:00Z")).toBeDefined();
    expect(parseInstant("2100-02-29T00:00:00Z")).toBeUndefined();
  });

  it("accepts the last minute and the last second of an hour", () => {
    expect(nanos("1970-01-01T00:59:00Z")).toBe(3_540_000_000_000n);
    expect(nanos("1970-01-01T00:00:59Z")).toBe(59_000_000_000n);
  });
});
