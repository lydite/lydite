import { describe, expect, it } from "vitest";
import type { FindingEvent, Record as LedgerRecord, Window } from "../generated/types.ts";
import type { Ledger } from "../source/types.ts";
import { findingHistory, history, resolvedFindings } from "./index.ts";

function entry(day: number, commit: string, events: FindingEvent[] = []): LedgerRecord {
  const at = `2026-09-${String(day).padStart(2, "0")}T09:00:00Z`;
  return { kind: "entry", at, commit, parent: "", branch: "main", finding_events: events };
}

function read(records: LedgerRecord[], window?: Window): Ledger {
  const h = history([{ values: records, skipped: 0 }], "main");
  return window ? { ...h, window } : h;
}

function ev(transition: "appeared" | "resolved", fingerprint = "f", gate = "gosec", component = "cli"): FindingEvent {
  if (transition === "resolved") {
    return { transition, fingerprint, gate, component, path: "" };
  }
  return { transition, fingerprint, gate, component, path: "a.go", rule: "G101" };
}

// cliResolution is a resolution as the CLI writes it: no path on the wire but "", no rule.
function cliResolution(fingerprint = "f"): FindingEvent {
  return ev("resolved", fingerprint);
}

const at = (day: number) => `2026-09-${String(day).padStart(2, "0")}T09:00:00Z`;

describe("resolvedFindings", () => {
  it("lists a plain resolution with what its events carry and the resolving commit", () => {
    const list = resolvedFindings(read([entry(1, "a", [ev("appeared")]), entry(2, "b", [ev("resolved")])]));
    expect(list.resolved).toEqual([
      {
        fingerprint: "f",
        gate: "gosec",
        component: "cli",
        path: "a.go",
        pathCommit: "a",
        rule: "G101",
        open: false,
        appearances: [{ commit: "a", at: at(1) }],
        resolutions: [{ commit: "b", at: at(2) }],
        resolvedIn: { commit: "b", at: at(2) },
      },
    ]);
  });

  it("keeps an appearance's path, rule and commit through a CLI-shaped resolution", () => {
    const list = resolvedFindings(read([entry(1, "a", [ev("appeared")]), entry(2, "b", [cliResolution()])]));
    expect(list.resolved[0]).toMatchObject({ path: "a.go", pathCommit: "a", rule: "G101", component: "cli" });
  });

  it("gives a resolution with no appearance in the window no path and no rule", () => {
    const list = resolvedFindings(read([entry(2, "b", [cliResolution()])]));
    const [r] = list.resolved;
    expect(r?.component).toBe("cli");
    expect(r).not.toHaveProperty("path");
    expect(r).not.toHaveProperty("pathCommit");
    expect(r).not.toHaveProperty("rule");
  });

  it("keeps a reappeared finding out of the resolved list and its earlier resolution in its history", () => {
    const list = resolvedFindings(
      read([entry(1, "a", [ev("appeared")]), entry(2, "b", [ev("resolved")]), entry(3, "c", [ev("appeared")]), entry(4, "d")]),
    );
    expect(list.resolved).toEqual([]);
    const [h] = findingHistory(list, "f");
    expect(h?.open).toBe(true);
    expect(h?.resolutions).toEqual([{ commit: "b", at: at(2) }]);
    expect(h?.openFor).toBe(2);
  });

  it("lists a finding resolved twice once, resolved by the later commit", () => {
    const list = resolvedFindings(
      read([
        entry(1, "a", [ev("appeared")]),
        entry(2, "b", [ev("resolved")]),
        entry(3, "c", [ev("appeared")]),
        entry(4, "d", [ev("resolved")]),
      ]),
    );
    expect(list.resolved).toHaveLength(1);
    expect(list.resolved[0]?.resolvedIn.commit).toBe("d");
    expect(list.resolved[0]?.resolutions.map((t) => t.commit)).toEqual(["b", "d"]);
    expect(list.resolved[0]?.appearances.map((t) => t.commit)).toEqual(["a", "c"]);
    expect(list.resolved[0]?.openFor).toBeUndefined();
  });

  it("replays the same fingerprint in two buckets separately", () => {
    const list = resolvedFindings(
      read([
        entry(1, "a", [ev("appeared", "f", "gosec", "cli"), ev("appeared", "f", "gosec", "web")]),
        entry(2, "b", [ev("resolved", "f", "gosec", "cli")]),
      ]),
    );
    expect(list.resolved.map((r) => r.component)).toEqual(["cli"]);
    expect(findingHistory(list, "f").map((h) => [h.component, h.open])).toEqual([
      ["cli", false],
      ["web", true],
    ]);
  });

  it("lists a resolution whose appearance lies before the window", () => {
    const list = resolvedFindings(read([entry(5, "e", [ev("resolved")])], { start: at(5), truncated: true, kept: 1, dropped: 3 }));
    expect(list.resolved).toHaveLength(1);
    expect(list.resolved[0]?.appearances).toEqual([]);
    expect(list.resolved[0]?.resolvedIn).toEqual({ commit: "e", at: at(5) });
  });

  it("counts open-since only from an appearance inside the window", () => {
    const window = { start: at(5), truncated: true, kept: 3, dropped: 2 };
    const list = resolvedFindings(
      read([entry(5, "e", [ev("appeared", "in")]), { kind: "gap", at: at(6), commit: "f", branch: "main" }, entry(6, "f"), entry(7, "g")], window),
    );
    expect(findingHistory(list, "in")[0]?.openFor).toBe(3);
    // A finding opened before the window has no event inside it to count from.
    expect(findingHistory(list, "before")).toEqual([]);
  });

  it("states the window's start and the records it dropped", () => {
    const list = resolvedFindings(read([entry(5, "e")], { start: at(5), truncated: true, kept: 1, dropped: 7 }));
    expect(list.window).toEqual({ start: at(5), truncated: true, dropped: 7, skipped: 0 });
  });

  it("carries the ledger's unreadable-line count apart from the dropped count", () => {
    const h = history([{ values: [entry(5, "e")], skipped: 2 }], "main");
    const list = resolvedFindings({ ...h, window: { start: at(5), truncated: true, kept: 1, dropped: 7 } });
    expect(list.window).toMatchObject({ dropped: 7, skipped: 2 });
  });

  it("states a ledger with no recorded window as its whole history", () => {
    const list = resolvedFindings(read([entry(2, "b"), entry(1, "a")]));
    expect(list.window).toEqual({ start: at(1), truncated: false, dropped: 0, skipped: 0 });
  });

  it("answers nothing over an empty history", () => {
    expect(resolvedFindings(read([]))).toEqual({ window: { truncated: false, dropped: 0, skipped: 0 }, resolved: [], findings: [] });
  });

  it("replays records in instant order whatever order they were read in", () => {
    const list = resolvedFindings(
      read([
        entry(4, "d", [ev("resolved", "x")]),
        entry(2, "b", [ev("appeared", "x")]),
        entry(3, "c", [ev("resolved", "y")]),
        entry(1, "a", [ev("appeared", "y")]),
      ]),
    );
    expect(list.findings.map((h) => [h.fingerprint, h.open])).toEqual([
      ["x", false],
      ["y", false],
    ]);
    expect(list.resolved.map((r) => r.fingerprint)).toEqual(["x", "y"]);
  });

  it("lists the newest resolution first, ahead of an earlier bucket's", () => {
    const list = resolvedFindings(
      read([entry(1, "a", [ev("appeared", "a"), ev("appeared", "b")]), entry(2, "b", [ev("resolved", "a")]), entry(3, "c", [ev("resolved", "b")])]),
    );
    expect(list.resolved.map((r) => r.fingerprint)).toEqual(["b", "a"]);
  });

  it("ignores an event whose transition is neither appeared nor resolved", () => {
    const odd = { ...ev("appeared"), transition: "suppressed" } as unknown as FindingEvent;
    expect(resolvedFindings(read([entry(1, "a", [odd])]))).toMatchObject({ resolved: [], findings: [] });

    const list = resolvedFindings(read([entry(1, "a", [odd, ev("appeared", "g")]), entry(2, "b", [ev("resolved", "g")])]));
    expect(list.findings.map((h) => h.fingerprint)).toEqual(["g"]);
    expect(list.resolved.map((r) => r.resolvedIn.commit)).toEqual(["b"]);
  });

  it("orders a resolution read before its appearance after it", () => {
    const list = resolvedFindings(read([entry(3, "c", [ev("resolved")]), entry(1, "a", [ev("appeared")])]));
    expect(list.resolved.map((r) => r.resolvedIn.commit)).toEqual(["c"]);
  });
});
