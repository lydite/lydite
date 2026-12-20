import { describe, expect, it } from "vitest";
import type { Finding, OpenDocument, Record as LedgerRecord, Measurements } from "../generated/types.ts";
import { countBySeverity, findingsView, fingerprintOf, replay, snapshotBase, snapshotRow } from "./findings.ts";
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

describe("fingerprintOf", () => {
  it("matches the Go derivation", async () => {
    const f = { gate: "gosec", component: "api", path: "a.go", site: "G101 pw", ordinal: 2 } as Finding;
    // biome-ignore lint/security/noSecrets: a known-answer fingerprint the Go derivation produced, not a credential.
    expect(await fingerprintOf(f)).toBe("v1:c533f262d8519518");
    expect(await fingerprintOf({ gate: "gitleaks", path: "a.env", site: "", ordinal: 0 } as Finding)).toBe(
      "v1:574e51193bb35440",
    );
  });
});

describe("snapshotRow", () => {
  it("is an open row with only what the snapshot records", () => {
    expect(snapshotRow({ gate: "gosec", component: "api", path: "old.go", severity: "low", fingerprint: "fp" })).toMatchObject({ fingerprint: "fp", gate: "gosec", path: "old.go", firstSeen: "open" });
  });
});

describe("findingsView", () => {
  const fnd = (over: Partial<Finding>): Finding => ({
    gate: "gosec",
    component: "api",
    path: "a.go",
    line: 3,
    message: "m",
    site: "s",
    ordinal: 0,
    severity: "high",
    ...over,
  });
  const snapshot = (fps: string[], parts = 1): OpenDocument => ({
    branch: "main",
    commit: "c",
    at: "2026-11-30T09:00:00Z",
    part: 0,
    parts,
    findings: fps.map((fingerprint) => ({ gate: "gosec", component: "api", path: "old.go", severity: "low", fingerprint })),
  });

  it("marks a run finding open when the snapshot holds its fingerprint and new otherwise", async () => {
    const shared = fnd({ site: "shared" });
    const fresh = fnd({ site: "fresh", rule: "G101", fix: "rotate", detail: ["d"] });
    const view = await findingsView(
      { documents: [{ findings: [shared, fresh] }] } as never,
      snapshotBase(snapshot([await fingerprintOf(shared)])),
    );
    expect(view.source).toBe("run");
    expect(view.findings.map((x) => x.firstSeen)).toEqual(["open", "new"]);
    expect(view.findings[1]).toMatchObject({
      gate: "gosec",
      component: "api",
      path: "a.go",
      line: 3,
      rule: "G101",
      severity: "high",
      word: "high",
      message: "m",
      fix: "rotate",
      detail: ["d"],
    });
    expect(view.counts).toEqual({ critical: 0, high: 2, medium: 0, low: 0, info: 0, unrated: 0 });
    expect(view.incomplete).toBe(false);
  });

  it("collects the crashed scanners of every document", async () => {
    const view = await findingsView(
      { documents: [{ crashed: [{ gate: "gosec", component: "api" }] }, {}, { crashed: [{ gate: "semgrep" }] }] } as never,
      snapshotBase(snapshot([])),
    );
    expect(view.crashed).toEqual([{ gate: "gosec", component: "api" }, { gate: "semgrep" }]);
    expect((await findingsView(undefined, snapshotBase(snapshot([])))).crashed).toEqual([]);
  });

  it("hashes across a batch boundary to the same rows as one batch", async () => {
    const run = { documents: [{ findings: Array.from({ length: 7 }, (_, i) => fnd({ site: `s${i}` })) }] } as never;
    const whole = await findingsView(run, snapshotBase(snapshot([])), undefined, 1000);
    const batched = await findingsView(run, snapshotBase(snapshot([])), undefined, 3);
    expect(batched).toEqual(whole);
    expect(batched.findings).toHaveLength(7);
  });

  it("rejects with the abort reason when the signal fires", async () => {
    const run = { documents: [{ findings: Array.from({ length: 7 }, (_, i) => fnd({ site: `s${i}` })) }] } as never;
    const early = new AbortController();
    early.abort(new Error("stop"));
    await expect(findingsView(run, snapshotBase(snapshot([])), early.signal)).rejects.toThrow("stop");
    const mid = new AbortController();
    const pending = findingsView(run, snapshotBase(snapshot([])), mid.signal, 3);
    mid.abort(new Error("mid"));
    await expect(pending).rejects.toThrow("mid");
  });

  it("checks the signal only between batches, so a run of one batch finishes", async () => {
    const run = { documents: [{ findings: Array.from({ length: 3 }, (_, i) => fnd({ site: `s${i}` })) }] } as never;
    const controller = new AbortController();
    const pending = findingsView(run, snapshotBase(snapshot([])), controller.signal, 3);
    controller.abort(new Error("late"));
    expect((await pending).findings).toHaveLength(3);
  });

  it("lists a finding repeated across documents once", async () => {
    const f = fnd({});
    const view = await findingsView({ documents: [{ findings: [f] }, { findings: [f] }, {}] } as never, snapshotBase(snapshot([])));
    expect(view.findings).toHaveLength(1);
  });

  it("lists the snapshot, all open, when the report holds no run", async () => {
    for (const run of [undefined, {}]) {
      const view = await findingsView(run, snapshotBase(snapshot(["v1:a", "v1:b"])));
      expect(view.source).toBe("snapshot");
      expect(view.findings.map((x) => [x.fingerprint, x.firstSeen, x.severity])).toEqual([
        ["v1:a", "open", "low"],
        ["v1:b", "open", "low"],
      ]);
      expect(view.counts.low).toBe(2);
    }
  });

  it("lists an empty run as empty, not as the snapshot", async () => {
    const view = await findingsView({ documents: [] }, snapshotBase(snapshot(["v1:a"])));
    expect(view).toMatchObject({ source: "run", findings: [] });
  });

  it("reports a snapshot of several parts as incomplete and a null list as empty", async () => {
    const snap = { ...snapshot([], 2), findings: null };
    expect((await findingsView(undefined, snapshotBase(snap))).incomplete).toBe(true);
    expect((await findingsView(undefined, snapshotBase(snap))).findings).toEqual([]);
  });

  it("marks every run finding unknown when no base is given", async () => {
    const view = await findingsView({ documents: [{ findings: [fnd({ site: "a" }), fnd({ site: "b" })] }] } as never, undefined);
    expect(view.findings.map((x) => x.firstSeen)).toEqual(["unknown", "unknown"]);
    expect(view).toMatchObject({ source: "run", firstSeenFrom: "none", incomplete: false });
  });

  it("says first-seen was told from the snapshot or the replayed history", async () => {
    const f = fnd({});
    const fp = await fingerprintOf(f);
    const run = { documents: [{ findings: [f, fnd({ site: "other" })] }] } as never;
    expect((await findingsView(run, snapshotBase(snapshot([fp])))).firstSeenFrom).toBe("snapshot");
    const replayed = await findingsView(run, { snapshot: snapshot([], 2), open: new Set([fp]), from: "history" });
    expect(replayed.firstSeenFrom).toBe("history");
    expect(replayed.findings.map((x) => x.firstSeen)).toEqual(["open", "new"]);
    expect(replayed.incomplete).toBe(false);
    expect((await findingsView(undefined, snapshotBase(snapshot(["v1:a"])))).firstSeenFrom).toBe("snapshot");
  });

  it("leaves a finding of a gate with no severity words unrated, keeping the word", async () => {
    const view = await findingsView({ documents: [{ findings: [fnd({ gate: "gitleaks", severity: "weird" })] }] } as never, snapshotBase(snapshot([])));
    expect(view.findings[0]).toMatchObject({ severity: "unrated", word: "weird" });
    expect(countBySeverity(view.findings).unrated).toBe(1);
  });
});
