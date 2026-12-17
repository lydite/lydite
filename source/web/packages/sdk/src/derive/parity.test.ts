import { describe, expect, it } from "vitest";
import type { Identity, Record as LedgerRecord, Measurements, Mutants, RunDocument } from "../generated/types.ts";
import type { Run } from "../source/types.ts";
import { history, parity, runIdentity } from "./index.ts";

const one: Identity = { version: "1.0.0", hash: "aaa" };
const otherVersion: Identity = { version: "1.1.0", hash: "aaa" };
const otherHash: Identity = { version: "1.0.0", hash: "bbb" };
const otherBoth: Identity = { version: "1.1.0", hash: "bbb" };

function doc(ruleset?: Identity): RunDocument {
  return { command: "test", verdict: "pass", exit: 0, duration_ms: 1, rows: [], ...(ruleset ? { ruleset } : {}) };
}

function measurements(ruleset?: Identity): Measurements {
  return { ...(ruleset ? { ruleset } : {}) } as Measurements;
}

function mutants(ruleset?: Identity): Mutants {
  return { ...(ruleset ? { ruleset } : {}) } as Mutants;
}

function entry(at: string, commit: string, ruleset?: Identity): LedgerRecord {
  return { kind: "entry", at, commit, branch: "main", ...(ruleset ? { ruleset } : {}) };
}

function gap(at: string, commit: string): LedgerRecord {
  return { kind: "gap", at, commit, branch: "main", gap: { reason: "missing" } };
}

function records(...rs: LedgerRecord[]) {
  return history([{ values: rs, skipped: 0 }], "main").records;
}

describe("runIdentity", () => {
  it("is the identity every present document, the measurements and the mutants carry", () => {
    const run: Run = { documents: [doc(one), doc({ ...one })], measurements: measurements(one), mutants: mutants(one) };
    expect(runIdentity(run)).toEqual(one);
  });

  it("is the identity of the reports present when some are absent", () => {
    expect(runIdentity({ measurements: measurements(one) })).toEqual(one);
    expect(runIdentity({ documents: [doc(one)] })).toEqual(one);
  });

  it("is none for a run holding no report", () => {
    expect(runIdentity({})).toBeUndefined();
    expect(runIdentity({ documents: [] })).toBeUndefined();
  });

  it("is none when two documents disagree", () => {
    expect(runIdentity({ documents: [doc(one), doc(otherHash)] })).toBeUndefined();
    expect(runIdentity({ documents: [doc(one), doc(otherVersion)] })).toBeUndefined();
  });

  it("is none when one document carries none", () => {
    expect(runIdentity({ documents: [doc(one), doc()] })).toBeUndefined();
    expect(runIdentity({ documents: [doc(), doc(one)] })).toBeUndefined();
  });

  it("is none when the documents disagree with the measurements", () => {
    expect(runIdentity({ documents: [doc(one)], measurements: measurements(otherHash) })).toBeUndefined();
    expect(runIdentity({ documents: [doc(one)], measurements: measurements() })).toBeUndefined();
  });

  it("is none when the documents disagree with the mutants", () => {
    expect(runIdentity({ documents: [doc(one)], mutants: mutants(otherVersion) })).toBeUndefined();
    expect(runIdentity({ documents: [doc(one)], mutants: mutants() })).toBeUndefined();
  });
});

describe("parity", () => {
  const recorded = (r: Identity) => records(entry("2026-09-01T09:00:00Z", "a", r));

  it("matches when the latest recorded identity names the same version and hash", () => {
    expect(parity(one, recorded({ ...one }))).toEqual({ kind: "matches" });
  });

  it("drifts on a version alone, carrying both identities", () => {
    expect(parity(one, recorded(otherVersion))).toEqual({ kind: "drifts", local: one, recorded: otherVersion });
  });

  it("drifts on a hash alone, carrying both identities", () => {
    expect(parity(one, recorded(otherHash))).toEqual({ kind: "drifts", local: one, recorded: otherHash });
  });

  it("drifts on both, carrying both identities", () => {
    expect(parity(one, recorded(otherBoth))).toEqual({ kind: "drifts", local: one, recorded: otherBoth });
  });

  it("has no record for an empty history", () => {
    expect(parity(one, [])).toEqual({ kind: "no-record" });
  });

  it("has no record when no record carries an identity", () => {
    const h = records(entry("2026-09-01T09:00:00Z", "a"), gap("2026-09-02T09:00:00Z", "b"), entry("2026-09-02T09:00:00Z", "b"));
    expect(parity(one, h)).toEqual({ kind: "no-record" });
  });

  it("has no record for a run carrying no identity", () => {
    expect(parity(undefined, recorded(one))).toEqual({ kind: "no-record" });
  });

  it("never matches a run whose reports do not agree on one identity", () => {
    const h = recorded(one);
    const runs: Run[] = [
      { documents: [doc(one), doc(otherHash)] },
      { documents: [doc(one), doc()] },
      { documents: [doc(one)], measurements: measurements(otherVersion) },
      { documents: [doc(one)], mutants: mutants(otherHash) },
    ];
    for (const run of runs) {
      expect(parity(runIdentity(run), h)).toEqual({ kind: "no-record" });
    }
  });

  it("never matches when the run's ruleset is an empty object", () => {
    const empty = {} as Identity;
    expect(runIdentity({ documents: [doc(empty)] })).toBeUndefined();
    expect(runIdentity({ measurements: measurements(empty), mutants: mutants(empty) })).toBeUndefined();
    expect(parity(runIdentity({ documents: [doc(empty)] }), recorded(one))).toEqual({ kind: "no-record" });
  });

  it("never matches when the record's ruleset is an empty object", () => {
    expect(parity(one, recorded({} as Identity))).toEqual({ kind: "no-record" });
  });

  it("skips a record whose ruleset is an empty object to reach an older valid one", () => {
    const h = records(entry("2026-09-01T09:00:00Z", "a", otherHash), entry("2026-09-02T09:00:00Z", "b", {} as Identity));
    expect(parity(one, h)).toEqual({ kind: "drifts", local: one, recorded: otherHash });
  });

  it("never matches when both rulesets are empty objects", () => {
    const empty = {} as Identity;
    expect(parity(runIdentity({ documents: [doc(empty)], measurements: measurements(empty) }), recorded(empty))).toEqual({ kind: "no-record" });
    expect(parity(empty, recorded(empty))).toEqual({ kind: "no-record" });
  });

  it("never matches an identity whose version or hash is empty", () => {
    expect(parity({ version: "", hash: "" }, recorded({ version: "", hash: "" }))).toEqual({ kind: "no-record" });
  });

  it("skips a gap and the entries carrying none to reach the latest carrying one", () => {
    const h = records(
      entry("2026-09-01T09:00:00Z", "a", otherHash),
      entry("2026-09-02T09:00:00Z", "b"),
      gap("2026-09-03T09:00:00Z", "c"),
    );
    expect(parity(one, h)).toEqual({ kind: "drifts", local: one, recorded: otherHash });
  });

  it("compares against the latest instant, not the order the records were read in", () => {
    const h = records(entry("2026-09-02T09:00:00Z", "a", one), entry("2026-09-01T09:00:00Z", "b", otherHash));
    expect(parity(one, h)).toEqual({ kind: "matches" });
  });

  it("does not choose an older record's identity over a newer one's different identity", () => {
    const h = records(entry("2026-09-01T09:00:00Z", "a", one), entry("2026-09-02T09:00:00Z", "b", otherBoth));
    expect(parity(one, h)).toEqual({ kind: "drifts", local: one, recorded: otherBoth });
  });

  it("breaks a tie on instant by commit", () => {
    const h = records(entry("2026-09-01T09:00:00.5Z", "d", otherHash), entry("2026-09-01T09:00:00.500Z", "c", one));
    expect(parity(one, h)).toEqual({ kind: "drifts", local: one, recorded: otherHash });
  });

  it("orders a history it is given out of order", () => {
    const h = records(entry("2026-09-01T09:00:00Z", "a", otherHash), entry("2026-09-02T09:00:00Z", "b", one)).reverse();
    expect(parity(one, h)).toEqual({ kind: "matches" });
    expect(h.map(({ record }) => record.commit)).toEqual(["b", "a"]);
  });
});
