import { fakeSource, history, type Record as LedgerRecord } from "@lydite/sdk";
import { cleanup, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { renderWithSource } from "../testing.tsx";
import { WhatChanged } from "./WhatChanged.tsx";

afterEach(cleanup);

const items = () => within(screen.getByRole("list", { name: "What changed" })).getAllByRole("listitem");

const asOf = "2026-01-02T03:04:05Z";
const sha = "abcdef0123456789";
const entry = (extra: Partial<LedgerRecord>): LedgerRecord => ({ kind: "entry", at: "2026-01-01T00:00:00Z", commit: sha, branch: "main", ...extra });
const gap: LedgerRecord = { kind: "gap", at: "2026-01-02T00:00:00Z", commit: "deadbeefcafe0000", branch: "main", gap: { missing: 3, reason: "force-push" } };
const show = (records: LedgerRecord[], repository?: string) =>
  renderWithSource(<WhatChanged {...(repository === undefined ? {} : { repository })} />, {
    source: fakeSource({ asOf, data: { ledger: { main: history([{ values: records, skipped: 0 }], "main") } } }),
    branch: "main",
  });

describe("WhatChanged", () => {
  it("lists findings movement and a gap, linking commits to GitHub when the repository is known", async () => {
    show([entry({ finding_events: [{ transition: "appeared", fingerprint: "f", gate: "gosec", path: "a" }, { transition: "resolved", fingerprint: "g", gate: "gosec", path: "b" }] }), gap], "lydite/lydite");
    const found = await waitFor(() => {
      const list = items();
      expect(list.length).toBe(2);
      return list;
    });
    expect(found[0]?.textContent).toContain("1 finding appeared, 1 resolved");
    expect(found[0]?.querySelector("a")?.getAttribute("href")).toBe(`https://github.com/lydite/lydite/commit/${sha}`);
    expect(found[1]?.textContent).toContain("3 commits missing: force-push");
  });

  it("shows a short SHA as text without a repository", async () => {
    show([entry({ finding_events: [{ transition: "appeared", fingerprint: "f", gate: "gosec", path: "a" }] })]);
    await waitFor(() => expect(items()[0]?.textContent).toContain("abcdef0"));
    expect(items()[0]?.querySelector("a")).toBeNull();
  });

  it("describes a gap with no reason and a history break", async () => {
    show([entry({ commit: "aaaa000", parent: "zzz" } as Partial<LedgerRecord>), entry({ at: "2026-01-03T00:00:00Z", commit: "bbbb111", parent: "unknown" } as Partial<LedgerRecord>), { ...gap, gap: { reason: "" } }]);
    await waitFor(() => expect(items().length).toBeGreaterThan(0));
    const text = items().map((i) => i.textContent).join("|");
    expect(text).toContain("width unknown");
    expect(text).not.toContain("width unknown:");
  });

  it("says nothing changed when no record is notable", async () => {
    show([entry({})]);
    await waitFor(() => expect(screen.getByRole("status").getAttribute("data-state")).toBe("quiet"));
  });
});
