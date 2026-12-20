import { describe, expect, it } from "vitest";
import type { Record as LedgerRecord } from "../generated/types.ts";
import { feed, history } from "./index.ts";

function entry(at: string, commit: string, parent: string, extra: Partial<LedgerRecord> = {}): LedgerRecord {
  return { kind: "entry", at, commit, parent, branch: "main", ...extra };
}

function read(...records: LedgerRecord[]) {
  return history([{ values: records, skipped: 0 }], "main");
}

const ev = (transition: "appeared" | "resolved") => ({ transition, fingerprint: "f", gate: "gosec", path: "p" });

describe("feed", () => {
  it("counts appeared and resolved finding events", () => {
    const h = read(entry("2026-09-01T09:00:00Z", "a", "0", { finding_events: [ev("appeared"), ev("appeared"), ev("resolved")] }));
    expect(feed(h)).toEqual([{ kind: "findings", commit: "a", date: "2026-09-01T09:00:00Z", appeared: 2, resolved: 1 }]);
  });

  it("lists a gap with its width and reason", () => {
    const h = read(
      entry("2026-09-01T09:00:00Z", "a", "0"),
      { kind: "gap", at: "2026-09-02T09:00:00Z", commit: "b", branch: "main", gap: { reason: "outage", missing: 2 } },
      entry("2026-09-02T09:00:00Z", "b", "a"),
    );
    expect(feed(h)).toEqual([{ kind: "gap", commit: "b", date: "2026-09-02T09:00:00Z", label: "2 commits missing", reason: "outage" }]);
  });

  it("lists a gap with no width or reason as unknown", () => {
    const h = read({ kind: "gap", at: "2026-09-02T09:00:00Z", commit: "b", branch: "main", gap: { reason: "" } });
    expect(feed(h)).toEqual([{ kind: "gap", commit: "b", date: "2026-09-02T09:00:00Z", label: "width unknown" }]);
  });

  it("lists a parent mismatch without a gap record as a history break, ahead of its findings", () => {
    const h = read(entry("2026-09-01T09:00:00Z", "a", "0"), entry("2026-09-02T09:00:00Z", "c", "b", { finding_events: [ev("resolved")] }));
    expect(feed(h).map((e) => e.kind)).toEqual(["break", "findings"]);
  });

  it("omits a quiet record and the window's first record", () => {
    const h = read(entry("2026-09-01T09:00:00Z", "b", "zzz"), entry("2026-09-02T09:00:00Z", "c", "b"));
    expect(feed(h)).toEqual([]);
  });
});
