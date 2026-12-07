import { describe, expect, it } from "vitest";
import type { Record as LedgerRecord, Measurements } from "../generated/types.ts";
import { replay } from "./findings.ts";
import { againstBase, breaks, history, openFindings, series } from "./index.ts";

function entry(at: string, commit: string, parent: string, extra: Partial<LedgerRecord> = {}): LedgerRecord {
  return { kind: "entry", at, commit, parent, branch: "main", ...extra };
}

function read(...records: LedgerRecord[]) {
  return history([{ values: records, skipped: 0 }], "main");
}

describe("history", () => {
  it("orders sub-second instants by the moment they name, not by their text", () => {
    const h = read(
      entry("2026-09-01T09:00:00.5Z", "b", "a"),
      entry("2026-09-01T09:00:00Z", "a", "0"),
      entry("2026-09-01T09:00:00.25Z", "c", "b"),
    );
    expect(h.records.map(({ record }) => record.commit)).toEqual(["a", "c", "b"]);
  });

  it("orders records at the same instant by commit, whatever fraction length each was written with", () => {
    const h = read(
      entry("2026-09-01T09:00:00.100Z", "f", "0"),
      entry("2026-09-01T09:00:00.1Z", "d", "0"),
      entry("2026-09-01T09:00:00.10Z", "e", "0"),
    );
    expect(h.records.map(({ record }) => record.commit)).toEqual(["d", "e", "f"]);
  });

  it("orders a gap ahead of the entry it sits beside", () => {
    const h = read(entry("2026-09-02T09:00:00Z", "b", "a"), {
      kind: "gap",
      at: "2026-09-02T09:00:00Z",
      commit: "b",
      branch: "main",
      gap: { reason: "missing" },
    });
    expect(h.records.map(({ record }) => record.kind)).toEqual(["gap", "entry"]);
  });

  it("counts a record whose at is not a timestamp as skipped, on every branch", () => {
    const h = history(
      [{ values: [entry("yesterday", "a", "0", { branch: "release" }), entry("2026-09-01T09:00:00Z", "b", "a")], skipped: 2 }],
      "main",
    );
    expect(h.skipped).toBe(3);
    expect(h.records.map(({ record }) => record.commit)).toEqual(["b"]);
  });

  it("keeps only the branch asked for", () => {
    const h = read(entry("2026-09-01T09:00:00Z", "a", "0"), entry("2026-09-01T09:00:00Z", "a", "0", { branch: "release/1.x" }));
    expect(h.records).toHaveLength(1);
  });
});

describe("breaks", () => {
  it("writes a break's at in Go's form", () => {
    const h = read(entry("2026-09-01T09:00:00Z", "a", "0"), entry("2026-09-02T11:00:00.500+02:00", "c", "b"));
    expect(breaks(h)).toEqual([
      { at: "2026-09-02T11:00:00.5+02:00", commit: "c", previous: "a", recorded: false, mismatch: true },
    ]);
  });
});

describe("openFindings", () => {
  it("replays a resolution after the appearance it resolves, in instant order", () => {
    const ev = { fingerprint: "f1", gate: "gosec", component: "api", path: "a.go" };
    const h = read(
      entry("2026-09-01T09:00:00.5Z", "b", "a", { finding_events: [{ ...ev, transition: "resolved" }] }),
      entry("2026-09-01T09:00:00Z", "a", "0", { finding_events: [{ ...ev, transition: "appeared" }] }),
    );
    expect(openFindings(h)).toEqual([]);
  });

  it("opens and resolves a root-scoped finding with no component key", () => {
    const ev = { fingerprint: "f1", gate: "gitleaks", path: "a.env" };
    const opened = read(entry("2026-09-01T09:00:00Z", "a", "0", { finding_events: [{ ...ev, transition: "appeared" }] }));
    const claims = openFindings(opened);
    expect(claims).toHaveLength(1);
    expect(claims[0]).not.toHaveProperty("component");
    expect(claims[0]).toMatchObject({ gate: "gitleaks", fingerprint: "f1", path: "a.env" });

    const resolved = read(
      entry("2026-09-01T09:00:00Z", "a", "0", { finding_events: [{ ...ev, transition: "appeared" }] }),
      entry("2026-09-01T09:01:00Z", "b", "a", { finding_events: [{ ...ev, transition: "resolved" }] }),
    );
    expect(openFindings(resolved)).toEqual([]);
  });
});

describe("series", () => {
  it("leaves a metric the entry did not measure absent, never zero", () => {
    const h = read(
      entry("2026-09-01T09:00:00Z", "a", "0", {
        components: {
          api: { coverage: { covered: 0, total: 10 }, producer: "go-test" },
          idle: { producer: "go-test" },
        },
      }),
    );
    const [point] = series(h);
    expect(point?.components).toStrictEqual({ api: { coverage: { covered: 0, total: 10 } } });
    const api = point?.components?.api;
    expect(api && "crap_above" in api).toBe(false);
    expect(api && "tests" in api).toBe(false);
    expect(point && "root_findings" in point).toBe(false);
  });

  it("keeps a component named __proto__ as an own key with its metrics", () => {
    const components = JSON.parse(
      '{"__proto__":{"coverage":{"covered":3,"total":4},"producer":"go-test"}}',
    ) as NonNullable<LedgerRecord["components"]>;
    const [point] = series(read(entry("2026-09-01T09:00:00Z", "a", "0", { components })));
    expect(Object.keys(point?.components ?? {})).toEqual(["__proto__"]);
    expect(Object.getOwnPropertyDescriptor(point?.components, "__proto__")?.value).toStrictEqual({
      coverage: { covered: 3, total: 4 },
    });
    expect(JSON.parse(JSON.stringify(point))).toHaveProperty("components");
  });

  it("carries each mutation count through field for field", () => {
    const mutation = { killed: 1, timed_out: 2, out_of_memory: 3, survived: 4, unviable: 5, acknowledged: 6 };
    const [point] = series(
      read(
        entry("2026-09-01T09:00:00Z", "a", "0", {
          components: { api: { mutation, producer: "go-test" } },
        }),
      ),
    );
    expect(point?.components?.api?.mutation).toStrictEqual(mutation);
  });

  it("is not a point for a gap", () => {
    const h = read({ kind: "gap", at: "2026-09-01T09:00:00Z", commit: "a", branch: "main", gap: { reason: "x" } });
    expect(series(h)).toEqual([]);
  });
});

describe("againstBase", () => {
  it("marks a side nothing measured as not present, its counts zero and meaningless", () => {
    const run: Measurements = { tree: "t", components: { api: { covered: 0, total: 0 } } };
    const base = entry("2026-09-01T09:00:00Z", "a", "0", { components: { api: { crap: { above: 0, worst: 1 } } } });
    const c = againstBase(run, base).api;
    expect(c?.coverage.run).toEqual({ present: false, counts: { covered: 0, total: 0 } });
    expect(c?.coverage.base.present).toBe(false);
    expect(c?.crap.base).toEqual({ present: true, counts: { above: 0 } });
    expect(c?.crap.run.present).toBe(false);
  });

  it("compares the unanchored count when the run anchored a dip", () => {
    const run: Measurements = {
      tree: "t",
      components: { api: { covered: 80, total: 100, unanchored: { covered: 75, total: 100 } } },
    };
    const c = againstBase(run, entry("2026-09-01T09:00:00Z", "a", "0")).api;
    expect(c?.coverage.run).toEqual({ present: true, counts: { covered: 75, total: 100 } });
  });
});

describe("series leaves an empty map absent", () => {
  it("omits root_findings, a component's findings and components when each is empty", () => {
    const [point] = series(
      read(
        entry("2026-09-01T09:00:00Z", "a", "0", {
          root_findings: {},
          components: { api: { findings: {} } },
        }),
        entry("2026-09-02T09:00:00Z", "b", "a"),
      ),
    );
    expect(point).toEqual({ at: "2026-09-01T09:00:00Z", commit: "a" });
    expect(Object.keys(point ?? {})).toEqual(["at", "commit"]);
  });

  it("omits components for an entry that names none", () => {
    const [point] = series(read(entry("2026-09-01T09:00:00Z", "a", "0")));
    expect(point).toBeDefined();
    expect("components" in (point ?? {})).toBe(false);
  });
});

describe("replay", () => {
  it("drops a bucket whose every fingerprint has resolved", () => {
    const events = (transition: "appeared" | "resolved") => ({
      finding_events: [{ transition, fingerprint: "f1", gate: "semgrep", path: "a.go" }],
    });
    const h = read(
      entry("2026-09-01T09:00:00Z", "a", "0", events("appeared")),
      entry("2026-09-02T09:00:00Z", "b", "a", events("resolved")),
    );
    expect(replay(h.records).size).toBe(0);
  });
});
