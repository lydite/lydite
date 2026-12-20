import { describe, expect, it } from "vitest";
import type { Record as LedgerRecord, OpenDocument, Rollup } from "../generated/types.ts";
import { type ElementHost, type InlineData, InlineElementId, inlineSource } from "./inline.ts";
import { fakeSource } from "./fake.ts";
import type { DataSource, Failure, Result } from "./types.ts";

const asOf = "2026-12-01T10:00:00Z";

// failures is one of every Failure kind. Adding a kind without a case in
// describeFailure fails to typecheck, so this list and that switch move
// together.
const failures: Failure[] = [
  { kind: "no-history" },
  { kind: "no-access" },
  { kind: "rate-limited", retryAt: "2026-12-01T11:00:00Z" },
  { kind: "unavailable", detail: "host down" },
];

// describeFailure is a widget's whole error handling: a switch over kind that
// ends in a never check, so a Failure kind added to the union is a compile
// error here until it is handled.
function describeFailure(failure: Failure): string {
  switch (failure.kind) {
    case "no-history":
      return "nothing recorded";
    case "no-access":
      return "no access";
    case "rate-limited":
      return `retry at ${failure.retryAt}`;
    case "unavailable":
      return `unavailable${failure.detail === undefined ? "" : `: ${failure.detail}`}`;
    default: {
      const unhandled: never = failure;
      return unhandled;
    }
  }
}

const entry: LedgerRecord = { kind: "entry", at: "2026-11-30T09:00:00Z", commit: "aaa", branch: "main" };
const rollup: Rollup = { day: "2026-11-30", branch: "main", at: "2026-11-30T09:00:00Z", entries: 1 };
const snapshot: OpenDocument = { branch: "main", commit: "aaa", at: "2026-11-30T09:00:00Z", part: 0, parts: 1, findings: [] };

async function every(source: DataSource, branch: string): Promise<Result<unknown>[]> {
  return Promise.all([source.ledger(branch), source.projection(branch), source.findings(branch), source.run()]);
}

function host(text: string | null): ElementHost {
  return {
    getElementById: (id) => (id === InlineElementId && text !== null ? { textContent: text } : null),
  };
}

describe("describeFailure", () => {
  it("names every failure kind", () => {
    expect(failures.map(describeFailure)).toEqual([
      "nothing recorded",
      "no access",
      "retry at 2026-12-01T11:00:00Z",
      "unavailable: host down",
    ]);
  });
});

describe("fakeSource", () => {
  for (const failure of failures) {
    it(`answers ${failure.kind} from every read when given it`, async () => {
      const source = fakeSource({ failure, asOf, data: { run: {} } });
      for (const result of await every(source, "main")) {
        expect(result).toEqual({ ok: false, failure });
      }
    });
  }

  it("fails only the read named in failures", async () => {
    const failure: Failure = { kind: "no-access" };
    const source = fakeSource({ asOf, failures: { ledger: failure }, data: { run: { commit: "aaa" } } });
    expect(await source.ledger("main")).toEqual({ ok: false, failure });
    expect(await source.run()).toEqual({ ok: true, data: { commit: "aaa" }, asOf });
  });

  it("answers its data with the asOf it was given", async () => {
    const history = { branch: "main", records: [], skipped: 0 };
    const source = fakeSource({
      asOf,
      data: { ledger: { main: history }, projection: { main: [rollup] }, findings: { main: snapshot }, run: { commit: "aaa" } },
    });
    expect(await source.ledger("main")).toEqual({ ok: true, data: history, asOf });
    expect(await source.projection("main")).toEqual({ ok: true, data: [rollup], asOf });
    expect(await source.findings("main")).toEqual({ ok: true, data: snapshot, asOf });
    expect(await source.run()).toEqual({ ok: true, data: { commit: "aaa" }, asOf });
  });

  it("answers no-history for data it was not given", async () => {
    const source = fakeSource({ asOf, data: { projection: { main: [rollup] } } });
    expect(await source.projection("other")).toEqual({ ok: false, failure: { kind: "no-history" } });
    expect(await source.run()).toEqual({ ok: false, failure: { kind: "no-history" } });
  });
});

describe("inlineSource", () => {
  it("exposes the inlined branch, and none when the data names none", () => {
    expect(inlineSource({ at: asOf, branch: "main" }).branch).toBe("main");
    expect(inlineSource({ at: asOf }).branch).toBeUndefined();
    expect(inlineSource(host(null)).branch).toBeUndefined();
  });

  it("exposes the inlined base comparison and repository", () => {
    const source = inlineSource({ at: asOf, comparison: { state: "recorded", base_commit: "abc" }, repository: "o/r" });
    expect(source.comparison).toEqual({ state: "recorded", base_commit: "abc" });
    expect(source.repository).toBe("o/r");
  });

  it("exposes the inlined head commit, and reads a malformed one as undefined", () => {
    expect(inlineSource({ at: asOf, head: "abc123" }).head).toBe("abc123");
    expect(inlineSource({ at: asOf, head: 7 } as unknown as InlineData).head).toBeUndefined();
    expect(inlineSource({ at: asOf }).head).toBeUndefined();
  });

  it("reads a malformed comparison or repository as undefined", () => {
    const bad = (extra: object) => inlineSource({ at: asOf, ...extra } as unknown as InlineData);
    expect(bad({ comparison: "recorded" }).comparison).toBeUndefined();
    expect(bad({ comparison: { state: "bogus" } }).comparison).toBeUndefined();
    expect(bad({ comparison: { state: "recorded", base_commit: 3 } }).comparison).toBeUndefined();
    expect(bad({ repository: 7 }).repository).toBeUndefined();
    expect(inlineSource(host(null)).comparison).toBeUndefined();
  });

  const data: InlineData = {
    at: asOf,
    run: { commit: "bbb" },
    branches: { main: { ledger: [entry], skipped: 2, window: { start: asOf, truncated: true, kept: 1, dropped: 4 }, projection: [rollup], findings: snapshot } },
  };

  it("answers a recorded failure typed as the contract's InlineBranch", async () => {
    const failing: InlineData = { at: asOf, branches: { main: { failure: { kind: "rate-limited", retryAt: "2026-12-01T11:00:00Z" } } } };
    expect(await inlineSource(failing).ledger("main")).toEqual({ ok: false, failure: { kind: "rate-limited", retryAt: "2026-12-01T11:00:00Z" } });
  });

  it("answers a read branch that kept no records as ok, with its window", async () => {
    const window = { start: asOf, truncated: true, kept: 0, dropped: 1 };
    const result = await inlineSource({ at: asOf, branches: { main: { ledger: [], window } } }).ledger("main");
    expect(result.ok && result.data.records).toEqual([]);
    expect(result.ok && result.data.window).toEqual(window);
  });

  it("answers every read with asOf the run's own time", async () => {
    const source = inlineSource(data);
    const ledger = await source.ledger("main");
    expect(ledger.ok && ledger.asOf).toBe(asOf);
    expect(ledger.ok && ledger.data.records.map((r) => r.record)).toEqual([entry]);
    expect(ledger.ok && ledger.data.skipped).toBe(2);
    expect(await source.projection("main")).toEqual({ ok: true, data: [rollup], asOf });
    expect(await source.findings("main")).toEqual({ ok: true, data: snapshot, asOf });
    expect(await source.run()).toEqual({ ok: true, data: { commit: "bbb" }, asOf });
  });

  it("answers a repeated read with the first answer, per branch", async () => {
    const source = inlineSource({
      at: asOf,
      run: { commit: "bbb" },
      branches: { main: { ledger: [entry] }, dev: { ledger: [entry] }, bad: { failure: { kind: "no-access" } } },
    });
    const first = await source.ledger("main");
    const again = await source.ledger("main");
    expect(first.ok && again.ok && again.data).toBe(first.ok && first.data);
    const other = await source.ledger("dev");
    expect(other.ok && first.ok && other.data).not.toBe(first.ok && first.data);
    expect(await source.run()).toBe(await source.run());
    expect(await source.ledger("bad")).toBe(await source.ledger("bad"));
  });

  it("answers every branch it does not carry with one shared answer, and remembers those it does", async () => {
    const source = inlineSource({ at: asOf, branches: { main: { ledger: [entry], projection: [rollup], findings: snapshot } } });
    expect(source.ledger("missing-1")).toBe(source.ledger("missing-2"));
    expect(source.projection("missing-3")).toBe(source.findings("missing-4"));
    expect(await source.ledger("missing-1")).toEqual({ ok: false, failure: { kind: "no-history" } });
    expect(source.ledger("main")).toBe(source.ledger("main"));
    expect(source.projection("main")).toBe(source.projection("main"));
    expect(source.findings("main")).toBe(source.findings("main"));
    expect(source.ledger("main")).not.toBe(source.ledger("missing-1"));
  });

  it("reads the same data out of the lydite-data element", async () => {
    const source = inlineSource(host(JSON.stringify(data)));
    expect(await source.run()).toEqual({ ok: true, data: { commit: "bbb" }, asOf });
    expect(await source.projection("main")).toEqual({ ok: true, data: [rollup], asOf });
  });

  it("answers no-history for a branch, a section or a run it does not carry", async () => {
    const source = inlineSource(host(JSON.stringify({ at: asOf, branches: { main: { projection: [rollup] }, empty: null } })));
    const none = { ok: false, failure: { kind: "no-history" } };
    expect(await source.ledger("main")).toEqual(none);
    expect(await source.ledger("other")).toEqual(none);
    expect(await source.ledger("empty")).toEqual(none);
    expect(await source.ledger("constructor")).toEqual(none);
    expect(await source.findings("main")).toEqual(none);
    expect(await source.run()).toEqual(none);
  });

  it("answers no-history from every read when the page has no data element", async () => {
    for (const result of await every(inlineSource(host(null)), "main")) {
      expect(result).toEqual({ ok: false, failure: { kind: "no-history" } });
    }
  });

  for (const failure of failures) {
    it(`answers ${failure.kind} for a branch the report recorded it for`, async () => {
      const source = inlineSource(host(JSON.stringify({ at: asOf, run: {}, branches: { main: { failure, projection: [rollup] } } })));
      expect(await source.ledger("main")).toEqual({ ok: false, failure });
      expect(await source.projection("main")).toEqual({ ok: false, failure });
      expect(await source.findings("main")).toEqual({ ok: false, failure });
      expect(await source.run()).toEqual({ ok: true, data: {}, asOf });
    });
  }

  it("answers malformed unavailable for a recorded failure kind it does not know", async () => {
    const source = inlineSource(host(JSON.stringify({ at: asOf, branches: { main: { failure: { kind: "gone" } } } })));
    const result = await source.ledger("main");
    expect(result.ok === false && result.failure).toMatchObject({ kind: "unavailable", malformed: true });
  });

  it("never reads malformed off a failure the report recorded", async () => {
    const recorded = { kind: "unavailable", detail: "refs/heads/lydite is not a valid ref", malformed: true };
    const source = inlineSource(host(JSON.stringify({ at: asOf, branches: { main: { failure: recorded } } })));
    expect(await source.ledger("main")).toEqual({ ok: false, failure: { kind: "unavailable", detail: "refs/heads/lydite is not a valid ref" } });
  });

  it("answers unavailable for a rate limit that names no retry time", async () => {
    const source = inlineSource(host(JSON.stringify({ at: asOf, branches: { main: { failure: { kind: "rate-limited" } } } })));
    const result = await source.ledger("main");
    expect(result.ok === false && result.failure.kind).toBe("unavailable");
  });

  it("answers malformed unavailable from every read when the element is not JSON", async () => {
    for (const result of await every(inlineSource(host("{not json")), "main")) {
      expect(result.ok === false && result.failure).toMatchObject({ kind: "unavailable", malformed: true });
    }
  });

  it("answers malformed unavailable when the data carries no valid at", async () => {
    for (const text of [JSON.stringify({ run: {} }), JSON.stringify({ at: "yesterday" }), "[]"]) {
      const result = await inlineSource(host(text)).run();
      expect(result.ok === false && result.failure).toMatchObject({ kind: "unavailable", malformed: true });
    }
  });

  it.each([
    { name: "a null ledger", read: "ledger", data: { branches: { main: { ledger: null } } } },
    { name: "a ledger holding a null record", read: "ledger", data: { branches: { main: { ledger: [entry, null] } } } },
    { name: "a skipped count that is not a number", read: "ledger", data: { branches: { main: { ledger: [entry], skipped: "2" } } } },
    { name: "a projection that is not a list", read: "projection", data: { branches: { main: { projection: { day: "2026-11-30" } } } } },
    { name: "findings that are not an object", read: "findings", data: { branches: { main: { findings: [] } } } },
    { name: "a run that is not an object", read: "run", data: { run: "yesterday" } },
    { name: "a run whose commit is a number", read: "run", data: { run: { commit: 42 } } },
    { name: "a run whose documents are not a list", read: "run", data: { run: { documents: {} } } },
    { name: "a run holding a document that is not an object", read: "run", data: { run: { documents: ["test"] } } },
    { name: "a run whose document rows are not a list", read: "run", data: { run: { documents: [{ command: "test", rows: {} }] } } },
    { name: "a run whose document holds a row that is not an object", read: "run", data: { run: { documents: [{ command: "test", rows: [null] }] } } },
    { name: "a ledger whose finding_events is an object", read: "ledger", data: { branches: { main: { ledger: [{ ...entry, finding_events: {} }] } } } },
    { name: "a ledger whose finding_events holds a null", read: "ledger", data: { branches: { main: { ledger: [{ ...entry, finding_events: [null] }] } } } },
    { name: "findings whose list is an object", read: "findings", data: { branches: { main: { findings: { findings: {} } } } } },
    { name: "findings whose list holds a null", read: "findings", data: { branches: { main: { findings: { findings: [null] } } } } },
    { name: "a run whose document findings are an object", read: "run", data: { run: { documents: [{ command: "scan", rows: [], findings: {} }] } } },
    { name: "a run whose measurements are not an object", read: "run", data: { run: { measurements: [] } } },
    { name: "a run whose mutants are not an object", read: "run", data: { run: { mutants: "none" } } },
    { name: "a run whose document has no rows", read: "run", data: { run: { documents: [{ command: "test" }] } } },
    { name: "a run whose row detail is a string", read: "run", data: { run: { documents: [{ command: "test", rows: [{ status: "pass", detail: "one line" }] }] } } },
    { name: "a run whose row detail holds a number", read: "run", data: { run: { documents: [{ command: "test", rows: [{ status: "pass", detail: [1] }] }] } } },
    { name: "a run whose document crashed is a string", read: "run", data: { run: { documents: [{ command: "scan", rows: [], crashed: "gosec" }] } } },
    { name: "a run whose document crashed holds a string", read: "run", data: { run: { documents: [{ command: "scan", rows: [], crashed: ["gosec"] }] } } },
  ] as const)("answers malformed unavailable, never throwing, for $name", async ({ read, data }) => {
    const source = inlineSource(host(JSON.stringify({ at: asOf, ...data })));
    const result = await (read === "run" ? source.run() : source[read]("main"));
    expect(result.ok === false && result.failure).toMatchObject({ kind: "unavailable", malformed: true });
  });

  it("answers a run carrying fields and statuses it does not know", async () => {
    const run = {
      commit: "bbb",
      extra: 1,
      documents: [
        { command: "test", verdict: "odd", rows: [{ status: "new", detail: ["why"] }], crashed: [{ gate: "gosec" }] },
        { command: "scan", rows: null },
      ],
    };
    expect(await inlineSource({ at: asOf, run } as unknown as InlineData).run()).toEqual({ ok: true, data: run, asOf });
  });

  it("answers unavailable with the error's text when reading a section throws", async () => {
    const main = {
      get ledger(): never {
        throw new Error("unreadable");
      },
    };
    const source = inlineSource({ at: asOf, branches: { main } });
    expect(await source.ledger("main")).toEqual({ ok: false, failure: { kind: "unavailable", detail: "Error: unreadable", malformed: true } });
  });
});
