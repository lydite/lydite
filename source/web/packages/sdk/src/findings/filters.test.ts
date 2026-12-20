import { describe, expect, it } from "vitest";
import type { FindingRow } from "../derive/findings.ts";
import {
  decodeFragment,
  encodeFragment,
  filterFindings,
  type FindingsState,
  sortFindings,
} from "./filters.ts";

const findings = "#/findings";

function r(over: Partial<FindingRow> & { fingerprint: string }): FindingRow {
  return { gate: "gosec", path: "a.go", severity: "high", firstSeen: "new", ...over };
}

const rows: FindingRow[] = [
  r({ fingerprint: "1", gate: "gosec", component: "api", path: "src/Auth.go", rule: "G101", severity: "high" }),
  r({ fingerprint: "2", gate: "semgrep", component: "web", path: "web/app.ts", rule: "xss.rule", severity: "medium", firstSeen: "open" }),
  r({ fingerprint: "3", gate: "gitleaks", path: ".env", severity: "unrated" }),
  r({ fingerprint: "4", gate: "biome", component: "web", path: "web/b.ts", severity: "critical" }),
];

const ids = (rs: FindingRow[]) => rs.map((x) => x.fingerprint);

describe("filterFindings", () => {
  it("keeps everything with no filter", () => {
    expect(ids(filterFindings(rows, {}))).toEqual(["1", "2", "3", "4"]);
  });
  it("filters by gate", () => expect(ids(filterFindings(rows, { gate: "semgrep" }))).toEqual(["2"]));
  it("filters by severity, unrated included", () => {
    expect(ids(filterFindings(rows, { severity: "high" }))).toEqual(["1"]);
    expect(ids(filterFindings(rows, { severity: "unrated" }))).toEqual(["3"]);
  });
  it("filters by component", () => expect(ids(filterFindings(rows, { component: "web" }))).toEqual(["2", "4"]));
  it("filters by first seen", () => {
    expect(ids(filterFindings(rows, { firstSeen: "open" }))).toEqual(["2"]);
    expect(ids(filterFindings(rows, { firstSeen: "new" }))).toEqual(["1", "3", "4"]);
  });
  it("searches path and rule, case-insensitively", () => {
    expect(ids(filterFindings(rows, { search: "auth" }))).toEqual(["1"]);
    expect(ids(filterFindings(rows, { search: "XSS" }))).toEqual(["2"]);
    expect(ids(filterFindings(rows, { search: "" }))).toEqual(["1", "2", "3", "4"]);
  });
  it("combines filters", () => {
    expect(ids(filterFindings(rows, { component: "web", firstSeen: "new" }))).toEqual(["4"]);
  });
});

describe("sortFindings", () => {
  it("sorts most severe first with unrated last, without mutating its input", () => {
    expect(ids(sortFindings(rows, "severity"))).toEqual(["4", "1", "2", "3"]);
    expect(ids(rows)).toEqual(["1", "2", "3", "4"]);
  });
  it("sorts by gate", () => expect(ids(sortFindings(rows, "gate"))).toEqual(["4", "3", "1", "2"]));
  it("sorts by path", () => expect(ids(sortFindings(rows, "path"))).toEqual(["3", "1", "2", "4"]));
  it("breaks a gate tie by path, whatever order the rows arrive in", () => {
    const tied = [r({ fingerprint: "1", path: "b.go" }), r({ fingerprint: "2", path: "a.go" })];
    expect(ids(sortFindings(tied, "gate"))).toEqual(["2", "1"]);
    expect(ids(sortFindings([...tied].reverse(), "gate"))).toEqual(["2", "1"]);
  });
  it("breaks ties by line then fingerprint", () => {
    const tied = [r({ fingerprint: "b", line: 2 }), r({ fingerprint: "a", line: 2 }), r({ fingerprint: "c", line: 1 })];
    expect(ids(sortFindings(tied, "severity"))).toEqual(["c", "a", "b"]);
  });
});

describe("fragment codec", () => {
  it("encodes the default state as the bare route", () => {
    expect(encodeFragment({ filters: {}, sort: "severity" })).toBe(findings);
  });

  it("round-trips a full state, awkward characters included", () => {
    const state: FindingsState = {
      filters: { gate: "cargo clippy", severity: "unrated", component: "a&b=c", firstSeen: "open", search: "x y/é#?" },
      sort: "path",
      selected: "v1:aaaaaaaaaaaaaaaa",
    };
    expect(decodeFragment(encodeFragment(state))).toEqual(state);
  });

  it("round-trips the unknown first-seen filter", () => {
    expect(decodeFragment(encodeFragment({ filters: { firstSeen: "unknown" }, sort: "severity" })).filters).toEqual({ firstSeen: "unknown" });
  });

  it("round-trips the default state", () => {
    const state: FindingsState = { filters: {}, sort: "severity" };
    expect(decodeFragment(encodeFragment(state))).toEqual(state);
  });

  it("reads a fragment that is only a query", () => {
    expect(decodeFragment("?gate=gosec")).toEqual({ filters: { gate: "gosec" }, sort: "severity" });
  });

  it("ignores unknown keys", () => {
    expect(decodeFragment(`${findings}?foo=bar&gate=gosec&message=secret`)).toEqual({
      filters: { gate: "gosec" },
      sort: "severity",
    });
  });

  it("reads values outside a field's set as defaults", () => {
    expect(decodeFragment(`${findings}?severity=bogus&seen=maybe&sort=random&gate=&sel=`)).toEqual({
      filters: {},
      sort: "severity",
    });
  });

  it("does not throw on malformed input", () => {
    for (const bad of ["", findings, `${findings}?`, `${findings}?%E0%A4%A`, `${findings}?&&=&=x`, "garbage?gate"]) {
      expect(() => decodeFragment(bad)).not.toThrow();
    }
    expect(decodeFragment(`${findings}?%E0%A4%A`)).toEqual({ filters: {}, sort: "severity" });
  });

  it("writes nothing beyond filters, sort and the selection", () => {
    const state = { filters: { gate: "gosec" }, sort: "gate", selected: "fp", message: "leak", detail: ["x"] } as FindingsState;
    expect(encodeFragment(state)).toBe(`${findings}?gate=gosec&sort=gate&sel=fp`);
  });
});
